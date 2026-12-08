package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueuedPromptRecognitionAndImmediateSendAllKinds(t *testing.T) {
	t.Run("antigravity attributable queued below composer triggers alt+m and confirms", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
		promptConfirmWait = 1200 * time.Millisecond
		promptQueueFlushWait = 1200 * time.Millisecond
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			promptQueueFlushWait = origFlush
		})

		tr := queueWorkerReceipt(t, sp)
		sp.st.Workers["worker-1"].Kind = "antigravity"
		probe := receiptProbe(tr.ID)

		pane.kind = "antigravity"
		pane.sim = false
		pane.status = "done" // stale herdr status while busy
		pane.screen = strings.Join([]string{
			"● Step 2/6 running...",
			"────────────────────────────────────────",
			">",
			"────────────────────────────────────────",
			"▸ [collie] #t900 · earlier (alt+m to send immediately)",
			"  Press up to edit queued messages   auto · model",
		}, "\n")
		pane.onPrompt = func(string) {
			pane.screen = strings.Join([]string{
				"● Step 2/6 running...",
				"────────────────────────────────────────",
				">",
				"────────────────────────────────────────",
				"▸ [collie] #t900 · earlier (alt+m to send immediately)",
				"▸ [collie] " + probe + "chat:main (alt+m to send immediately)",
				"  Press up to edit queued messages   auto · model",
			}, "\n")
		}
		var sentKeys [][]string
		pane.onKeys = func(keys []string) {
			sentKeys = append(sentKeys, slices.Clone(keys))
			if slices.Equal(keys, []string{"alt+m"}) {
				pane.screen = strings.Join([]string{
					"● Step 2/6 running...",
					"────────────────────────────────────────",
					">",
					"────────────────────────────────────────",
					"▸ [collie] #t900 · earlier (alt+m to send immediately)",
					"  Press up to edit queued messages   auto · model",
				}, "\n")
			}
		}

		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		if tr.Status != "delivered" || tr.Receipt == nil || tr.Receipt.State != "in_session" {
			t.Fatalf("antigravity queued prompt misjudged: status=%s receipt=%+v", tr.Status, tr.Receipt)
		}
		if len(sentKeys) != 1 || !slices.Equal(sentKeys[0], []string{"alt+m"}) {
			t.Fatalf("expected one alt+m immediate-send, got %v", sentKeys)
		}
		if f.count("agent.prompt") != 1 {
			t.Fatalf("expected single prompt submit, got %d", f.count("agent.prompt"))
		}
	})

	t.Run("antigravity attributable queued above composer stays delivered even when mid-tool keeps queue", func(t *testing.T) {
		_, sp, pane := simAgent(t)
		origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
		promptConfirmWait = 1200 * time.Millisecond
		promptQueueFlushWait = 400 * time.Millisecond
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			promptQueueFlushWait = origFlush
		})

		tr := queueWorkerReceipt(t, sp)
		sp.st.Workers["worker-1"].Kind = "agy"
		probe := receiptProbe(tr.ID)

		pane.kind = "agy"
		pane.sim = false
		pane.status = "working"
		pane.screen = "⠋ Running tool... (4s · esc to cancel)\n────────\n>\n────────\nesc to cancel   auto"
		pane.onPrompt = func(string) {
			pane.screen = strings.Join([]string{
				"⠋ Running tool... (5s · esc to cancel)",
				"▸ [collie] " + probe + "chat:main (alt+m to send immediately)",
				"────────",
				">",
				"────────",
				"  Press up to edit queued messages   auto",
			}, "\n")
		}
		var sentKeys [][]string
		pane.onKeys = func(keys []string) {
			sentKeys = append(sentKeys, slices.Clone(keys))
			// Queue intentionally does not drain immediately while a tool runs.
		}

		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		if tr.Status != "delivered" || tr.Receipt == nil || tr.Receipt.State != "in_session" {
			t.Fatalf("queued prompt failed when tool did not preempt immediately: status=%s receipt=%+v", tr.Status, tr.Receipt)
		}
		if len(sentKeys) != 1 || !slices.Equal(sentKeys[0], []string{"alt+m"}) {
			t.Fatalf("expected one alt+m attempt, got %v", sentKeys)
		}
	})

	t.Run("claude queued prompt triggers ctrl+x ctrl+s on attributable screen and log paths", func(t *testing.T) {
		for _, viaLog := range []bool{false, true} {
			name := "screen"
			if viaLog {
				name = "log-enqueue"
			}
			t.Run(name, func(t *testing.T) {
				_, sp, pane := simAgent(t)
				if viaLog {
					withLog(t, sp, pane)
				}
				origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
				promptConfirmWait = 1200 * time.Millisecond
				promptQueueFlushWait = 1200 * time.Millisecond
				t.Cleanup(func() {
					promptConfirmWait = origConfirm
					promptQueueFlushWait = origFlush
				})

				tr := queueWorkerReceipt(t, sp)
				sp.st.Workers["worker-1"].Kind = "claude"
				probe := receiptProbe(tr.ID)

				pane.kind = "claude"
				pane.sim = false
				pane.status = "working"
				pane.screen = "✶ Thinking… (4s · esc to interrupt)\n────────\n❯ \n────────\n  esc to interrupt"
				pane.onPrompt = func(text string) {
					preview := "▸ [collie] " + probe + "chat:main"
					if viaLog {
						preview = "▸ [collie] 1 new event..."
						appendClaudeQueueLog(t, pane.log, text)
					}
					pane.screen = strings.Join([]string{
						"✶ Thinking… (5s · esc to interrupt)",
						preview,
						"────────",
						"❯ ",
						"────────",
						"  Press up to edit queued messages · ctrl+x ctrl+s",
					}, "\n")
				}
				var sentKeys [][]string
				pane.onKeys = func(keys []string) {
					sentKeys = append(sentKeys, slices.Clone(keys))
					if slices.Equal(keys, []string{"ctrl+x", "ctrl+s"}) {
						pane.screen = "✶ Thinking… (6s · esc to interrupt)\n────────\n❯ \n────────\n  esc to interrupt"
					}
				}

				sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

				if tr.Status != "delivered" || tr.Receipt == nil || tr.Receipt.State != "in_session" {
					t.Fatalf("claude queued prompt misjudged: status=%s receipt=%+v", tr.Status, tr.Receipt)
				}
				if len(sentKeys) != 1 || !slices.Equal(sentKeys[0], []string{"ctrl+x", "ctrl+s"}) {
					t.Fatalf("expected one ctrl+x ctrl+s immediate-send, got %v", sentKeys)
				}
			})
		}
	})

	t.Run("codex attributable queued steering confirms without sending interrupt keys", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			screen func(probe string) string
		}{
			{
				name: "arrow-queued-hint",
				screen: func(probe string) string {
					return strings.Join([]string{
						"• Working (12s • esc to interrupt)",
						"↳ [collie] " + probe + "chat:main",
						"  alt + ↑ edit",
						"› Ask Codex to do anything",
					}, "\n")
				},
			},
			{
				name: "submit-after-tool-call-header",
				screen: func(probe string) string {
					return strings.Join([]string{
						"• Working (12s • esc to interrupt)",
						"Messages to be submitted after next tool call (press esc to interrupt and send immediately)",
						"  [collie] " + probe + "chat:main",
						"› Ask Codex to do anything",
					}, "\n")
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f, sp, pane := simAgent(t)
				origConfirm := promptConfirmWait
				promptConfirmWait = 1200 * time.Millisecond
				t.Cleanup(func() { promptConfirmWait = origConfirm })

				tr := queueWorkerReceipt(t, sp)
				sp.st.Workers["worker-1"].Kind = "codex"
				probe := receiptProbe(tr.ID)

				pane.kind = "codex"
				pane.sim = false
				pane.status = "working"
				pane.screen = "• Working (10s • esc to interrupt)\n› Ask Codex to do anything"
				pane.onPrompt = func(string) {
					pane.screen = tc.screen(probe)
				}

				sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

				if tr.Status != "delivered" || tr.Receipt == nil || tr.Receipt.State != "in_session" {
					t.Fatalf("codex queued prompt misjudged: status=%s receipt=%+v", tr.Status, tr.Receipt)
				}
				if f.count("pane.send_keys") != 0 {
					t.Fatalf("codex must not send extra interrupt/flush keys, sent %d", f.count("pane.send_keys"))
				}
			})
		}
	})
}

