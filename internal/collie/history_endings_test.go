package collie

import (
	"testing"
	"time"
)

// resetGlobalHistory isolates tests that call remember, which writes the
// package-global ended-session list.
func resetGlobalHistory(t *testing.T) {
	t.Helper()
	history.Lock()
	oldList, oldLoaded := history.list, history.loaded
	history.list, history.loaded = nil, true
	history.Unlock()
	t.Cleanup(func() {
		history.Lock()
		history.list, history.loaded = oldList, oldLoaded
		history.Unlock()
	})
}

func lifecycleRow(t *testing.T, s *Server, machine, kind, session string) (stopped int64, reason string) {
	t.Helper()
	err := s.sup.db.QueryRow(
		`SELECT stopped, stop_reason FROM session_lifecycle WHERE key=?`,
		sessionKey(machine, kind, session),
	).Scan(&stopped, &reason)
	if err != nil {
		t.Fatalf("load lifecycle row: %v", err)
	}
	return stopped, reason
}

func TestWriteStoppedProtectsAuthoritativeReasonAndClosureTime(t *testing.T) {
	s := lifecycleFixture(t)
	const machine, kind, session = "node-a", "codex", "sess-1"

	first := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	s.recordStopped(&Ended{Kind: kind, Machine: machine, Session: session, Ended: first, StopReason: "hibernated"})

	// A stale watchEndings detection arrives later with an empty reason. On the
	// old UPSERT it wiped the hibernation reason and moved stopped to the later
	// sampling timestamp.
	later := first.Add(10 * time.Second)
	s.recordStopped(&Ended{Kind: kind, Machine: machine, Session: session, Ended: later})
	stopped, reason := lifecycleRow(t, s, machine, kind, session)
	if reason != "hibernated" {
		t.Fatalf("authoritative stop reason overwritten: %q", reason)
	}
	if stopped != first.UnixMilli() {
		t.Fatalf("real close time lost: got %d want %d", stopped, first.UnixMilli())
	}

	// A fresh non-empty reason still wins for the same closed generation.
	s.recordStopped(&Ended{Kind: kind, Machine: machine, Session: session, Ended: later.Add(time.Second), StopReason: "runtime_error"})
	if _, reason = lifecycleRow(t, s, machine, kind, session); reason != "runtime_error" {
		t.Fatalf("newer explicit reason must replace the old one: %q", reason)
	}

	// After the session runs again its stopped marker clears, so its next real
	// closure records the new timestamp instead of keeping the old one.
	s.recordSessionRunning(kind, machine, session)
	reclosed := time.Now().Truncate(time.Millisecond)
	s.recordStopped(&Ended{Kind: kind, Machine: machine, Session: session, Ended: reclosed, StopReason: ""})
	stopped, reason = lifecycleRow(t, s, machine, kind, session)
	if stopped != reclosed.UnixMilli() || reason != "" {
		t.Fatalf("re-closed session should take the fresh stop, got (%d,%q)", stopped, reason)
	}
}

func TestRememberPreservesAuthoritativeClosure(t *testing.T) {
	s := lifecycleFixture(t)
	s.sup.st = &State{Workers: map[string]*Worker{}}
	resetGlobalHistory(t)
	const machine, kind, session = "node-a", "codex", "sess-2"

	closedAt := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	s.remember(&Ended{Kind: kind, Machine: machine, Session: session, Ended: closedAt, StopReason: "hibernated"})
	s.remember(&Ended{Kind: kind, Machine: machine, Session: session, Ended: closedAt.Add(6 * time.Second)})

	history.Lock()
	var got *Ended
	for _, e := range history.list {
		if e.Kind == kind && e.Session == session && e.Machine == machine {
			got = e
		}
	}
	history.Unlock()
	if got == nil {
		t.Fatal("history entry missing")
	}
	if got.StopReason != "hibernated" {
		t.Fatalf("hibernation reason lost in history: %q", got.StopReason)
	}
	if !got.Ended.Equal(closedAt) {
		t.Fatalf("real close time lost in history: got %v want %v", got.Ended, closedAt)
	}
}

func endingPaneState(machine string, agents ...AgentView) PaneState {
	return PaneState{
		OK:       true,
		Machines: []Machine{{ID: machine, Online: true}},
		Agents:   agents,
	}
}

func endingAgentView(pane, machine, session string) AgentView {
	return AgentView{
		PaneID: pane, Machine: machine, Kind: "codex", Session: session,
		Name: "wk-1", WorkspaceLabel: "work", Cwd: "/work",
	}
}

