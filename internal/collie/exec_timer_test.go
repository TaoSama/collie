package collie

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestWorkerBusySinceLifecycle(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	t0 := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	t2 := t0.Add(5 * time.Minute)
	t3 := t0.Add(8 * time.Minute)
	t4 := t0.Add(10 * time.Minute)
	t5 := t0.Add(12 * time.Minute)

	w := &Worker{
		Name:      "timer-w",
		Kind:      "codex",
		Thread:    mainThread,
		PaneID:    "w1:p1",
		CreatedAt: t0,
		Status:    "idle",
		Topic:     "计时验证",
	}
	sp.mu.Lock()
	sp.st.Workers[w.Name] = w
	settled := map[string]*Worker{w.Name: w}
	answered := map[string]bool{"": true}
	unconfirmed := map[string]bool{}
	away := map[string]bool{}

	// 1. idle -> working sets BusySince = t1.
	sp.tickWorkersLocked(t1, false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "working"},
	}, answered, unconfirmed, away)
	if !w.BusySince.Equal(t1) {
		t.Fatalf("after idle->working: BusySince = %v, want %v", w.BusySince, t1)
	}

	// 2. working -> compacting -> working preserves BusySince = t1.
	sp.tickWorkersLocked(t2, false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: compacting},
	}, answered, unconfirmed, away)
	if !w.BusySince.Equal(t1) {
		t.Fatalf("during compacting: BusySince = %v, want %v", w.BusySince, t1)
	}
	sp.tickWorkersLocked(t2.Add(time.Minute), false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "working"},
	}, answered, unconfirmed, away)
	if !w.BusySince.Equal(t1) {
		t.Fatalf("after compacting->working: BusySince = %v, want %v", w.BusySince, t1)
	}

	// 3. working -> blocked (quiet ask) preserves BusySince; surfacing clears it.
	askEntry := &Entry{
		ID:     "e-ask",
		Role:   "event",
		Thread: mainThread,
		At:     t3,
		Ref:    w.Name,
		Ask:    &DialogAsk{Pane: "w1:p1", GraceUntil: t3.Add(30 * time.Second)},
	}
	sp.st.Entries = append(sp.st.Entries, askEntry)
	sp.tickWorkersLocked(t3, false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "blocked"},
	}, answered, unconfirmed, away)
	if !w.BusySince.Equal(t1) {
		t.Fatalf("during quiet_ask blocked: BusySince = %v, want %v", w.BusySince, t1)
	}
	sp.surfaceWorkerAskLocked(w, askEntry, t3.Add(time.Minute))
	if !w.BusySince.IsZero() {
		t.Fatalf("after surfacing ask: BusySince = %v, want zero", w.BusySince)
	}

	// 4. Returning to working starts a fresh round at t4.
	sp.tickWorkersLocked(t4, false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "working"},
	}, answered, unconfirmed, away)
	if !w.BusySince.Equal(t4) {
		t.Fatalf("after blocked->working: BusySince = %v, want %v", w.BusySince, t4)
	}

	// 5. idle clears BusySince; idle -> compacting -> idle clears BusySince too.
	sp.tickWorkersLocked(t5, false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "idle"},
	}, answered, unconfirmed, away)
	if !w.BusySince.IsZero() {
		t.Fatalf("after working->idle: BusySince = %v, want zero", w.BusySince)
	}
	sp.tickWorkersLocked(t5.Add(time.Minute), false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: compacting},
	}, answered, unconfirmed, away)
	if !w.BusySince.Equal(t5.Add(time.Minute)) {
		t.Fatalf("during idle->compacting: BusySince = %v, want %v", w.BusySince, t5.Add(time.Minute))
	}
	sp.tickWorkersLocked(t5.Add(2*time.Minute), false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "idle"},
	}, answered, unconfirmed, away)
	if !w.BusySince.IsZero() {
		t.Fatalf("after compacting->idle: BusySince = %v, want zero", w.BusySince)
	}

	// 6. markEnded clears BusySince; pane restoration into working sets fresh BusySince.
	w.Status = "working"
	w.BusySince = t4
	w.markEnded(t5)
	w.Status = "gone"
	if !w.BusySince.IsZero() {
		t.Fatalf("after markEnded: BusySince = %v, want zero", w.BusySince)
	}
	tRestore := t5.Add(5 * time.Minute)
	sp.tickWorkersLocked(tRestore, false, settled, map[string]liveAgent{
		w.Name: {Pane: "w1:p1", Kind: "codex", Status: "working"},
	}, answered, unconfirmed, away)
	if w.Ended || !w.BusySince.Equal(tRestore) {
		t.Fatalf("after restore->working: ended=%v BusySince=%v, want false %v", w.Ended, w.BusySince, tRestore)
	}
	sp.mu.Unlock()
}