// Review r1 P1 #1: anonymous or unrelated queued previews must never confirm
// delivery or trigger immediate-send keys; they only keep read-back waiting.
func TestReviewR1UnrelatedQueue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		queue string
	}{
		{"anonymous-truncated-collie", "▸ [collie] 1 new event... (alt+m to send immediately)"},
		{"other-event-id", "▸ [collie] #t999 · other event (alt+m to send immediately)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, sp, pane := simAgent(t)
			origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
			promptConfirmWait = 700 * time.Millisecond
			promptQueueFlushWait = 400 * time.Millisecond
			t.Cleanup(func() {
				promptConfirmWait = origConfirm
				promptQueueFlushWait = origFlush
			})

			tr := queueWorkerReceipt(t, sp)
			sp.st.Workers["worker-1"].Kind = "antigravity"
			pane.kind = "antigravity"
			pane.sim = false
			pane.status = "done" // stale status while busy
			pane.screen = "⠋ Running step... (5s · esc to cancel)\n────────\n>\n────────\nesc to cancel   auto"
			pane.onPrompt = func(string) {
				// Current delivery was dropped while an unrelated Collie item entered the queue.
				pane.screen = strings.Join([]string{
					"⠋ Running step... (6s · esc to cancel)",
					"────────",
					">",
					"────────",
					tc.queue,
					"  Press up to edit queued messages   auto",
				}, "\n")
			}

			sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

			if tr.Status == "delivered" || (tr.Receipt != nil && tr.Receipt.State == "in_session") {
				t.Fatalf("unrelated queue falsely confirmed delivery: status=%s receipt=%+v", tr.Status, tr.Receipt)
			}
			if f.count("pane.send_keys") != 0 {
				t.Fatalf("unrelated queue triggered shortcut keys: %d", f.count("pane.send_keys"))
			}
			view := sp.receiptViewLocked(tr, nil)
			if view.State != "sending" {
				t.Fatalf("expected deferred sending state for further read-back, got %+v", view)
			}
			// Reconcile while anonymous queue is still visible pauses the grace timer instead of failing.
			live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "antigravity", Status: "done"}}
			sp.reconcilePendingReceipts(context.Background(), time.Now().Add(time.Minute), live, nil)
			if tr.Status == "failed" {
				t.Fatalf("anonymous queue caused premature failure while pane was active")
			}
		})
	}
}

