package collie

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func queueWorkerReceipt(t *testing.T, sp *Super) *Trigger {
	t.Helper()
	sp.st.Workers["worker-1"] = &Worker{Name: "worker-1", Thread: mainThread, PaneID: "wA:p1"}
	rec := httptest.NewRecorder()
	sp.s.superSend(rec, httptest.NewRequest("POST", "/api/super/send", strings.NewReader(`{"to":"worker-1","text":"检查列表"}`)))
	if rec.Code != 202 {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	return sp.st.trigger(sp.st.Entries[0].TriggerID)
}

func TestReceiptGraceKeepsOtherSessionsDelivering(t *testing.T) {
	f, sp, pane := simAgent(t)
	promptConfirmWait = 550 * time.Millisecond
	tr := queueWorkerReceipt(t, sp)
	var text string
	pane.onPrompt = func(prompt string) { text = prompt }
	sp.tick(t.Context())
	sp.mu.Lock()
	view := sp.receiptViewLocked(tr, nil)
	attempt := tr.Deliveries["worker-1"]
	sp.mu.Unlock()
	if view.State != "sending" || view.Submitted == nil || view.Retry ||
		attempt.ReadBack.Until.Sub(*view.Submitted) != 15*time.Second {
		t.Fatalf("fast path did not leave the receipt in its grace period: %+v", view)
	}
	saved, err := triggerByID(sp.db, tr.ID)
	if err != nil || saved == nil || saved.Deliveries["worker-1"].ReadBack == nil {
		t.Fatalf("missing durable grace period: %+v %v", saved, err)
	}

	f.mu.Lock()
	otherPane := f.add("wB", "w", "worker-2", "claude", "/")
	f.panes[otherPane].sim = true
	f.mu.Unlock()
	sp.mu.Lock()
	sp.st.Workers["worker-2"] = &Worker{Name: "worker-2", Thread: mainThread, PaneID: otherPane}
	followup := sp.ingestLocked("system", mainThread, routerName, "后续事项", "", "worker-1", "")
	independent := sp.ingestLocked("system", mainThread, routerName, "另一个会话", "", "worker-2", "")
	sp.mu.Unlock()
	sp.tick(t.Context())
	sp.mu.Lock()
	if got := sp.receiptViewLocked(tr, nil); got.State != "sending" || independent.Status != "delivered" || followup.Status != "queued" {
		t.Fatalf("grace period blocked an unrelated session or allowed same-pane writes: %+v, %s, %s", got, independent.Status, followup.Status)
	}
	sp.mu.Unlock()
	if f.count("agent.prompt") != 2 || f.count("pane.send_text") != 0 {
		t.Fatal("message pasted twice while waiting for a receipt")
	}

	f.mu.Lock()
	pane.quiet = true
	pane.onPrompt = nil
	pane.box = text
	pane.enter()
	f.mu.Unlock()
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "claude"}}
	sp.reconcilePendingReceipts(t.Context(), time.Now(), live, nil)
	sp.mu.Lock()
	assertReconciledReceipt(t, sp, tr, "in_session")
	sp.mu.Unlock()
	if f.count("agent.prompt") != 2 || f.count("pane.send_text") != 0 || f.count("pane.send_keys") != 0 {
		t.Fatal("background read-back wrote to a pane")
	}
	sp.tick(t.Context())
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if followup.Status != "delivered" || f.count("agent.prompt") != 3 || f.count("pane.send_text") != 0 {
		t.Fatal("same-pane follow-up did not resume after confirmation")
	}
}

func TestReceiptRestoresGraceFromInterruptedSubmission(t *testing.T) {
	f, sp, pane := simAgent(t)
	tr := queueWorkerReceipt(t, sp)
	sp.mu.Lock()
	started := sp.beginDeliveryLocked("worker-1", "wA:p1", []*Trigger{tr}, false)
	err := sp.flushLocked()
	sp.mu.Unlock()
	if !started || err != nil {
		t.Fatalf("journal creation: %v %v", started, err)
	}
	// The Hub exited after journaling the pane, before it saved the read-back.
	sp.st, err = loadState(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	tr = sp.st.trigger(tr.ID)
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "claude"}}
	sp.recoverDeliveries(t.Context(), nil, live)
	if got := sp.receiptViewLocked(tr, nil); got.State != "sending" || got.Submitted != nil {
		t.Fatalf("interrupted receipt did not resume the read-back window: %+v", got)
	}
	pane.said = []string{"[collie] 1 new event\n\n#" + tr.ID + " · chat:main · router"}
	sp.reconcilePendingReceipts(t.Context(), time.Now(), live, nil)
	assertReconciledReceipt(t, sp, tr, "in_session")
	if f.count("agent.prompt") != 0 || f.count("pane.send_text") != 0 {
		t.Fatal("recovery repeated an interrupted submission")
	}
}