func TestProcessEndingsTickSecondMissRecordsClosure(t *testing.T) {
	s := lifecycleFixture(t)
	s.sup.st = &State{Workers: map[string]*Worker{}}
	resetGlobalHistory(t)
	const machine, session = "node-a", "sess-3"
	watch := newEndingsWatch()
	closedAt := time.Now().Truncate(time.Millisecond)

	s.processEndingsTick(watch, endingPaneState(machine, endingAgentView("p1", machine, session)), closedAt)
	s.processEndingsTick(watch, endingPaneState(machine), closedAt.Add(3*time.Second))
	s.processEndingsTick(watch, endingPaneState(machine), closedAt.Add(6*time.Second))

	stopped, _ := lifecycleRow(t, s, machine, "codex", session)
	if stopped != closedAt.Add(6*time.Second).UnixMilli() {
		t.Fatalf("two consecutive misses must record the closure, got stopped=%d", stopped)
	}
}

func TestProcessEndingsTickStalePaneCannotRecloseResumedSession(t *testing.T) {
	s := lifecycleFixture(t)
	s.sup.st = &State{Workers: map[string]*Worker{}}
	resetGlobalHistory(t)
	const machine, session = "node-a", "sess-4"
	watch := newEndingsWatch()
	base := time.Now().Truncate(time.Millisecond)

	// Old pane is seen, then misses once.
	s.processEndingsTick(watch, endingPaneState(machine, endingAgentView("p1", machine, session)), base)
	s.processEndingsTick(watch, endingPaneState(machine), base.Add(3*time.Second))

	// Before the second miss the same session resumes in a new pane: its
	// generation advances and the old pane's pending miss must be dropped.
	s.processEndingsTick(watch, endingPaneState(machine, endingAgentView("p2", machine, session)), base.Add(6*time.Second))

	var stopped int64
	err := s.sup.db.QueryRow(
		`SELECT stopped FROM session_lifecycle WHERE key=?`,
		sessionKey(machine, "codex", session),
	).Scan(&stopped)
	if err == nil {
		t.Fatalf("resumed session was re-stopped by a stale pane, stopped=%d", stopped)
	}
	history.Lock()
	for _, e := range history.list {
		if e.Session == session && e.Machine == machine {
			t.Fatalf("resumed session got a history entry: %+v", e)
		}
	}
	history.Unlock()

	// A genuine later closure of the new generation still records normally.
	later := base.Add(12 * time.Second)
	s.processEndingsTick(watch, endingPaneState(machine), later.Add(3*time.Second))
	s.processEndingsTick(watch, endingPaneState(machine), later.Add(6*time.Second))
	stopped, _ = lifecycleRow(t, s, machine, "codex", session)
	if stopped != later.Add(6*time.Second).UnixMilli() {
		t.Fatalf("real closure of the resumed generation not recorded, got %d", stopped)
	}
}

func TestProcessEndingsTickKeepsHibernatedClosure(t *testing.T) {
	s := lifecycleFixture(t)
	s.sup.st = &State{Workers: map[string]*Worker{}}
	resetGlobalHistory(t)
	const machine, session = "node-a", "sess-5"
	watch := newEndingsWatch()
	hibernatedAt := time.Now().Add(-time.Minute).Truncate(time.Millisecond)

	s.processEndingsTick(watch, endingPaneState(machine, endingAgentView("p1", machine, session)), hibernatedAt.Add(-time.Minute))
	// The worker GC hibernates the pane and authoritatively records why.
	s.remember(&Ended{
		Kind: "codex", Machine: machine, Session: session,
		Ended: hibernatedAt, StopReason: "hibernated", WorkerOwned: true,
	})
	// Fleet only notices the missing pane on the following two samples, with a
	// later detection timestamp and no reason of its own.
	s.processEndingsTick(watch, endingPaneState(machine), hibernatedAt.Add(3*time.Second))
	s.processEndingsTick(watch, endingPaneState(machine), hibernatedAt.Add(6*time.Second))

	stopped, reason := lifecycleRow(t, s, machine, "codex", session)
	if reason != "hibernated" || stopped != hibernatedAt.UnixMilli() {
		t.Fatalf("hibernation closure overwritten by stale detection: reason=%q stopped=%d", reason, stopped)
	}
	history.Lock()
	var got *Ended
	for _, e := range history.list {
		if e.Session == session && e.Machine == machine {
			got = e
		}
	}
	history.Unlock()
	if got == nil || got.StopReason != "hibernated" || !got.Ended.Equal(hibernatedAt) {
		t.Fatalf("history lost the hibernation closure: %+v", got)
	}
}