// Review r1 P1 #2: switching to a blocked approval right before flushQueuedPrompt
// must never inject shortcut keys into the approval panel.
func TestReviewR1FreshApproval(t *testing.T) {
	for _, kind := range []string{"agy", "claude"} {
		t.Run(kind, func(t *testing.T) {
			f, sp, pane := simAgent(t)
			origFlush := promptQueueFlushWait
			promptQueueFlushWait = 400 * time.Millisecond
			t.Cleanup(func() { promptQueueFlushWait = origFlush })

			pane.kind = kind
			pane.sim = false
			pane.status = "blocked"
			pane.screen = cursorTrust
			pane.detection = cursorTrust

			before := promptLook{kind: kind, status: "working", queued: 0, queuedTotal: 0}
			if err := sp.s.herdr.flushQueuedPrompt(context.Background(), "wA:p1", "#t1 · ", before, false); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if f.count("pane.send_keys") != 0 {
				t.Fatalf("injected keys into fresh approval panel: send_keys=%d", f.count("pane.send_keys"))
			}
		})
	}

	t.Run("approval-appears-between-queue-read-and-flush", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
		promptConfirmWait = 1200 * time.Millisecond
		promptQueueFlushWait = 400 * time.Millisecond
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			promptQueueFlushWait = origFlush
		})

		tr := queueWorkerReceipt(t, sp)
		sp.st.Workers["worker-1"].Kind = "agy"
		probe := receiptProbe(tr.ID)
		pane.kind = "agy"
		pane.sim = false
		pane.status = "working"
		pane.screen = "⠋ Running... (3s · esc to cancel)\n────────\n>\n────────\nesc to cancel   auto"
		pane.onPrompt = func(string) {
			pane.screen = "⠋ Running... (4s · esc to cancel)\n────────\n>\n────────\n▸ [collie] " + probe + "chat:main (alt+m to send immediately)\n  Press up to edit queued messages   auto"
			// The next detection read sees a newly opened approval dialog.
			pane.detection = cursorTrust
		}

		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		if f.count("pane.send_keys") != 0 {
			t.Fatalf("sent shortcut keys when approval appeared on detection screen: %d", f.count("pane.send_keys"))
		}
	})
}

// Review r1 P1 #3: pre-retry check must settle delayed attributable queued items
// without re-pasting, send protected Enter (never re-paste) for delayed drafts,
// and hold on unreadable evidence or anonymous queues.
func TestReviewR1RetryQueuedEvent(t *testing.T) {
	f, sp, pane := simAgent(t)
	origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
	promptConfirmWait = 500 * time.Millisecond
	routerSendRetryWaits = []time.Duration{5 * time.Second}
	t.Cleanup(func() {
		promptConfirmWait = origConfirm
		routerSendRetryWaits = origWaits
	})

	now := time.Date(2026, 12, 8, 16, 40, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }
	tr := queueWorkerReceipt(t, sp)
	sp.st.Workers["worker-1"].Kind = "antigravity"
	pane.kind = "antigravity"
	pane.sim = false
	pane.status = "idle"
	pane.screen = "────────\n>\n────────\n? for shortcuts   auto"

	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "antigravity", Status: "idle"}}
	now = tr.Deliveries["worker-1"].ReadBack.Until
	sp.reconcilePendingReceipts(context.Background(), now, live, nil)
	if tr.RetryCount != 1 {
		t.Fatalf("expected retry 1 scheduled, got %+v", tr)
	}

	// During backoff, the original event arrived in the Antigravity queue (not yet in transcript).
	pane.status = "working"
	pane.screen = strings.Join([]string{
		"⠋ Working... (8s · esc to cancel)",
		"────────",
		">",
		"────────",
		"▸ [collie] " + receiptProbe(tr.ID) + "chat:main (alt+m to send immediately)",
		"  Press up to edit queued messages   auto",
	}, "\n")
	if !receiptOnScreen(pane.screen, "antigravity", tr.ID) {
		t.Fatal("screen parser must recognize attributable queued event")
	}

	now = tr.RetryAt
	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	if tr.Status != "delivered" || tr.Receipt.State != "in_session" {
		t.Fatalf("delayed queued event was not settled: status=%s receipt=%+v", tr.Status, tr.Receipt)
	}
	if f.count("agent.prompt") != 1 {
		t.Fatalf("re-pasted already queued event: agent.prompt=%d", f.count("agent.prompt"))
	}
}