func TestWorkerSummaryAndTopicViewBusySince(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	t0 := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)
	tEarly := t0.Add(20 * time.Minute)
	tLater := t0.Add(35 * time.Minute)
	tLegacy := t0.Add(15 * time.Minute)

	sp.mu.Lock()
	sp.st.Settings.TopicsGoals = true
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "collie", Thread: mainThread, Topic: "多工人话题", Text: "执行中", At: t0},
		{ID: "e2", Role: "collie", Thread: mainThread, Topic: "纯空闲话题", Text: "空闲", At: t0},
		{ID: "e3", Role: "collie", Thread: mainThread, Topic: "旧工人话题", Text: "兼容", At: t0},
		{ID: "e4", Role: "collie", Thread: mainThread, Topic: "已完成话题", Text: "结束", At: t0},
	}
	sp.st.Workers = map[string]*Worker{
		"w-idle-old": {
			Name: "w-idle-old", Kind: "codex", Thread: mainThread, Topic: "多工人话题",
			Status: "idle", CreatedAt: t0, BusySince: t0, // stale BusySince must be ignored for idle
		},
		"w-work-early": {
			Name: "w-work-early", Kind: "codex", Thread: mainThread, Topic: "多工人话题",
			Status: "working", CreatedAt: t0.Add(5 * time.Minute), BusySince: tEarly,
		},
		"w-work-later": {
			Name: "w-work-later", Kind: "claude", Thread: mainThread, Topic: "多工人话题",
			Status: "working", CreatedAt: t0.Add(10 * time.Minute), BusySince: tLater,
		},
		"w-idle-only": {
			Name: "w-idle-only", Kind: "codex", Thread: mainThread, Topic: "纯空闲话题",
			Status: "idle", CreatedAt: t0,
		},
		"w-legacy": {
			Name: "w-legacy", Kind: "codex", Thread: mainThread, Topic: "旧工人话题",
			Status: "working", CreatedAt: tLegacy, // BusySince omitted: falls back to CreatedAt
		},
		"w-done": {
			Name: "w-done", Kind: "codex", Thread: mainThread, Topic: "已完成话题",
			Status: "done", Ended: true, CreatedAt: t0, EndedAt: tLater, BusySince: tEarly,
		},
	}

	// Verify snapshotWorkersLocked & workerSummary JSON.
	snaps := sp.snapshotWorkersLocked(tLater.Add(time.Minute))
	summaries := summarizeWorkers(snaps)
	byWorker := map[string]workerSummary{}
	for _, s := range summaries {
		byWorker[s.Name] = s
	}
	if !byWorker["w-work-early"].BusySince.Equal(tEarly) {
		t.Fatalf("w-work-early summary BusySince = %v, want %v", byWorker["w-work-early"].BusySince, tEarly)
	}
	if !byWorker["w-idle-old"].BusySince.IsZero() {
		t.Fatalf("w-idle-old summary BusySince = %v, want zero", byWorker["w-idle-old"].BusySince)
	}
	rawIdle, err := json.Marshal(byWorker["w-idle-old"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawIdle), "busy_since") {
		t.Fatalf("idle worker summary should omit busy_since: %s", rawIdle)
	}

	// Verify topicViewsLocked aggregation.
	views := sp.topicViewsLocked(nil)
	sp.mu.Unlock()

	byTopic := map[string]topicView{}
	for _, v := range views {
		byTopic[v.Name] = v
	}
	if !byTopic["多工人话题"].BusySince.Equal(tEarly) {
		t.Fatalf("多工人话题 BusySince = %v, want earliest active %v", byTopic["多工人话题"].BusySince, tEarly)
	}
	if !byTopic["纯空闲话题"].BusySince.IsZero() {
		t.Fatalf("纯空闲话题 BusySince = %v, want zero", byTopic["纯空闲话题"].BusySince)
	}
	if !byTopic["旧工人话题"].BusySince.Equal(tLegacy) {
		t.Fatalf("旧工人话题 BusySince = %v, want legacy CreatedAt fallback %v", byTopic["旧工人话题"].BusySince, tLegacy)
	}
	if !byTopic["已完成话题"].BusySince.IsZero() {
		t.Fatalf("已完成话题 BusySince = %v, want zero", byTopic["已完成话题"].BusySince)
	}
	rawIdleTopic, err := json.Marshal(byTopic["纯空闲话题"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawIdleTopic), "busy_since") {
		t.Fatalf("idle-only topic view should omit busy_since: %s", rawIdleTopic)
	}
}
