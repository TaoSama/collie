package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWBAskRouterDelivery(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	pane := f.add("wb-ask-router", "router", routerName, "claude", sp.routerCwd(""))
	router := f.panes[pane]
	router.sim = true

	question := strings.Repeat("摘要", 400) + "\n私有问题的末尾"
	ack, err := sp.s.createWBAsk([32]byte{}, wbAskRequest{ClientID: "private-turn", Question: question}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ask := sp.st.trigger(ack.Trigger)
	ordinary := sp.Ingest("timer", mainThread, "timer", "其他事件", "", routerName, "")
	ordinary.At = ask.At.Add(time.Second)

	sp.routerAskedAt = time.Now().Add(-time.Minute)
	sp.deliver(t.Context(), "worker", []*Trigger{ask})
	if ask.Status != "queued" {
		t.Fatalf("private event was taken by a worker: %s", ask.Status)
	}
	sp.deliver(t.Context(), routerName, []*Trigger{ordinary, ask})
	if len(router.said) != 1 || ask.Status != "delivered" || ordinary.Status != "queued" {
		t.Fatalf("expected exactly one private delivery; prompts=%d, ask=%s, ordinary=%s", len(router.said), ask.Status, ordinary.Status)
	}
	prompt := router.said[0]
	for _, part := range []string{"#" + ask.ID + " · " + wbAskSource, "Private Workbench question.", "collie reply --re " + wbAskReplyPrefix, "  " + strings.ReplaceAll(question, "\n", "\n  ")} {
		if !strings.Contains(prompt, part) {
			t.Fatalf("private Router prompt missing required text")
		}
	}
	if strings.Contains(prompt, "collie show") || strings.Contains(prompt, ordinary.Text) {
		t.Fatal("private prompt used generic spill or batched another event")
	}
	if !sp.routerAskedAt.IsZero() || sp.privateAskPane != pane {
		t.Fatal("private turn inherited an ordinary error scan")
	}

	// A stale idle result or a wedged private turn cannot put pane errors
	// into the public timeline or prompt Collie to carry on out of context.
	before := len(f.calls)
	sp.routerAskedAt = time.Now().Add(-time.Minute)
	sp.routerSettled(t.Context(), pane)
	sp.watchRouter(t.Context(), map[string]liveAgent{routerName: {Pane: pane, Status: "working"}}, time.Minute)
	if len(f.calls) != before || len(sp.st.Entries) != 0 {
		t.Fatal("generic error or stall checker inspected a private turn")
	}
	restarted := &Super{db: sp.db}
	if err := restarted.loadPrivateAskPane(); err != nil || restarted.privateAskPane != pane {
		t.Fatalf("private Router turn must survive a hub restart: %q, %v", restarted.privateAskPane, err)
	}
	sp.routerAskedAt = time.Time{}
	sp.deliver(t.Context(), routerName, []*Trigger{ordinary})
	if len(router.said) != 2 || ordinary.Status != "delivered" || sp.privateAskPane != "" || sp.routerAskedAt.IsZero() {
		t.Fatal("regular delivery should resume ordinary turn tracking")
	}
	if err := restarted.loadPrivateAskPane(); err != nil || restarted.privateAskPane != "" {
		t.Fatalf("released private Router turn remained durable: %q, %v", restarted.privateAskPane, err)
	}
}

func TestWBAskReplyRejectsGenericRoutes(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	ack, err := sp.s.createWBAsk([32]byte{}, wbAskRequest{ClientID: "public-reference", Question: "私有问题"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	reply := func(body map[string]any, want int) {
		t.Helper()
		body["text"] = "私有回复"
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		sp.s.superReply(w, httptest.NewRequest(http.MethodPost, "/api/super/reply", bytes.NewReader(data)))
		if w.Code != want {
			t.Fatalf("reply %s: got %d %s, want %d", data, w.Code, w.Body, want)
		}
	}

	unknown := "#" + wbAskReplyPrefix + "unknown"
	reply(map[string]any{"re": unknown}, http.StatusNotFound)
	reply(map[string]any{"re": ack.ID}, http.StatusBadRequest)
	reply(map[string]any{"re": "#" + ack.Trigger}, http.StatusBadRequest)
	reply(map[string]any{"thread": wbAskThread}, http.StatusBadRequest)
	for _, option := range []map[string]any{
		{"thread": "ext:larkx:room"}, {"to": "larkx"}, {"check": true}, {"options": []string{"option"}},
		{"progress": true}, {"inbox": "#/inbox"}, {"draft": "草稿"}, {"files": []map[string]string{{"name": "draft.md"}}},
	} {
		option["re"] = unknown
		reply(option, http.StatusBadRequest)
	}

	sp.st.Triggers = nil // The private event has left the recent window.
	reply(map[string]any{"re": ack.Trigger}, http.StatusBadRequest)
	if len(sp.st.Entries) != 0 || len(sp.notifyBuf) != 0 {
		t.Fatal("a private reference wrote to generic history or notifications")
	}
}

func TestWBAskWaitsForRouterNodePrivacy(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	ack, err := sp.s.createWBAsk([32]byte{}, wbAskRequest{ClientID: "old-node", Question: "私有问题"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ask := sp.st.trigger(ack.Trigger)
	const machine = "remote-node"
	pane := join("router:p1", machine)
	sp.s.herdr.attach(&Machine{ID: machine, Online: true})
	if prompt, _, ok := sp.prepareWBAskDelivery(pane, ask); ok || prompt != "" || len(ask.Deliveries) != 0 {
		t.Fatal("prepared a private delivery to a node without transcript redaction")
	}
	sp.s.herdr.attach(&Machine{ID: machine, Online: true, wbPrivate: true})
	if prompt, _, ok := sp.prepareWBAskDelivery(pane, ask); !ok || !strings.Contains(prompt, "私有问题") {
		t.Fatal("upgraded node did not resume the queued private delivery")
	}
}

func TestWBAskReplyCLIRejectsFileBeforeStaging(t *testing.T) {
	args := []string{"--re", "#" + wbAskReplyPrefix + "private", "--file", "missing.md", "私有答复"}
	if _, err := parseReply(args, strings.NewReader(""), false); err == nil || !strings.Contains(err.Error(), "不支持 --file") {
		t.Fatalf("private reply was not rejected before reading its file: %v", err)
	}
}

func TestWBAskRouterDialogSkipsBrowserPush(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	privatePane := f.add("private-router", "private", routerName, "claude", sp.routerCwd(""))
	ordinaryPane := f.add("other-session", "ordinary", "agent", "claude", "/work")
	f.panes[privatePane].status = "blocked"
	f.panes[ordinaryPane].status = "blocked"
	sp.privateAskPane = privatePane
	push, err := newWebPush(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	sp.push = push
	notes := sp.dialogNotes(t.Context(), []string{privatePane, ordinaryPane})
	if len(notes) != 1 || notes[0].Tag != ordinaryPane {
		t.Fatalf("expected only the ordinary dialog notification, got %+v", notes)
	}
}