func TestReviewR1RetryOriginalDraft(t *testing.T) {
	f, sp, pane := simAgent(t)
	origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
	promptConfirmWait = 500 * time.Millisecond
	routerSendRetryWaits = []time.Duration{5 * time.Second}
	t.Cleanup(func() {
		promptConfirmWait = origConfirm
		routerSendRetryWaits = origWaits
	})

	now := time.Date(2026, 12, 8, 16, 40, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }
	tr := queueWorkerReceipt(t, sp)
	sp.st.Workers["worker-1"].Kind = "codex"
	pane.kind = "codex"
	pane.sim = false
	pane.status = "idle"
	pane.screen = "› Ask Codex to do anything"

	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "codex", Status: "idle"}}
	now = tr.Deliveries["worker-1"].ReadBack.Until
	sp.reconcilePendingReceipts(context.Background(), now, live, nil)
	if tr.RetryCount != 1 {
		t.Fatalf("expected retry 1 scheduled, got %+v", tr)
	}

	// During backoff, the original event materialized in the input box as a draft.
	pane.screen = "› [collie] 1 new event\n  " + receiptProbe(tr.ID) + "chat:main\n  ? for shortcuts"
	if look := screenPrompt(pane.screen, receiptProbe(tr.ID), "codex"); !look.probeTyped {
		t.Fatalf("screen parser must detect original draft in input box: %+v", look)
	}

	now = tr.RetryAt
	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	if f.count("agent.prompt") != 1 {
		t.Fatalf("re-pasted over original draft: agent.prompt=%d", f.count("agent.prompt"))
	}
	if f.count("pane.send_keys") != 1 {
		t.Fatalf("expected single protected Enter for original draft, got send_keys=%d", f.count("pane.send_keys"))
	}
}

func TestReviewR1RetryHoldsOnUnreadableOrAnonymousQueue(t *testing.T) {
	f, sp, pane := simAgent(t)
	origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
	promptConfirmWait = 500 * time.Millisecond
	routerSendRetryWaits = []time.Duration{5 * time.Second}
	t.Cleanup(func() {
		promptConfirmWait = origConfirm
		routerSendRetryWaits = origWaits
	})

	now := time.Date(2026, 12, 8, 16, 40, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }
	tr := queueWorkerReceipt(t, sp)
	sp.st.Workers["worker-1"].Kind = "antigravity"
	pane.kind = "antigravity"
	pane.sim = false
	pane.status = "idle"
	pane.screen = "────────\n>\n────────\n? for shortcuts   auto"

	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "antigravity", Status: "idle"}}
	now = tr.Deliveries["worker-1"].ReadBack.Until
	sp.reconcilePendingReceipts(context.Background(), now, live, nil)

	// Unattributed anonymous queue item present when retry is due: must hold instead of duplicating.
	pane.screen = "────────\n>\n────────\n▸ [collie] 1 new event... (alt+m to send immediately)\n  Press up to edit queued messages   auto"
	now = tr.RetryAt
	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	if f.count("agent.prompt") != 1 {
		t.Fatalf("re-pasted while anonymous queue item was present: agent.prompt=%d", f.count("agent.prompt"))
	}
	if tr.Status != "queued" {
		t.Fatalf("expected trigger to stay queued while holding, got %s", tr.Status)
	}
}

// Review r1 P1 #4: completed output lines starting with braille characters
// without active CLI run chrome must not keep status stuck at working.
func TestReviewR1CompletedBrailleOutput(t *testing.T) {
	_, sp, pane := simAgent(t)
	sp.st.Settings.Paused = true
	sp.st.Settings.TopicsGoals = true
	pane.kind = "antigravity"
	pane.status = "done"
	pane.detection = strings.Join([]string{
		"⠿ Completed test A",
		"──────────────────────────",
		">",
		"──────────────────────────",
		"? for shortcuts   auto · model",
	}, "\n")
	pane.screen = pane.detection

	if screenWorking("antigravity", pane.detection) {
		t.Fatal("completed braille output without active run hint was misclassified as working")
	}

	w := &Worker{Name: "worker-1", Kind: "antigravity", Thread: mainThread, Topic: "完成校验", Status: "working", PaneID: "wA:p1", CreatedAt: time.Now()}
	sp.st.Workers[w.Name] = w
	sp.tick(context.Background())

	if w.Status != "done" {
		t.Fatalf("completed worker stuck at %q, want done", w.Status)
	}
}