func TestReceiptRestartWaitsForAwayNode(t *testing.T) {
	for _, reconnect := range []bool{true, false} {
		_, sp, _ := simAgent(t)
		tr := queueWorkerReceipt(t, sp)
		pane := join("wA:p1", "node")
		sp.st.Workers["worker-1"].Machine = "node"
		sp.st.Workers["worker-1"].PaneID = pane
		if !sp.beginDeliveryLocked("worker-1", pane, []*Trigger{tr}, false) {
			t.Fatal("journal interrupted submission")
		}
		now := time.Now().Add(receiptReadBackWait + time.Second)
		away := sp.awayMachines(nil, now)
		sp.recoverDeliveries(t.Context(), away, nil)
		sp.reconcilePendingReceipts(t.Context(), now, nil, away)
		if got := sp.receiptViewLocked(tr, nil); got.State != "sending" || got.Retry {
			t.Fatalf("receipt expired while its node was reconnecting: %+v", got)
		}
		var answered map[string]bool
		if reconnect {
			answered = map[string]bool{"node": true}
		} else {
			now = now.Add(awayGrace)
		}
		// An answered machine listing with no original pane, or an exhausted
		// away grace, lets an expired receipt settle.
		sp.reconcilePendingReceipts(t.Context(), now, nil, sp.awayMachines(answered, now))
		if got := sp.receiptViewLocked(tr, nil); got.State != "unknown" {
			t.Fatalf("expired receipt stayed pending: %+v", got)
		}
	}
}

func expireTestReceipt(t *testing.T, sp *Super, tr *Trigger, target string) {
	t.Helper()
	a := tr.Deliveries[target]
	if a.ReadBack == nil {
		t.Fatalf("missing grace period: %+v", tr.Receipt)
	}
	sp.reconcilePendingReceipts(t.Context(), a.ReadBack.Until.Add(-time.Nanosecond), nil, nil)
	if got := sp.receiptViewLocked(tr, nil); got.State != "sending" {
		t.Fatalf("receipt expired before the deadline: %+v", got)
	}
	sp.reconcilePendingReceipts(t.Context(), a.ReadBack.Until, nil, nil)
}

func TestUnknownReceiptReconcilesExactEvidence(t *testing.T) {
	for _, from := range []string{"screen", "log"} {
		t.Run(from, func(t *testing.T) {
			f, sp, pane := simAgent(t)
			promptConfirmWait = 120 * time.Millisecond
			withLog(t, sp, pane)
			tr := queueWorkerReceipt(t, sp)
			var text string
			pane.onPrompt = func(prompt string) { text = prompt }
			sp.deliver(t.Context(), "worker-1", []*Trigger{tr})
			expireTestReceipt(t, sp, tr, "worker-1")
			if tr.Receipt.State != "unknown" || tr.Receipt.Submitted == nil || tr.Receipt.Confirmed != nil || tr.Receipt.Reason == "" {
				t.Fatalf("initial receipt: %+v", tr.Receipt)
			}
			view := sp.receiptViewLocked(tr, nil)
			if !view.Retry {
				t.Fatal("unknown receipt should allow manual resend")
			}

			probe := "#" + tr.ID + " · "
			pane.status = "working"
			pane.seq++
			pane.said = []string{"unrelated reply referencing " + probe, "[collie] 1 new event\n\n#" + tr.ID + "0 · other event"}
			pane.box = text // The exact event still in the input box has not arrived.
			appendReceiptTestLog(t, pane.log, "assistant", text)
			appendReceiptTestLog(t, pane.log, "user", "different message mentions "+probe)
			live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "claude"}}
			now := time.Now()
			sp.reconcileUnknownReceipts(t.Context(), now, live)
			if tr.Receipt.State != "unknown" {
				t.Fatalf("unrelated work or an unsubmitted draft confirmed the receipt: %+v", tr.Receipt)
			}
			pane.box = ""
			if from == "screen" {
				pane.said = append(pane.said, text)
			} else {
				appendReceiptTestLog(t, pane.log, "user", text)
			}
			sub, unsub := sp.subscribe()
			defer unsub()
			sp.reconcileUnknownReceipts(t.Context(), now.Add(receiptReconcileEvery), live)
			select {
			case <-sub:
			default:
				t.Fatal("receipt update did not wake SSE subscribers")
			}
			assertReconciledReceipt(t, sp, tr, "in_session")
			if update := sp.lateReceiptViewsLocked(time.Now(), nil)[tr.Receipt.EntryID]; update == nil || update.State != "in_session" {
				t.Fatalf("missing cached-chat update: %+v", update)
			}
			if f.count("agent.prompt") != 1 || f.count("pane.send_text") != 0 || f.count("pane.send_keys") != 0 {
				t.Fatal("reconciliation performed an additional write")
			}
		})
	}
}

