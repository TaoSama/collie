package collie

import (
	"strings"
	"testing"
	"time"
)

func TestRejectedRetryIgnoresStaleEchoAcrossWorkerRouterAndReload(t *testing.T) {
	t.Run("worker_untracked_stale_echo_and_reload", func(t *testing.T) {
		for _, mode := range []string{"in_memory_expire", "reload_expire", "reload_then_new_echo"} {
			t.Run(mode, func(t *testing.T) {
				f, sp, pane := simAgent(t)
				worker := &Worker{Name: "worker-1", Kind: "agy", Thread: "chat:other", Status: "idle", PaneID: "wA:p1", Task: "original brief"}
				sp.st.Workers[worker.Name] = worker
				sp.st.Settings.Paused = false
				pane.kind, pane.sim, pane.screen = "agy", false, "❯"
				original := sp.Ingest("system", worker.Thread, routerName, workerBrief("collie", worker), "", worker.Name, worker.Name)

				var payload string
				sends := 0
				pane.onPrompt = func(s string) {
					sends++
					payload = s
					if sends == 1 {
						// Rejected attempt still left an echo of the same trigger ID above the prompt.
						pane.screen = "❯ " + s + "\n" + sendFailure + "\n❯"
					}
					// Attempt #2 returns RPC ok without drawing any new echo or writing a log.
				}

				sp.tick(t.Context())
				if sends != 1 || original.Status != "queued" || worker.RetryBrief != original.ID {
					t.Fatalf("first rejection: sends=%d status=%s retry=%q", sends, original.Status, worker.RetryBrief)
				}

				worker.ResumeAt = time.Now().Add(-time.Second)
				sp.tick(t.Context())
				attempt := original.Deliveries[worker.Name]
				if sends != 2 || original.Status != "queued" || attempt.ReadBack == nil ||
					attempt.Baseline == nil || !attempt.Baseline.ScreenOK || attempt.Baseline.Seen != 1 ||
					f.count("pane.send_text") != 0 || f.count("pane.send_keys") != 0 {
					t.Fatalf("after retry sync: sends=%d status=%s attempt=%+v pastes=%d keys=%d",
						sends, original.Status, attempt, f.count("pane.send_text"), f.count("pane.send_keys"))
				}

				targetSp := sp
				if mode != "in_memory_expire" {
					targetSp = reopenRouterHub(t, sp)
				}
				tr := targetSp.st.trigger(original.ID)
				w := targetSp.st.Workers[worker.Name]
				rb := tr.Deliveries[worker.Name].ReadBack
				if rb == nil || tr.Deliveries[worker.Name].Baseline == nil || tr.Deliveries[worker.Name].Baseline.Seen != 1 {
					t.Fatalf("%s: lost persisted retry baseline after reload: %+v", mode, tr.Deliveries[worker.Name])
				}

				live := map[string]liveAgent{worker.Name: {Pane: worker.PaneID, Kind: "agy", Status: "idle"}}
				targetSp.reconcilePendingReceipts(t.Context(), rb.Until.Add(-time.Second), live, nil)
				if tr.Status != "queued" || w.RetryBrief != tr.ID {
					t.Fatalf("%s: stale rejected echo falsely confirmed retry before deadline: status=%s retry=%q",
						mode, tr.Status, w.RetryBrief)
				}

				if mode == "reload_then_new_echo" {
					pane.screen = "❯ " + payload + "\n" + sendFailure + "\n❯ " + payload + "\n❯"
					targetSp.reconcilePendingReceipts(t.Context(), rb.Until.Add(-500*time.Millisecond), live, nil)
					if tr.Status != "delivered" || w.RetryBrief != "" {
						t.Fatalf("new echo after reload did not confirm retry: status=%s retry=%q", tr.Status, w.RetryBrief)
					}
				} else {
					targetSp.reconcilePendingReceipts(t.Context(), rb.Until, live, nil)
					if tr.Status != "failed" || w.RetryBrief != "" {
						t.Fatalf("%s: expired retry with only stale echo did not fail: status=%s retry=%q",
							mode, tr.Status, w.RetryBrief)
					}
				}
				if f.count("agent.prompt") != 2 || f.count("pane.send_text") != 0 || f.count("pane.send_keys") != 0 {
					t.Fatalf("%s: unexpected terminal writes: prompts=%d pastes=%d keys=%d",
						mode, f.count("agent.prompt"), f.count("pane.send_text"), f.count("pane.send_keys"))
				}
			})
		}
	})

	t.Run("router_timer_stale_echo_and_reload", func(t *testing.T) {
		for _, mode := range []string{"in_memory_expire", "reload_then_new_echo"} {
			t.Run(mode, func(t *testing.T) {
				f := newFakeHerdr(t)
				sp := newRouterTestSuper(t, f)
				wait := promptConfirmWait
				promptConfirmWait = time.Second
				t.Cleanup(func() { promptConfirmWait = wait })

				paneID := f.add("router", routerLabel, routerName, "agy", sp.routerDir())
				pane := f.panes[paneID]
				pane.sim, pane.status, pane.screen = false, "idle", "❯"
				tr := sp.Ingest("timer", mainThread, "timer", "nightly check", "", routerName, "")

				var payload string
				sends := 0
				pane.onPrompt = func(s string) {
					sends++
					payload = s
					if sends == 1 {
						pane.screen = "❯ " + s + "\n" + sendFailure + "\n❯"
					}
				}

				sp.tick(t.Context())
				if sends != 1 || tr.Status != "queued" || sp.routerTurn == nil || len(sp.routerTurn.Rejected) != 1 {
					t.Fatalf("first router rejection: sends=%d status=%s turn=%+v", sends, tr.Status, sp.routerTurn)
				}

				ageRouterTurn(t, sp, true)
				sp.tick(t.Context())
				attempt := tr.Deliveries[routerName]
				if sends != 2 || tr.Status != "queued" || attempt.ReadBack == nil ||
					attempt.Baseline == nil || !attempt.Baseline.ScreenOK || attempt.Baseline.Seen != 1 {
					t.Fatalf("router retry sync: sends=%d status=%s attempt=%+v", sends, tr.Status, attempt)
				}

				targetSp := sp
				if mode == "reload_then_new_echo" {
					targetSp = reopenRouterHub(t, sp)
				}
				cur := targetSp.st.trigger(tr.ID)
				rb := cur.Deliveries[routerName].ReadBack
				live := map[string]liveAgent{routerName: {Pane: paneID, Kind: "agy", Status: "idle"}}

				targetSp.reconcilePendingReceipts(t.Context(), rb.Until.Add(-time.Second), live, nil)
				if cur.Status != "queued" || targetSp.routerTurn == nil || len(targetSp.routerTurn.Rejected) != 1 {
					t.Fatalf("%s: stale echo falsely confirmed router retry: status=%s turn=%+v",
						mode, cur.Status, targetSp.routerTurn)
				}

				if mode == "reload_then_new_echo" {
					pane.screen = "❯ " + payload + "\n" + sendFailure + "\n❯ " + payload + "\n❯"
					targetSp.reconcilePendingReceipts(t.Context(), rb.Until.Add(-500*time.Millisecond), live, nil)
					if cur.Status != "delivered" || targetSp.routerTurn == nil || len(targetSp.routerTurn.Rejected) != 0 {
						t.Fatalf("new router echo after reload did not confirm: status=%s turn=%+v", cur.Status, targetSp.routerTurn)
					}
				} else {
					targetSp.reconcilePendingReceipts(t.Context(), rb.Until, live, nil)
					if cur.Status != "failed" || (targetSp.routerTurn != nil && len(targetSp.routerTurn.Rejected) != 0) ||
						!strings.Contains(chatEvents(targetSp), "#"+cur.ID) {
						t.Fatalf("expired router retry with stale echo: status=%s turn=%+v events=%q",
							cur.Status, targetSp.routerTurn, chatEvents(targetSp))
					}
				}
				if f.count("agent.prompt") != 2 || f.count("pane.send_text") != 0 || f.count("pane.send_keys") != 0 {
					t.Fatalf("%s: unexpected router terminal writes: prompts=%d pastes=%d keys=%d",
						mode, f.count("agent.prompt"), f.count("pane.send_text"), f.count("pane.send_keys"))
				}
			})
		}
	})
}