// Review r1 P1 #5: stopping a worker cancels queued/retrying sends without a
// summary, and historical failed sends have no summary link; both must remain visible.
func TestReviewR1StoppedSendRemainsVisible(t *testing.T) {
	_, sp, _ := simAgent(t)
	now := time.Date(2026, 12, 8, 16, 40, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }
	w := &Worker{Name: "worker-1", Kind: "claude", Thread: mainThread, PaneID: "wA:p1", CreatedAt: now, Status: "working"}
	sp.st.Workers[w.Name] = w

	rec := httptest.NewRecorder()
	sp.s.superSend(rec, httptest.NewRequest("POST", "/api/super/send", strings.NewReader(`{"to":"worker-1","text":"未发出的指令"}`)))
	if rec.Code != 202 {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	tr := sp.st.trigger(sp.st.Entries[0].TriggerID)

	// Simulate stopping the worker while send is queued/retrying.
	sp.mu.Lock()
	tr.cancelWorkerDelivery("worker-1")
	entries := sp.receiptEntriesLocked(sp.st.Entries, nil, nil)
	sp.mu.Unlock()

	if tr.Receipt == nil || tr.Receipt.State != "failed" || !strings.Contains(tr.Receipt.Reason, "原会话已停止") {
		t.Fatalf("expected stopped cancellation receipt, got %+v", tr.Receipt)
	}
	var found *Entry
	for _, e := range entries {
		if e.Tone == "send" && e.TriggerID == tr.ID {
			found = e
			break
		}
	}
	if found == nil {
		t.Fatalf("stopped worker send receipt was silently hidden: entries=%+v", entries)
	}
	if found.Receipt == nil || found.Receipt.State != "failed" {
		t.Fatalf("visible cancelled send missing receipt: %+v", found)
	}
}

// Review r1 P1 #6: once a previous failure summary scrolls out of the 200-entry
// live snapshot window, a new failure within 30 minutes must create a new
// visible summary inside superState rather than mutating an out-of-window row.
func TestReviewR1NewFailureNeedsVisibleSummary(t *testing.T) {
	_, sp, pane := simAgent(t)
	origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
	promptConfirmWait = 400 * time.Millisecond
	routerSendRetryWaits = nil // fail immediately on first grace expiry to focus on summary windowing
	t.Cleanup(func() {
		promptConfirmWait = origConfirm
		routerSendRetryWaits = origWaits
	})

	now := time.Now().Add(-time.Hour)
	sp.nowFn = func() time.Time { return now }
	sp.st.Workers["worker-1"] = &Worker{Name: "worker-1", Kind: "agy", Thread: mainThread, PaneID: "wA:p1", CreatedAt: now}
	live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "agy", Status: "idle"}}

	failSend := func(text string) *Trigger {
		rec := httptest.NewRecorder()
		sp.s.superSend(rec, httptest.NewRequest("POST", "/api/super/send", strings.NewReader(`{"to":"worker-1","text":"`+text+`"}`)))
		if rec.Code != 202 {
			t.Fatalf("send %s: %d %s", text, rec.Code, rec.Body)
		}
		tr := sp.st.Triggers[len(sp.st.Triggers)-1]
		pane.dropPrompts = 1
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		now = tr.Deliveries["worker-1"].ReadBack.Until
		sp.reconcilePendingReceipts(context.Background(), now, live, nil)
		return tr
	}

	first := failSend("旧失败消息")
	if first.Status != "failed" {
		t.Fatalf("first status=%s, want failed", first.Status)
	}
	firstSummaryID := first.Receipt.SummaryEntryID
	if firstSummaryID == "" {
		t.Fatal("first failure did not link a summary entry")
	}

	// Push the first summary strictly outside the 200-entry live snapshot window.
	sp.mu.Lock()
	for i := 0; i < superSnapshotEntries+5; i++ {
		now = now.Add(time.Second)
		sp.addEntryLocked("collie", mainThread, fmt.Sprintf("spacer %d", i), "", "")
	}
	sp.mu.Unlock()

	second := failSend("新失败消息")
	if second.Status != "failed" {
		t.Fatalf("second status=%s, want failed", second.Status)
	}
	if second.Receipt.SummaryEntryID == "" || second.Receipt.SummaryEntryID == firstSummaryID {
		t.Fatalf("new failure merged into out-of-window summary %s instead of creating a new one: %+v", firstSummaryID, second.Receipt)
	}

	view := sp.s.superState(context.Background())
	var visibleSummary *Entry
	for _, e := range view.Entries {
		if e.ID == second.Receipt.SummaryEntryID {
			visibleSummary = e
			break
		}
	}
	if visibleSummary == nil {
		t.Fatalf("new failure summary %s missing from live superState window", second.Receipt.SummaryEntryID)
	}
	if !strings.Contains(visibleSummary.Text, "#"+second.ID) || visibleSummary.Receipt == nil || !visibleSummary.Receipt.Retry {
		t.Fatalf("visible summary missing event ID or manual recovery receipt: text=%q receipt=%+v", visibleSummary.Text, visibleSummary.Receipt)
	}
}

