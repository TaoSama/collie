package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

type draftContinuationFixture struct {
	sp     *Super
	h      *extHost
	herdr  *fakeHerdr
	router string
	origin *Trigger
}

func newDraftContinuationFixture(t *testing.T, external, dedicated bool) *draftContinuationFixture {
	t.Helper()
	sp, h, f := newExtActionCLITest(t)
	m := loadBuiltinLarkxManifest(t, h)
	if _, err := h.configure(larkxID, func(s *ExtSetting) { s.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	router := f.add("router", "Router", sp.routerAgent(), "claude", sp.routerCwd(""))
	for _, c := range []InboxConv{
		{ID: "larkx:c_origin", Ext: larkxID, Chat: "c_origin", Name: "Origin", Kind: "group", On: true},
		{ID: "larkx:c_target", Ext: larkxID, Chat: "c_target", Name: "Target", Kind: "group", On: true},
	} {
		putLarkActionConv(t, sp, h, c)
	}

	sp.mu.Lock()
	var origin *Trigger
	if external {
		origin = sp.ingestLocked(larkSource, "ext:larkx:c_origin", "you", "draft a reply for another chat", "", routerName, "origin-message")
		origin.LarkRequest = &larkRequest{Actor: larkOwner}
	} else {
		origin = sp.ingestLocked("chat", mainThread, "you", "draft a reply for another chat", "", routerName, "")
	}
	origin.Status = "delivered"
	sp.routerTurn = &routerTurn{Pane: router, StartedAt: time.Now(), Triggers: []string{origin.ID}}
	sp.mu.Unlock()

	if dedicated {
		const worker = "target-drafter"
		pane := f.add("target", "Target", worker, "codex", "/tmp")
		sp.mu.Lock()
		sp.st.Workers[worker] = &Worker{Name: worker, Kind: "codex", PaneID: pane, Conv: "larkx:c_target", Thread: "ext:larkx:c_target", Status: "idle"}
		sp.mu.Unlock()
		h.store.mu.Lock()
		h.store.convs["larkx:c_target"].Worker = worker
		h.store.mu.Unlock()
	}

	hubConn, extConn := net.Pipe()
	t.Cleanup(func() { hubConn.Close(); extConn.Close() })
	peer := extproto.NewPeer(hubConn, hubConn, "h", nil, nil)
	remote := extproto.NewPeer(extConn, extConn, "p", func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method != extproto.MInboxRecent {
			t.Errorf("unexpected request %s", method)
		}
		return extproto.InboxRecentResult{}, nil
	}, nil)
	go peer.Serve(t.Context())
	go remote.Serve(t.Context())
	h.mu.Lock()
	h.runs[larkxID] = &extRun{h: h, man: m, peer: peer, proc: extProcState{State: extRunning}}
	h.mu.Unlock()
	return &draftContinuationFixture{sp: sp, h: h, herdr: f, router: router, origin: origin}
}

func (f *draftContinuationFixture) request(t *testing.T, pane, re string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"action": larkActionDraftMessage, "args": map[string]any{"chat": "c_target"}, "re": re})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/super/ext/larkx/do?pane="+url.QueryEscape(pane), bytes.NewReader(body))
	req.SetPathValue("id", larkxID)
	rec := httptest.NewRecorder()
	f.sp.s.extDo(rec, req)
	return rec
}

