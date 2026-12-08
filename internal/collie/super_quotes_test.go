package collie

import "testing"

func TestIngestWorkerEventLinksTriggerEntry(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	sp.mu.Lock()
	tri := sp.ingestWorkerEventLocked(mainThread, "wk-link",
		"worker wk-link exited (its herdr pane is gone).", "wk-link 已退出", "info")
	sp.mu.Unlock()

	if tri == nil || tri.Entry == "" {
		t.Fatalf("worker trigger should link its event entry: %+v", tri)
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var found *Entry
	for _, e := range sp.st.Entries {
		if e != nil && e.ID == tri.Entry {
			found = e
		}
	}
	if found == nil || found.Ref != "wk-link" || found.Tone != "info" {
		t.Fatalf("linked entry missing or wrong: %+v", found)
	}
	if !isHiddenWorkerEventLocked(found) {
		t.Fatal("info-tone worker event with no report prefix must be hidden")
	}
}

func TestHiddenWorkerEventNameLocked(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	sp.mu.Lock()
	hidden := sp.addEntryLocked("event", mainThread, "wk-h 已退出", "wk-h", "info")
	report := sp.addEntryLocked("event", mainThread, "wk-h 回报：任务完成", "wk-h", "done")
	spawn := sp.addEntryLocked("event", mainThread, "派出 wk-h（claude）：做检索", "wk-h", "spawn")
	_ = spawn
	// Trigger linked to the hidden entry.
	linked := sp.ingestLocked("worker", mainThread, "wk-h", "worker wk-h exited (its herdr pane is gone).", "", "", "wk-h")
	linked.Entry = hidden.ID
	// Semantic-only trigger without an entry link.
	semantic := sp.ingestLocked("worker", mainThread, "wk-h", "worker wk-h is back: herdr restored its pane (status idle).", "", "", "wk-h")
	// Visible report trigger.
	visible := sp.ingestLocked("worker", mainThread, "wk-h", "report from wk-h:\nall done", "", "", "wk-h")
	visible.Entry = report.ID
	sp.mu.Unlock()

	if got := sp.hiddenWorkerEventNameLocked(hidden.ID); got != "wk-h" {
		t.Fatalf("hidden entry deref = %q, want wk-h", got)
	}
	if got := sp.hiddenWorkerEventNameLocked(linked.ID); got != "wk-h" {
		t.Fatalf("entry-linked trigger deref = %q, want wk-h", got)
	}
	if got := sp.hiddenWorkerEventNameLocked(semantic.ID); got != "wk-h" {
		t.Fatalf("semantic hidden trigger deref = %q, want wk-h", got)
	}
	if got := sp.hiddenWorkerEventNameLocked(visible.ID); got != "" {
		t.Fatalf("visible report trigger must not deref as hidden, got %q", got)
	}
	if got := sp.hiddenWorkerEventNameLocked(report.ID); got != "" {
		t.Fatalf("report entry must not be hidden, got %q", got)
	}
	if got := sp.hiddenWorkerEventNameLocked("does-not-exist"); got != "" {
		t.Fatalf("unknown id = %q, want empty", got)
	}
}

func TestDerefReplyQuoteWalksToHumanOrigin(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	sp.mu.Lock()
	human := sp.addEntryLocked("user", mainThread, "帮我实现检索功能", "", "")
	sp.addEntryLocked("event", mainThread, "派出 wk-origin（claude）：实现检索", "wk-origin", "spawn")
	sp.st.Workers["wk-origin"] = &Worker{Name: "wk-origin", Kind: "claude", Thread: mainThread, Task: "实现检索功能"}
	tri := sp.ingestWorkerEventLocked(mainThread, "wk-origin",
		"worker wk-origin is back: herdr restored its pane (status idle).", "wk-origin 回来了", "info")
	sp.mu.Unlock()

	// Both the hidden entry ID and its trigger ID resolve to the human message.
	for _, id := range []string{tri.Entry, tri.ID} {
		sp.mu.Lock()
		q, warn := sp.derefReplyQuoteLocked(id)
		sp.mu.Unlock()
		if warn != "" || q == nil || q.Entry != human.ID || q.Who != "你" {
			t.Fatalf("deref %s = %+v warn %q, want human origin %s", id, q, warn, human.ID)
		}
	}
}

func TestDerefReplyQuoteFallsBackToWorkerTaskWithoutHumanOrigin(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	sp.mu.Lock()
	// Timer/webhook worker: no spawn entry, so no human origin to walk to.
	sp.st.Workers["wk-timer"] = &Worker{Name: "wk-timer", Kind: "claude", Thread: mainThread, Task: "定时巡检任务"}
	tri := sp.ingestWorkerEventLocked(mainThread, "wk-timer",
		"worker wk-timer exited (its herdr pane is gone).", "wk-timer 已退出", "info")
	sp.mu.Unlock()

	sp.mu.Lock()
	q, _ := sp.derefReplyQuoteLocked(tri.ID)
	sp.mu.Unlock()
	if q == nil || q.Worker != "wk-timer" || q.Text != "定时巡检任务" {
		t.Fatalf("timer worker fallback = %+v, want worker task quote", q)
	}
}

func TestReplyWithHiddenWorkerEventREUsesHumanOrigin(t *testing.T) {
	t.Parallel()

	sp, _, call := newPendingTestEnv(t)
	sp.mu.Lock()
	human := sp.addEntryLocked("user", mainThread, "把分页也查一下", "", "")
	sp.addEntryLocked("event", mainThread, "派出 wk-re（claude）：查分页", "wk-re", "spawn")
	tri := sp.ingestWorkerEventLocked(mainThread, "wk-re",
		"worker wk-re stopped on an error from its agent, not because it was done:\nboom", "wk-re 遇到错误", "info")
	sp.mu.Unlock()

	rec := call("POST", "/api/super/say", map[string]any{"text": "继续", "re": tri.ID})
	if rec.Code != 200 {
		t.Fatalf("say status = %d body = %s", rec.Code, rec.Body)
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var said *Entry
	for _, e := range sp.st.Entries {
		if e != nil && e.Role == "user" && e.Text == "继续" {
			said = e
		}
	}
	if said == nil || said.Re == nil || said.Re.Entry != human.ID {
		t.Fatalf("say --re hidden worker event should quote the human origin %s, got %+v", human.ID, said)
	}
}