func TestWorkerActiveStatusNotMisjudgedDoneAllKinds(t *testing.T) {
	cases := []struct {
		name string
		kind string
		busy string
		idle string
	}{
		{
			name: "antigravity-queued-and-plan-steps",
			kind: "antigravity",
			busy: strings.Join([]string{
				"⠋ Running verification (step 2/6)... (12s · esc to cancel)",
				"┌──────────────────────────┐",
				"│ 1. Done                  │",
				"│ 2. Running tests         │",
				"└──────────────────────────┘",
				"──────────────────────────",
				">",
				"──────────────────────────",
				"▸ [collie] 1 new event... (alt+m to send immediately)",
				"  Press up to edit queued messages   auto",
			}, "\n"),
			idle: "● All 6 steps complete.\n──────────────────────────\n>\n──────────────────────────\n? for shortcuts   auto",
		},
		{
			name: "claude-working-spinner-and-interrupt-hint",
			kind: "claude",
			busy: strings.Join([]string{
				"✶ Pondering… (18s · ↓ 1.4k tokens · esc to interrupt)",
				"",
				"──────────────────────────",
				"❯ ",
				"──────────────────────────",
				"  ⏵⏵ bypass permissions on · esc to interrupt",
			}, "\n"),
			idle: "● Done.\n──────────────────────────\n❯ \n──────────────────────────\n  ? for shortcuts",
		},
		{
			name: "codex-working-and-queued",
			kind: "codex",
			busy: strings.Join([]string{
				"• Working (14s • esc to interrupt)",
				"↳ [collie] 1 new event...",
				"  alt + ↑ edit",
				"› Ask Codex to do anything",
			}, "\n"),
			idle: "• Finished checks.\n› Ask Codex to do anything",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sp, pane := simAgent(t)
			sp.st.Settings.Paused = true
			sp.st.Settings.TopicsGoals = true
			pane.kind = tc.kind
			pane.status = "done" // herdr misreports active turn as done
			pane.detection = tc.busy
			pane.screen = tc.busy
			w := &Worker{Name: "worker-1", Kind: tc.kind, Thread: mainThread, Topic: "修复状态", Status: "working", PaneID: "wA:p1", CreatedAt: time.Now()}
			sp.st.Workers[w.Name] = w

			sp.tick(context.Background())

			if w.Status != "working" {
				t.Fatalf("worker status = %q, want working", w.Status)
			}
			topics := sp.topicViewsLocked(nil)
			if len(topics) != 1 || topics[0].State != topicDoing {
				t.Fatalf("topic state = %+v, want doing", topics)
			}
			if list := sp.List(); !strings.Contains(list, "working") {
				t.Fatalf("collie list did not show working:\n%s", list)
			}
			if show, ok := sp.Show(context.Background(), w.Name, 0); !ok || !strings.Contains(show, "status: working") {
				t.Fatalf("collie show did not show working:\n%s", show)
			}

			// Once the screen actually settles, status must immediately reflect done (no stale 3s cache).
			pane.detection = tc.idle
			pane.screen = tc.idle
			sp.tick(context.Background())
			if w.Status != "done" {
				t.Fatalf("settled worker stuck at %q, want done", w.Status)
			}
		})
	}
}

func TestWorkerBackgroundWaitKeepsTopicDoingAndShowsWaiting(t *testing.T) {
	_, sp, pane := simAgent(t)
	sp.st.Settings.Paused = true
	sp.st.Settings.TopicsGoals = true
	w := &Worker{Name: "worker-1", Kind: "claude", Thread: mainThread, Topic: "后台任务", Status: "working", PaneID: "wA:p1", CreatedAt: time.Now()}
	sp.st.Workers[w.Name] = w

	pane.status = "done"
	pane.detection = "● Shell started\n❯\n  ⏵⏵ bypass permissions on · 1 shell"
	sp.tick(context.Background()) // enters Background grace
	sp.tick(context.Background()) // observes live background footer -> clearAt becomes zero

	if w.Background == nil || !w.Background.clearAt.IsZero() {
		t.Fatalf("expected active background wait, got %+v", w.Background)
	}
	if !workerRunning(w) {
		t.Fatal("worker with active background wait must still count as running")
	}
	topics := sp.topicViewsLocked(nil)
	if len(topics) != 1 || topics[0].State != topicDoing {
		t.Fatalf("topic flipped to done while background work active: %+v", topics)
	}
	if list := sp.List(); !strings.Contains(list, "waiting") {
		t.Fatalf("collie list should report waiting:\n%s", list)
	}
	if show, ok := sp.Show(context.Background(), w.Name, 0); !ok || !strings.Contains(show, "status: waiting") {
		t.Fatalf("collie show should report waiting:\n%s", show)
	}
	summary := summarizeWorkers([]*Worker{w})
	if len(summary) != 1 || summary[0].Status != "waiting" {
		t.Fatalf("workerSummary status = %+v, want waiting", summary)
	}
}