func (f *draftContinuationFixture) startWithRe(t *testing.T, pane, re string) inboxDraft {
	t.Helper()
	rec := f.request(t, pane, re)
	if rec.Code != 200 {
		t.Fatalf("draft action returned %d: %s", rec.Code, rec.Body)
	}
	var out actionOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var draft inboxDraft
	if err := json.Unmarshal([]byte(out.Text), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.ID == "" || draft.Status != "pending" {
		t.Fatalf("draft action must return pending with an ID, got %+v", draft)
	}
	return draft
}

func (f *draftContinuationFixture) start(t *testing.T) inboxDraft {
	t.Helper()
	return f.startWithRe(t, f.router, "")
}

func (f *draftContinuationFixture) closeDB(t *testing.T) {
	t.Helper()
	if err := f.sp.db.Close(); err != nil {
		t.Fatal(err)
	}
}

func (f *draftContinuationFixture) reopenDB(t *testing.T) {
	t.Helper()
	db, err := openDB(filepath.Join(f.sp.dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	f.sp.db = db
	t.Cleanup(func() { db.Close() })
}

func (f *draftContinuationFixture) result(id string) *Trigger {
	f.sp.mu.Lock()
	defer f.sp.mu.Unlock()
	for _, tr := range f.sp.st.Triggers {
		if tr.Source == "inbox-draft-result" && tr.Ref == id {
			return tr
		}
	}
	return nil
}

func TestLarkDraftContinuationReturnsToOriginalRequest(t *testing.T) {
	for _, tc := range []struct {
		name      string
		external  bool
		dedicated bool
	}{
		{name: "main chat to another conversation"},
		{name: "Feishu origin to another conversation", external: true},
		{name: "dedicated drafting worker", dedicated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDraftContinuationFixture(t, tc.external, tc.dedicated)
			draft := f.start(t)
			if !f.h.completeDraft(draft.ID, "Draft for review.", "") {
				t.Fatal("could not settle draft")
			}
			result := f.result(draft.ID)
			if result == nil {
				t.Fatal("pending draft settled without a continuation event")
			}
			if result.Thread != f.origin.Thread || len(result.Targets) != 1 || result.Targets[0] != routerName {
				t.Fatalf("continuation left the original request: %+v", result)
			}
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(raw, []byte(f.origin.ID)) || !strings.Contains(result.Text, "get_draft") {
				t.Fatalf("continuation lost original request anchor or terminal lookup: %+v", result)
			}
			saved, err := triggerByID(f.sp.db, result.ID)
			if err != nil || saved == nil || saved.DraftRequest == nil || saved.DraftRequest.ID != f.origin.ID {
				t.Fatalf("continuation anchor was not durable: %+v, %v", saved, err)
			}
			prompt := f.sp.deliveryPrompt(routerName, "collie", []*Trigger{result}, larkDelivery{}, false, 100)
			if !strings.Contains(prompt, "Original request: #"+f.origin.ID) || !strings.Contains(prompt, "--re "+result.ID) {
				t.Fatalf("delivery prompt lost the continuation anchor: %s", prompt)
			}
			if outs := f.h.store.outs("conv = ?", "larkx:c_target"); len(outs) != 0 {
				t.Fatalf("draft settlement must not send to its drafting target: %+v", outs)
			}

			if tc.external {
				f.h.mu.Lock()
				delete(f.h.runs, larkxID)
				f.h.mu.Unlock()
				replyBody, _ := json.Marshal(map[string]any{"thread": result.Thread, "re": result.ID, "text": "Draft ready for review."})
				replyRec := httptest.NewRecorder()
				f.sp.s.superReply(replyRec, httptest.NewRequest("POST", "/api/super/reply", bytes.NewReader(replyBody)))
				if replyRec.Code != 200 {
					t.Fatalf("reply through continuation anchor: %d %s", replyRec.Code, replyRec.Body)
				}
				outs := f.h.store.outs("conv = ?", "larkx:c_origin")
				if len(outs) != 1 || outs[0].Trigger != f.origin.ID || outs[0].ReplyTo != "origin-message" {
					t.Fatalf("continuation reply did not resolve the original Feishu anchor: %+v", outs)
				}
			}
		})
	}
}

func TestLarkDraftTimeoutEmitsContinuation(t *testing.T) {
	f := newDraftContinuationFixture(t, false, true)
	draft := f.start(t)
	f.h.draftMu.Lock()
	f.h.drafts[draft.ID].CreatedAt = time.Now().Add(-draftTimeout - time.Second)
	f.h.draftMu.Unlock()
	current, ok := f.h.getDraft(draft.ID)
	if !ok || current.Status != "error" {
		t.Fatalf("expired draft = %+v, %t", current, ok)
	}
	result := f.result(draft.ID)
	if result == nil {
		t.Fatal("timed-out draft did not notify the original request")
	}
	if !strings.Contains(result.Text, "error") {
		t.Fatalf("timeout continuation must report failure, got %q", result.Text)
	}
}

func TestLarkDraftTimeoutTimerNeedsNoPolling(t *testing.T) {
	f := newDraftContinuationFixture(t, false, true)
	draft := f.start(t)
	f.h.draftMu.Lock()
	timer := f.h.drafts[draft.ID].timer
	if timer == nil {
		f.h.draftMu.Unlock()
		t.Fatal("action draft has no timeout timer")
	}
	timer.Reset(10 * time.Millisecond)
	f.h.draftMu.Unlock()
	waitFor(t, "the timeout continuation without get_draft", func() bool { return f.result(draft.ID) != nil })
	f.h.draftMu.Lock()
	status := f.h.drafts[draft.ID].Status
	f.h.draftMu.Unlock()
	if status != "error" {
		t.Fatalf("timer settled draft to %q, want error", status)
	}
}

func TestLarkDraftContinuationRetriesOriginalCompletion(t *testing.T) {
	f := newDraftContinuationFixture(t, false, true)
	draft := f.start(t)
	f.closeDB(t)
	if f.h.completeDraft(draft.ID, "Draft for review.", "") {
		t.Fatal("completion became visible before its continuation was durable")
	}

	// Recovery after the nominal timeout must persist the accepted result, not
	// relabel a successful draft as a timeout.
	f.h.draftMu.Lock()
	f.h.drafts[draft.ID].CreatedAt = time.Now().Add(-draftTimeout - time.Second)
	f.h.draftMu.Unlock()
	f.reopenDB(t)
	waitFor(t, "original completion retry after database recovery", func() bool { return f.result(draft.ID) != nil })
	current, ok := f.h.getDraft(draft.ID)
	if !ok || current.Status != "done" || current.Draft != "Draft for review." || current.Error != "" {
		t.Fatalf("retried completion changed the accepted result: %+v", current)
	}
}

func TestLarkDraftContinuationRetriesTerminalPersistFailure(t *testing.T) {
	f := newDraftContinuationFixture(t, false, true)
	draft := f.start(t)

	// The draft can settle after pending is returned but before the caller arms
	// its continuation. A transient persistence error must not lose that event.
	f.h.draftMu.Lock()
	f.h.drafts[draft.ID].resume = false
	f.h.draftMu.Unlock()
	if !f.h.completeDraft(draft.ID, "Draft for review.", "") {
		t.Fatal("could not settle draft before arming its continuation")
	}
	f.closeDB(t)
	if err := f.h.resumeDraftRequest(draft.ID); err == nil {
		t.Fatal("terminal continuation unexpectedly persisted through a closed database")
	}
	f.reopenDB(t)

	waitFor(t, "terminal continuation retry after database recovery", func() bool { return f.result(draft.ID) != nil })
	result := f.result(draft.ID)
	if result.DraftRequest == nil || result.DraftRequest.ID != f.origin.ID {
		t.Fatalf("retried continuation lost its original request anchor: %+v", result)
	}
}

func TestLarkDraftBatchRequiresOwnedRequestAnchor(t *testing.T) {
	f := newDraftContinuationFixture(t, false, false)
	f.sp.mu.Lock()
	other := f.sp.ingestLocked("chat", mainThread, "you", "another request in the same batch", "", routerName, "")
	other.Status = "delivered"
	f.sp.routerTurn.Triggers = []string{f.origin.ID, other.ID}
	f.sp.mu.Unlock()
	if rec := f.request(t, f.router, ""); rec.Code != 400 || !strings.Contains(rec.Body.String(), "--re") {
		t.Fatalf("ambiguous batch without --re = %d %s", rec.Code, rec.Body)
	}
	if rec := f.request(t, f.router, other.ID+"x"); rec.Code != 400 {
		t.Fatalf("an event outside the current turn was accepted: %d %s", rec.Code, rec.Body)
	}

	// Exercise the real CLI flag and HTTP serialization for the valid anchor.
	t.Setenv("HERDR_PANE_ID", f.router)
	if err := cliExt([]string{"do", larkxID, larkActionDraftMessage, "--re", f.origin.ID, "--arg", "chat=c_target"}); err != nil {
		t.Fatal(err)
	}
	f.h.draftMu.Lock()
	var id string
	for candidate := range f.h.drafts {
		id = candidate
	}
	f.h.draftMu.Unlock()
	if id == "" || !f.h.completeDraft(id, "Draft for review.", "") {
		t.Fatal("CLI-anchored draft did not settle")
	}
	result := f.result(id)
	if result == nil || result.DraftRequest == nil || result.DraftRequest.ID != f.origin.ID {
		t.Fatalf("CLI continuation anchor = %+v", result)
	}
}

func TestLarkDraftContinuationReturnsToDedicatedCaller(t *testing.T) {
	f := newDraftContinuationFixture(t, true, false)
	const worker = "origin-worker"
	pane := f.herdr.add("origin", "Origin", worker, "codex", "/tmp")
	f.sp.mu.Lock()
	f.sp.st.Workers[worker] = &Worker{Name: worker, Kind: "codex", PaneID: pane, Conv: "larkx:c_origin", Thread: f.origin.Thread, ConvTrigger: f.origin.ID, Status: "idle"}
	f.sp.mu.Unlock()
	draft := f.startWithRe(t, pane, "")
	if !f.h.completeDraft(draft.ID, "Draft for review.", "") {
		t.Fatal("could not settle dedicated caller draft")
	}
	result := f.result(draft.ID)
	if result == nil || result.Thread != f.origin.Thread || len(result.Targets) != 1 || result.Targets[0] != worker {
		t.Fatalf("continuation did not return to the dedicated caller: %+v", result)
	}
	if result.DraftRequest == nil || result.DraftRequest.ID != f.origin.ID {
		t.Fatalf("dedicated caller lost original request anchor: %+v", result)
	}
}
