package collie

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueuedPromptRecognitionAndImmediateSendAllKinds(t *testing.T) {
	t.Run("antigravity queued below composer triggers alt+m and confirms", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
		promptConfirmWait = 1200 * time.Millisecond
		promptQueueFlushWait = 1200 * time.Millisecond
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			promptQueueFlushWait = origFlush
		})

		pane.kind = "antigravity"
		pane.sim = false
		pane.status = "done" // stale herdr status while busy
		pane.screen = strings.Join([]string{
			"● Step 2/6 running...",
			"────────────────────────────────────────",
			">",
			"────────────────────────────────────────",
			"▸ [collie] 1 new event... (alt+m to send immediately)",
			"  Press up to edit queued messages   auto · model",
		}, "\n")
		pane.onPrompt = func(string) {
			pane.screen = strings.Join([]string{
				"● Step 2/6 running...",
				"────────────────────────────────────────",
				">",
				"────────────────────────────────────────",
				"▸ [collie] 1 new event... (alt+m to send immediately)",
				"▸ [collie] 1 new event... (alt+m to send immediately)",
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
					"▸ [collie] 1 new event... (alt+m to send immediately)",
					"  Press up to edit queued messages   auto · model",
				}, "\n")
			}
		}

		tr := queueWorkerReceipt(t, sp)
		sp.st.Workers["worker-1"].Kind = "antigravity"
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

	t.Run("antigravity queued above composer stays delivered even when mid-tool keeps queue", func(t *testing.T) {
		_, sp, pane := simAgent(t)
		origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
		promptConfirmWait = 1200 * time.Millisecond
		promptQueueFlushWait = 400 * time.Millisecond
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			promptQueueFlushWait = origFlush
		})

		pane.kind = "agy"
		pane.sim = false
		pane.status = "working"
		pane.screen = "⠋ Running tool...\n────────\n>\n────────\nesc to cancel   auto"
		pane.onPrompt = func(string) {
			pane.screen = strings.Join([]string{
				"⠋ Running tool...",
				"▸ [collie] 1 new event... (alt+m to send immediately)",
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

		tr := queueWorkerReceipt(t, sp)
		sp.st.Workers["worker-1"].Kind = "agy"
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		if tr.Status != "delivered" || tr.Receipt == nil || tr.Receipt.State != "in_session" {
			t.Fatalf("queued prompt failed when tool did not preempt immediately: status=%s receipt=%+v", tr.Status, tr.Receipt)
		}
		if len(sentKeys) != 1 || !slices.Equal(sentKeys[0], []string{"alt+m"}) {
			t.Fatalf("expected one alt+m attempt, got %v", sentKeys)
		}
	})

	t.Run("claude queued prompt triggers ctrl+x ctrl+s on screen and log paths", func(t *testing.T) {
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

				pane.kind = "claude"
				pane.sim = false
				pane.status = "working"
				pane.screen = "✶ Thinking… (4s · esc to interrupt)\n────────\n❯ \n────────\n  esc to interrupt"
				pane.onPrompt = func(text string) {
					pane.screen = strings.Join([]string{
						"✶ Thinking… (5s · esc to interrupt)",
						"▸ [collie] 1 new event...",
						"────────",
						"❯ ",
						"────────",
						"  Press up to edit queued messages · ctrl+x ctrl+s",
					}, "\n")
					if viaLog {
						appendReceiptTestLog(t, pane.log, "queue-operation", text)
					}
				}
				var sentKeys [][]string
				pane.onKeys = func(keys []string) {
					sentKeys = append(sentKeys, slices.Clone(keys))
					if slices.Equal(keys, []string{"ctrl+x", "ctrl+s"}) {
						pane.screen = "✶ Thinking… (6s · esc to interrupt)\n────────\n❯ \n────────\n  esc to interrupt"
					}
				}

				tr := queueWorkerReceipt(t, sp)
				sp.st.Workers["worker-1"].Kind = "claude"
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

	t.Run("codex queued steering confirms without sending interrupt keys", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			screen string
		}{
			{
				name: "arrow-queued-hint",
				screen: strings.Join([]string{
					"• Working (12s • esc to interrupt)",
					"↳ [collie] 1 new event...",
					"  alt + ↑ edit",
					"› Ask Codex to do anything",
				}, "\n"),
			},
			{
				name: "submit-after-tool-call-header",
				screen: strings.Join([]string{
					"• Working (12s • esc to interrupt)",
					"Messages to be submitted after next tool call (press esc to interrupt and send immediately)",
					"  [collie] 1 new event...",
					"› Ask Codex to do anything",
				}, "\n"),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f, sp, pane := simAgent(t)
				origConfirm := promptConfirmWait
				promptConfirmWait = 1200 * time.Millisecond
				t.Cleanup(func() { promptConfirmWait = origConfirm })

				pane.kind = "codex"
				pane.sim = false
				pane.status = "working"
				pane.screen = "• Working (10s • esc to interrupt)\n› Ask Codex to do anything"
				pane.onPrompt = func(string) {
					pane.screen = tc.screen
				}

				tr := queueWorkerReceipt(t, sp)
				sp.st.Workers["worker-1"].Kind = "codex"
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

	t.Run("does not send queue flush key when dialog is visible", func(t *testing.T) {
		f, sp, pane := simAgent(t)
		origConfirm, origFlush := promptConfirmWait, promptQueueFlushWait
		promptConfirmWait = 800 * time.Millisecond
		promptQueueFlushWait = 400 * time.Millisecond
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			promptQueueFlushWait = origFlush
		})

		pane.kind = "agy"
		pane.sim = false
		pane.status = "working"
		before := promptLook{kind: "agy", status: "working", queued: 0}
		now := promptLook{kind: "agy", status: "blocked", queued: 1}
		if err := sp.s.herdr.flushQueuedPrompt(context.Background(), "wA:p1", "#t1 · ", before, now, cursorTrust, true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.count("pane.send_keys") != 0 {
			t.Fatalf("sent keys while pane was blocked: %d", f.count("pane.send_keys"))
		}
	})
}

func TestWorkerActiveStatusNotMisjudgedDoneAllKinds(t *testing.T) {
	cases := []struct {
		name      string
		kind      string
		busy      string
		idle      string
	}{
		{
			name: "antigravity-queued-and-plan-steps",
			kind: "antigravity",
			busy: strings.Join([]string{
				"⠋ Running verification (step 2/6)...",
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
		// Grace expires -> schedules retry 1/2 instead of failing.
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

	t.Run("exhausted retries coalesce into one summary and hide individual failed sends", func(t *testing.T) {
		_, sp, pane := simAgent(t)
		origConfirm, origWaits := promptConfirmWait, routerSendRetryWaits
		promptConfirmWait = 120 * time.Millisecond
		routerSendRetryWaits = []time.Duration{5 * time.Second}
		t.Cleanup(func() {
			promptConfirmWait = origConfirm
			routerSendRetryWaits = origWaits
		})

		now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC)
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

			// Attempt 1 fails -> retry 1 scheduled; Attempt 2 fails -> exhausted.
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
		if !strings.Contains(errorRows[0].Text, "共 3 条") || !strings.Contains(errorRows[0].Text, "#"+triggers[2].ID) {
			t.Fatalf("summary text missing coalesced count/latest ID: %q", errorRows[0].Text)
		}
		for id, r := range late {
			if r.State != "removed" {
				t.Fatalf("failed router→worker send %s leaked non-removed state into late_receipts: %+v", id, r)
			}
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