func TestRouterWorkerAutoRetryBackoffAndCoalescedSummary(t *testing.T) {
	t.Run("retries with backoff and succeeds silently without chat error", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
		promptConfirmWait = 600 * time.Millisecond
		routerSendRetryWaits = []time.Duration{5 * time.Second, 15 * time.Second}
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			routerSendRetryWaits = origWaits
		})

		now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.st.Workers["worker-1"] = &Worker{Name: "worker-1", Kind: "claude", Thread: mainThread, PaneID: "wA:p1", CreatedAt: now}

		rec := httptest.NewRecorder()
		sp.s.superSend(rec, httptest.NewRequest("POST", "/api/super/send", strings.NewReader(`{"to":"worker-1","text":"补回归测试"}`)))
		if rec.Code != 202 {
			t.Fatalf("send: %d %s", rec.Code, rec.Body)
		}
		tr := sp.st.trigger(sp.st.Entries[0].TriggerID)

		pane.dropPrompts = 1
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "claude", Status: "idle"}}
		now = tr.Deliveries["worker-1"].ReadBack.Until
		sp.reconcilePendingReceipts(context.Background(), now, live, nil)
		if tr.Status != "queued" || tr.RetryCount != 1 || !tr.RetryAt.Equal(now.Add(5*time.Second)) {
			t.Fatalf("expected scheduled retry 1, got status=%s retry=%d at=%v", tr.Status, tr.RetryCount, tr.RetryAt)
		}
		if errEvents := countErrorEntries(sp); errEvents != 0 {
			t.Fatalf("must not emit chat error while retrying, got %d", errEvents)
		}

		// Before backoff elapses, deliver holds back.
		now = now.Add(2 * time.Second)
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		if f.count("agent.prompt") != 1 {
			t.Fatalf("retried before backoff elapsed: prompts=%d", f.count("agent.prompt"))
		}

		// Past backoff -> retry succeeds cleanly.
		now = tr.RetryAt
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		if tr.Status != "delivered" || tr.Receipt == nil || tr.Receipt.State != "in_session" {
			t.Fatalf("retry did not confirm: status=%s receipt=%+v", tr.Status, tr.Receipt)
		}
		if errEvents := countErrorEntries(sp); errEvents != 0 {
			t.Fatalf("unexpected error entries after successful retry: %d", errEvents)
		}
	})

	t.Run("pre-retry check confirms late-landed delivery without resending", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
		promptConfirmWait = 120 * time.Millisecond
		routerSendRetryWaits = []time.Duration{5 * time.Second}
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			routerSendRetryWaits = origWaits
		})

		now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		tr := queueWorkerReceipt(t, sp)
		pane.dropPrompts = 1
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "claude", Status: "idle"}}
		now = tr.Deliveries["worker-1"].ReadBack.Until
		sp.reconcilePendingReceipts(context.Background(), now, live, nil)
		if tr.RetryCount != 1 {
			t.Fatalf("expected retry 1 scheduled, got %+v", tr)
		}

		// Message appeared on screen during backoff.
		pane.said = append(pane.said, "[collie] 1 new event\n\n"+receiptProbe(tr.ID)+"chat:main · router")
		now = tr.RetryAt
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		if tr.Status != "delivered" || tr.Receipt.State != "in_session" {
			t.Fatalf("late arrival not confirmed before retry: status=%s receipt=%+v", tr.Status, tr.Receipt)
		}
		if f.count("agent.prompt") != 1 {
			t.Fatalf("resent already-landed prompt: prompts=%d", f.count("agent.prompt"))
		}
	})

	t.Run("exhausted retries coalesce into one summary with details and manual recovery", func(t *testing.T) {
		_, sp, pane := simAgent(t)
		origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
		promptConfirmWait = 120 * time.Millisecond
		routerSendRetryWaits = []time.Duration{5 * time.Second}
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			routerSendRetryWaits = origWaits
		})

		now := time.Now().Add(-time.Hour)
		sp.nowFn = func() time.Time { return now }
		sp.st.Workers["worker-1"] = &Worker{Name: "worker-1", Kind: "agy", Thread: mainThread, PaneID: "wA:p1", CreatedAt: now}
		live := map[string]liveAgent{"worker-1": {Pane: "wA:p1", Kind: "agy", Status: "idle"}}

		var triggers []*Trigger
		for _, text := range []string{"第一条", "第二条", "第三条"} {
			rec := httptest.NewRecorder()
			sp.s.superSend(rec, httptest.NewRequest("POST", "/api/super/send", strings.NewReader(`{"to":"worker-1","text":"`+text+`"}`)))
			if rec.Code != 202 {
				t.Fatalf("send %s: %d %s", text, rec.Code, rec.Body)
			}
			tr := sp.st.Triggers[len(sp.st.Triggers)-1]
			triggers = append(triggers, tr)

			pane.dropPrompts = 2
			sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
			now = tr.Deliveries["worker-1"].ReadBack.Until
			sp.reconcilePendingReceipts(context.Background(), now, live, nil)
			if tr.Status != "queued" || tr.RetryCount != 1 {
				t.Fatalf("%s attempt 1: status=%s retry=%d", text, tr.Status, tr.RetryCount)
			}
			now = tr.RetryAt
			sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
			now = tr.Deliveries["worker-1"].ReadBack.Until
			sp.reconcilePendingReceipts(context.Background(), now, live, nil)
			if tr.Status != "failed" {
				t.Fatalf("%s exhausted retries: status=%s", text, tr.Status)
			}
			now = now.Add(time.Second)
		}

		sp.mu.Lock()
		visible := sp.receiptEntriesLocked(sp.st.Entries, nil, nil)
		late := sp.lateReceiptViewsLocked(now, nil)
		sp.mu.Unlock()

		var sendRows, errorRows []*Entry
		for _, e := range visible {
			switch e.Tone {
			case "send":
				sendRows = append(sendRows, e)
			case "error":
				errorRows = append(errorRows, e)
			}
		}
		if len(sendRows) != 0 {
			t.Fatalf("failed router→worker send rows leaked into chat:main: %+v", sendRows)
		}
		if len(errorRows) != 1 {
			t.Fatalf("want exactly 1 coalesced error summary in chat:main, got %d: %+v", len(errorRows), errorRows)
		}
		sum := errorRows[0]
		for _, tr := range triggers {
			if !strings.Contains(sum.Text, "#"+tr.ID) {
				t.Fatalf("summary text missing covered event #%s: %q", tr.ID, sum.Text)
			}
		}
		if !strings.Contains(sum.Text, "共 3 条") || !strings.Contains(sum.Text, "第一条") || !strings.Contains(sum.Text, "第三条") {
			t.Fatalf("summary text missing coalesced count or per-message details: %q", sum.Text)
		}
		if sum.Receipt == nil || !sum.Receipt.Retry {
			t.Fatalf("summary missing manual recovery receipt: %+v", sum.Receipt)
		}
		for id, r := range late {
			if r.State != "removed" {
				t.Fatalf("failed router→worker send %s leaked non-removed state into late_receipts: %+v", id, r)
			}
		}

		// Manual resend via the summary entry itself works.
		rec := httptest.NewRecorder()
		sp.s.superReceiptAction(rec, httptest.NewRequest("POST", "/api/super/receipts",
			strings.NewReader(`{"action":"resend","ids":["`+sum.ID+`"]}`)))
		if rec.Code != 200 {
			t.Fatalf("manual resend from summary failed: %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("permanent prompt_rejected skips retries and surfaces immediately", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
		promptConfirmWait = 600 * time.Millisecond
		routerSendRetryWaits = []time.Duration{5 * time.Second, 15 * time.Second}
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			routerSendRetryWaits = origWaits
		})

		pane.kind = "agy"
		pane.sim = false
		pane.status = "idle"
		pane.screen = "────\n>\n────\n? for shortcuts"
		pane.onPrompt = func(string) {
			pane.screen = "⚠ Send Message Error\n⎿ Failed to start a conversation: HTTP 413 Payload Too Large\n────\n>\n────\n? for shortcuts"
		}
		tr := queueWorkerReceipt(t, sp)
		sp.st.Workers["worker-1"].Kind = "agy"
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		if tr.Status != "failed" || tr.RetryCount != 0 || f.count("agent.prompt") != 1 {
			t.Fatalf("permanent rejection should not retry: status=%s retry=%d prompts=%d", tr.Status, tr.RetryCount, f.count("agent.prompt"))
		}
		if errEvents := countErrorEntries(sp); errEvents != 1 {
			t.Fatalf("want 1 immediate error summary, got %d", errEvents)
		}
	})
}

func countErrorEntries(sp *Super) int {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	n := 0
	for _, e := range sp.st.Entries {
		if e.Tone == "error" && !e.Removed {
			n++
		}
	}
	return n
}

func appendClaudeQueueLog(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewEncoder(f).Encode(map[string]any{
		"type": "queue-operation", "operation": "enqueue", "content": content,
	})
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}