func TestRejectedRetryBaselineGuardsLogAndUnknownReconcile(t *testing.T) {
	f, sp, pane := simAgent(t)
	withLog(t, sp, pane)
	worker := &Worker{Name: "worker-1", Kind: "claude", Thread: mainThread, Status: "idle", PaneID: "wA:p1", Task: "tracked brief"}
	sp.st.Workers[worker.Name] = worker
	sp.st.Settings.Paused = false
	pane.kind, pane.sim, pane.screen = "claude", false, "────\n❯\n────\n"

	e := sp.addEntryLocked("event", mainThread, "派出 worker-1", worker.Name, "spawn")
	tr := sp.Ingest("system", mainThread, routerName, workerBrief("collie", worker), "", worker.Name, worker.Name)
	trackReceipt(e, tr, worker.Name, "")

	// Simulate an earlier rejected attempt that already left both an echo and an old log entry.
	oldPrompt := sp.deliveryPrompt(worker.Name, "collie", []*Trigger{tr}, larkDelivery{}, false, 0)
	pane.screen = "❯ " + oldPrompt + "\n────\n❯\n────\n"
	appendReceiptTestLog(t, pane.log, "user", oldPrompt)
	if !sp.beginDeliveryLocked(worker.Name, worker.PaneID, []*Trigger{tr}, false) {
		t.Fatal("journal initial attempt")
	}
	sp.deliveryRejectedLocked(worker.Name, worker.PaneID, []*Trigger{tr}, sendFailure)

	// Retry does nothing new on screen or in the log.
	pane.onPrompt = func(string) {}
	worker.ResumeAt = time.Now().Add(-time.Second)
	sp.tick(t.Context())

	rb := tr.Deliveries[worker.Name].ReadBack
	base := tr.Deliveries[worker.Name].Baseline
	if tr.Status != "queued" || rb == nil || base == nil || !base.ScreenOK || base.Seen != 1 || !base.LogOK || base.Log.Generation == "" {
		t.Fatalf("expected persisted screen+log baseline on retry: status=%s rb=%+v base=%+v", tr.Status, rb, base)
	}

	live := map[string]liveAgent{worker.Name: {Pane: worker.PaneID, Kind: "claude", Status: "idle"}}
	sp.reconcilePendingReceipts(t.Context(), rb.Until.Add(-time.Second), live, nil)
	if tr.Status != "queued" {
		t.Fatalf("old screen echo or old log entry confirmed retry during grace: status=%s", tr.Status)
	}

	// Expire grace -> receipt turns unknown while retaining the retry baseline.
	sp.reconcilePendingReceipts(t.Context(), rb.Until, live, nil)
	if tr.Status != "failed" || tr.Receipt.State != "unknown" || tr.Receipt.Baseline == nil {
		t.Fatalf("expired tracked retry lost unknown state or baseline: status=%s receipt=%+v", tr.Status, tr.Receipt)
	}
	if view := sp.receiptViewLocked(tr, nil); view.Baseline != nil {
		t.Fatalf("receiptViewLocked leaked internal baseline: %+v", view.Baseline)
	}

	// Late 5-minute reconcile must ALSO ignore the old echo and old log entry.
	now := time.Now()
	sp.reconcileUnknownReceipts(t.Context(), now, live)
	if tr.Receipt.State != "unknown" || tr.Status != "failed" {
		t.Fatalf("late reconcile falsely confirmed retry from old evidence: status=%s receipt=%+v", tr.Status, tr.Receipt)
	}

	// Appending a genuinely NEW log entry after the baseline cursor DOES confirm it.
	appendReceiptTestLog(t, pane.log, "user", oldPrompt)
	sp.reconcileUnknownReceipts(t.Context(), now.Add(receiptReconcileEvery), live)
	if tr.Receipt.State != "in_session" || tr.Status != "delivered" || tr.Receipt.Baseline != nil {
		t.Fatalf("new log entry past baseline did not confirm late receipt: status=%s receipt=%+v", tr.Status, tr.Receipt)
	}
	if f.count("agent.prompt") != 1 || f.count("pane.send_text") != 0 {
		t.Fatalf("unexpected sends: prompts=%d pastes=%d", f.count("agent.prompt"), f.count("pane.send_text"))
	}
}