func TestUnknownReceiptReconcilesExplicitReply(t *testing.T) {
	f, sp, pane := simAgent(t)
	promptConfirmWait = 120 * time.Millisecond
	pane.name, pane.cwd, pane.dropPrompts = sp.routerAgent(), sp.routerDir(), 1
	e, tr, err := sp.sayLocked("检查列表", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sp.deliver(t.Context(), routerName, []*Trigger{tr})
	expireTestReceipt(t, sp, tr, routerName)
	if tr.Receipt.State != "unknown" {
		t.Fatalf("initial receipt: %+v", tr.Receipt)
	}
	sp.Reply(mainThread, "不相关的回复", e.ID, nil)
	if tr.Receipt.State != "unknown" {
		t.Fatalf("reference to an entry ID confirmed the receipt: %+v", tr.Receipt)
	}
	read := f.count("pane.read")
	rec := httptest.NewRecorder()
	sp.s.superReply(rec, httptest.NewRequest("POST", "/api/super/reply", strings.NewReader(fmt.Sprintf(`{"text":"已收到","re":"#%s"}`, tr.ID))))
	if rec.Code != 200 {
		t.Fatalf("reply: %d %s", rec.Code, rec.Body)
	}
	assertReconciledReceipt(t, sp, tr, "delivered")
	if f.count("pane.read") != read {
		t.Fatal("explicit reply required terminal read-back")
	}
}

func TestReceiptReplyConfirmsDuringGrace(t *testing.T) {
	f, sp, pane := simAgent(t)
	promptConfirmWait = 120 * time.Millisecond
	pane.name, pane.cwd, pane.dropPrompts = sp.routerAgent(), sp.routerDir(), 1
	_, tr, err := sp.sayLocked("检查列表", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sp.deliver(t.Context(), routerName, []*Trigger{tr})
	if !sp.routerBusySendingLocked() || sp.receiptViewLocked(tr, nil).State != "sending" {
		t.Fatalf("Router is not awaiting read-back: %+v", tr)
	}
	read := f.count("pane.read")
	sp.Reply(mainThread, "已收到", tr.ID, nil)
	assertReconciledReceipt(t, sp, tr, "delivered")
	if sp.routerBusySendingLocked() || f.count("pane.read") != read {
		t.Fatal("a reply did not release the Router without terminal read-back")
	}
}

func TestReceiptReplyBeforeReadBackEnds(t *testing.T) {
	_, sp, pane := simAgent(t)
	promptConfirmWait = 120 * time.Millisecond
	pane.name, pane.cwd = sp.routerAgent(), sp.routerDir()
	_, tr, err := sp.sayLocked("检查列表", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	pane.onPrompt = func(string) { sp.Reply(mainThread, "已收到", tr.ID, nil) }
	sp.deliver(t.Context(), routerName, []*Trigger{tr})
	assertReconciledReceipt(t, sp, tr, "delivered")
}

func TestUnknownReceiptReconcilesReferencedWorkerReport(t *testing.T) {
	_, sp, pane := simAgent(t)
	promptConfirmWait = 120 * time.Millisecond
	pane.dropPrompts = 1
	tr := queueWorkerReceipt(t, sp)
	sp.deliver(t.Context(), "worker-1", []*Trigger{tr})
	expireTestReceipt(t, sp, tr, "worker-1")
	if err := sp.Report(t.Context(), "worker-1", "另一项任务的进展"); err != nil {
		t.Fatal(err)
	}
	if tr.Receipt.State != "unknown" {
		t.Fatalf("unreferenced worker report confirmed the receipt: %+v", tr.Receipt)
	}
	rec := httptest.NewRecorder()
	sp.s.superReport(rec, httptest.NewRequest("POST", "/api/super/report", strings.NewReader(fmt.Sprintf(`{"worker":"worker-1","text":"已收到","re":"%s"}`, tr.ID))))
	if rec.Code != 200 {
		t.Fatalf("report: %d %s", rec.Code, rec.Body)
	}
	assertReconciledReceipt(t, sp, tr, "in_session")
}

func TestUnknownReceiptReconcileSkipsClosedExpiredAndResent(t *testing.T) {
	f, sp, pane := simAgent(t)
	promptConfirmWait = 120 * time.Millisecond
	tr := queueWorkerReceipt(t, sp)
	var text string
	pane.onPrompt = func(prompt string) { text = prompt }
	sp.deliver(t.Context(), "worker-1", []*Trigger{tr})
	expireTestReceipt(t, sp, tr, "worker-1")
	pane.said = []string{text}
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "claude"}}
	now := time.Now()
	read := f.count("pane.read")
	sp.reconcileUnknownReceipts(t.Context(), now, nil)
	if f.count("pane.read") != read {
		t.Fatal("closed pane was read")
	}
	sp.reconcileUnknownReceipts(t.Context(), now.Add(receiptReconcileFor), live)
	if f.count("pane.read") != read {
		t.Fatal("expired receipt was read")
	}
	rec := httptest.NewRecorder()
	sp.s.superReceiptAction(rec, httptest.NewRequest("POST", "/api/super/receipts",
		strings.NewReader(fmt.Sprintf(`{"action":"resend","ids":[%q]}`, tr.Receipt.EntryID))))
	if rec.Code != 200 {
		t.Fatalf("resend: %d %s", rec.Code, rec.Body)
	}
	next := sp.st.trigger(sp.st.Entries[0].TriggerID)
	var action struct{ Receipts []deliveryReceipt }
	if err := json.Unmarshal(rec.Body.Bytes(), &action); err != nil || len(action.Receipts) != 1 || action.Receipts[0].TriggerID != next.ID {
		t.Fatalf("resend response is missing the new attempt: %+v %v", action, err)
	}
	updates := sp.lateReceiptViewsLocked(time.Now(), sp.s.receiptMachines())
	if got := updates[tr.Receipt.EntryID]; len(updates) != 1 || len(sp.lateReceipts) != 1 || got == nil || got.TriggerID != next.ID || got.State != "queued" {
		t.Fatalf("snapshot should expose only the current queued attempt: %+v", got)
	}
	sp.receiptReconcileAt = time.Time{}
	sp.reconcileUnknownReceipts(t.Context(), now.Add(receiptReconcileEvery), live)
	if err := sp.report(t.Context(), "worker-1", "旧尝试的报告", tr.ID); err != nil {
		t.Fatal(err)
	}
	if tr.Receipt.State != "unknown" || sp.st.trigger(sp.st.Entries[0].TriggerID).Status != "queued" ||
		f.count("pane.read") != read {
		t.Fatal("late evidence touched the superseded receipt or its replacement")
	}
	pane.onPrompt = nil
	promptConfirmWait = time.Second
	sp.deliver(t.Context(), "worker-1", []*Trigger{next})
	update := sp.lateReceiptViewsLocked(time.Now(), nil)[tr.Receipt.EntryID]
	if update == nil || update.TriggerID != next.ID || update.State != "in_session" {
		t.Fatalf("snapshot did not include the retry's fast confirmation: %+v", update)
	}
}

func appendReceiptTestLog(t *testing.T, path, role, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewEncoder(f).Encode(map[string]any{
		"type": role, "message": map[string]string{"role": role, "content": content},
	})
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func assertReconciledReceipt(t *testing.T, sp *Super, tr *Trigger, state string) {
	t.Helper()
	saved, err := triggerByID(sp.db, tr.ID)
	if err != nil || saved == nil {
		t.Fatalf("read saved receipt: %v %+v", err, saved)
	}
	for _, item := range []*Trigger{tr, saved} {
		r := item.Receipt
		if item.Status != "delivered" || r.State != state || r.Confirmed == nil || r.Reason != "" || r.Retry {
			t.Fatalf("receipt did not reconcile: %s %+v", item.Status, r)
		}
	}
}
