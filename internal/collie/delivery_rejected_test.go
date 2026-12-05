package collie

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRejectedRouterCanReceiveWorkAgain(t *testing.T) {
	isolateHistory(t)
	for _, mode := range []string{"manual retry", "switch agent", "legacy turn after restart"} {
		t.Run(mode, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			pane := f.add("old", routerLabel, routerName, "agy", sp.routerDir())
			f.panes[pane].sim = true
			f.onCreate = func(p *fakePane) { p.sim = true }
			entry, event, err := sp.sayLocked("original work", "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			list := []*Trigger{event}
			reason := "Send Message Error: Failed to start a conversation"
			if mode == "switch agent" {
				reason += ": unauthorized"
			}
			for attempt := 0; attempt <= len(routerRetryWait); attempt++ {
				if !sp.beginDeliveryLocked(routerName, pane, list, false) {
					t.Fatal("journal rejected delivery")
				}
				sp.deliveryRejectedLocked(routerName, pane, list, reason)
				if event.Status == "failed" {
					break
				}
				ageRouterTurn(t, sp, true)
			}
			if event.Status != "failed" || event.Receipt.State != "failed" || sp.routerTurn != nil || sp.routerProblem != "" {
				t.Errorf("failure left the Router blocked: receipt=%+v turn=%+v problem=%q", event.Receipt, sp.routerTurn, sp.routerProblem)
			}
			if mode == "legacy turn after restart" {
				if !sp.saveRouterProgressLocked(&routerTurn{Pane: pane, Failed: true, Alerted: true}, false) {
					t.Fatal("save legacy Router turn")
				}
				sp = reopenRouterHub(t, sp)
				if sp.routerTurn != nil || sp.routerProblem != "" {
					t.Fatal("restored an empty failed turn")
				}
			}
			if mode == "switch agent" {
				sp.st.Settings.DreamAt = "off" // The switch tick runs before the retry is queued.
				rec := httptest.NewRecorder()
				sp.s.superSwitchAgent(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
					`{"kind":"claude","model":"replacement-model","machine":"","confirm":true}`)))
				if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"handover":false`) {
					t.Fatalf("switch blocked: %d %s", rec.Code, rec.Body)
				}
				sp.tick(t.Context())
				launchRouter(t, sp)
			}
			if err := sp.retryReceiptLocked(entry, event, event.Receipt); err != nil {
				t.Fatal(err)
			}
			retryEntry, _ := sp.entryLocked(entry.ID)
			retry := sp.st.trigger(retryEntry.TriggerID)
			sp.tick(t.Context())
			if retry.Status != "delivered" || sp.routerTurn == nil || (mode == "switch agent" && sp.routerTurn.Pane == pane) {
				t.Fatalf("receipt retry did not reach the Router: status=%s turn=%+v", retry.Status, sp.routerTurn)
			}
		})
	}
}

func TestCanceledRejectedDeliveryUnblocksTarget(t *testing.T) {
	for _, target := range []string{routerName, "worker-1"} {
		t.Run(target, func(t *testing.T) {
			f, sp, workerPane := simAgent(t)
			sp.st.Settings.Paused = false
			pane := "wA:p1"
			routerPane := f.add("router", routerLabel, routerName, "claude", sp.routerDir())
			f.panes[routerPane].sim = true
			var original *Trigger
			var worker *Worker
			if target == routerName {
				pane = routerPane
				original = sp.Ingest("timer", mainThread, "timer", "old request", "", target, "")
			} else {
				worker = &Worker{Name: target, Kind: "claude", Thread: mainThread, Status: "idle", PaneID: pane, Task: "old brief"}
				sp.st.Workers[target] = worker
				original = sp.Ingest("system", mainThread, routerName, workerBrief("collie", worker), "", target, target)
			}
			list := []*Trigger{original}
			if !sp.beginDeliveryLocked(target, pane, list, false) {
				t.Fatal("journal rejected delivery")
			}
			sp.deliveryRejectedLocked(target, pane, list, "Send Message Error")
			if !sp.updateDeliveryLocked(list, nil, func(tr *Trigger) {
				if target == routerName {
					tr.Status = "ignored"
				} else {
					tr.Targets = []string{routerName}
				}
			}) {
				t.Fatal("cancel or retarget the queued retry")
			}
			followup := sp.Ingest("timer", mainThread, "timer", "new request", "", target, "")
			sp.tick(t.Context())
			if followup.Status != "delivered" {
				t.Fatalf("new request is stuck: %s", followup.Status)
			}
			if worker != nil {
				saved, err := loadState(sp.db)
				if err != nil || worker.RetryBrief != "" || saved.Workers[target].RetryBrief != "" ||
					len(workerPane.said) != 1 || strings.Contains(workerPane.said[0], "old brief") {
					t.Fatalf("obsolete worker retry survived: worker=%+v err=%v", worker, err)
				}
			} else if sp.routerTurn == nil || len(sp.routerTurn.Rejected) != 0 {
				t.Fatalf("obsolete Router retry survived: %+v", sp.routerTurn)
			}
		})
	}
}

func TestUntrackedRejectedRetryReadBack(t *testing.T) {
	for _, result := range []string{"working", "unconfirmed"} {
		t.Run(result, func(t *testing.T) {
			f, sp, pane := simAgent(t)
			worker := &Worker{Name: "worker-1", Kind: "agy", Thread: "chat:other", Status: "idle", PaneID: "wA:p1", Task: "original brief"}
			sp.st.Workers[worker.Name] = worker
			sp.st.Settings.Paused = false
			pane.kind, pane.sim, pane.screen = "agy", false, "❯"
			original := sp.Ingest("system", worker.Thread, routerName, workerBrief("collie", worker), "", worker.Name, worker.Name)
			sends := 0
			pane.onPrompt = func(string) {
				sends++
				if sends == 1 {
					pane.screen = sendFailure + "\n❯"
				} else if result == "working" {
					// The CLI folds the prompt and starts work before any event echo or log.
					pane.status, pane.seq = "working", pane.seq+1
				}
			}
			sp.tick(t.Context())
			worker.ResumeAt = time.Now().Add(-time.Second)
			sp.tick(t.Context())
			want := "failed"
			if result == "working" {
				want = "delivered"
			}
			if sends != 2 || original.Status != want || worker.RetryBrief != "" || f.count("pane.send_text") != 0 {
				t.Fatalf("untracked retry: sends=%d trigger=%s retry=%q", sends, original.Status, worker.RetryBrief)
			}
		})
	}
}

func TestRejectedWorkerDoesNotPublishFailedTransaction(t *testing.T) {
	_, sp, _ := simAgent(t)
	worker := &Worker{Name: "worker-1", Thread: mainThread, Status: "idle", PaneID: "wA:p1", Task: "original brief", Resumed: len(routerRetryWait)}
	sp.st.Workers[worker.Name] = worker
	original := sp.Ingest("system", worker.Thread, routerName, workerBrief("collie", worker), "", worker.Name, worker.Name)
	list := []*Trigger{original}
	if !sp.beginDeliveryLocked(worker.Name, worker.PaneID, list, false) {
		t.Fatal("journal rejected delivery")
	}
	if _, err := sp.db.Exec(`CREATE TRIGGER reject_failure BEFORE UPDATE ON triggers
		WHEN NEW.status = 'failed' BEGIN SELECT RAISE(ABORT, 'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	sp.deliveryRejectedLocked(worker.Name, worker.PaneID, list, "Send Message Error")
	if worker.RuntimeError || worker.Resumed != len(routerRetryWait) || routerHasWorkerError(sp, worker.Name) ||
		original.Status != "queued" || len(original.Deliveries) != 1 {
		t.Fatalf("failed transaction leaked into memory: worker=%+v trigger=%+v", worker, original)
	}
}

func TestRejectedDeliveryPayloadStop(t *testing.T) {
	for _, target := range []string{routerName, "worker-1"} {
		t.Run(target, func(t *testing.T) {
			_, sp, _ := simAgent(t)
			pane := "wA:p1"
			text := "original request"
			var worker *Worker
			if target != routerName {
				worker = &Worker{Name: target, Thread: mainThread, Status: "idle", PaneID: pane}
				sp.st.Workers[target] = worker
				text = workerBrief("collie", worker)
			}
			tr := sp.Ingest("system", mainThread, routerName, text, "", target, target)
			batch := []*Trigger{tr}
			if !sp.beginDeliveryLocked(target, pane, batch, false) {
				t.Fatal("journal rejected delivery")
			}
			sp.deliveryRejectedLocked(target, pane, batch, "Send Message Error: Failed to start a conversation: HTTP 413 Payload Too Large")
			if tr.Status != "failed" || sp.routerTurn != nil || !strings.Contains(chatEvents(sp), payloadStopNotice) {
				t.Fatalf("oversized request: trigger=%s turn=%+v events=%s", tr.Status, sp.routerTurn, chatEvents(sp))
			}
			if worker != nil && (worker.recovery() != "error" || !worker.ResumeAt.IsZero() || !routerHasWorkerError(sp, worker.Name)) {
				t.Fatalf("oversized worker request: %+v", worker)
			}
		})
	}
}