func TestRejectedRetryWithoutBaselineStaysUncertain(t *testing.T) {
	_, sp, pane := simAgent(t)
	withLog(t, sp, pane)
	worker := &Worker{Name: "worker-1", Kind: "claude", Thread: "chat:other", Status: "idle", PaneID: "wA:p1", Task: "brief"}
	sp.st.Workers[worker.Name] = worker
	tr := sp.Ingest("system", worker.Thread, routerName, workerBrief("collie", worker), "", worker.Name, worker.Name)
	oldPrompt := sp.deliveryPrompt(worker.Name, "collie", []*Trigger{tr}, larkDelivery{}, false, 0)
	pane.kind, pane.sim, pane.screen = "claude", false, "❯ "+oldPrompt+"\n────\n❯\n────\n"
	appendReceiptTestLog(t, pane.log, "user", oldPrompt)

	// Stage a retrying delivery that lacks any persisted baseline (e.g. baseline read failed).
	worker.RetryBrief = tr.ID
	submitted := receiptTime()
	if !sp.beginDeliveryLocked(worker.Name, worker.PaneID, []*Trigger{tr}, false) ||
		!sp.deferDeliveryReadBackLocked(worker.Name, []*Trigger{tr}, promptUnknown.why(), submitted) {
		t.Fatal("could not stage retrying delivery without baseline")
	}

	rb := tr.Deliveries[worker.Name].ReadBack
	live := map[string]liveAgent{worker.Name: {Pane: worker.PaneID, Kind: "claude", Status: "idle"}}
	sp.reconcilePendingReceipts(t.Context(), rb.Until.Add(-time.Second), live, nil)
	if tr.Status != "queued" || worker.RetryBrief != tr.ID {
		t.Fatalf("retry without baseline confirmed from unanchored evidence: status=%s retry=%q", tr.Status, worker.RetryBrief)
	}

	sp.reconcilePendingReceipts(t.Context(), rb.Until, live, nil)
	if tr.Status != "failed" || worker.RetryBrief != "" {
		t.Fatalf("retry without baseline did not expire failed: status=%s retry=%q", tr.Status, worker.RetryBrief)
	}
}
