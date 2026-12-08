package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fastWorkerCompactTimings(t *testing.T) {
	t.Helper()
	origCooldown := workerCompactCooldown
	origTimeout := workerCompactTimeout
	origProbe := workerCompactProbeWait
	origSubmit := workerCompactSubmitWait
	origPoll := workerCompactPoll
	origGrace := workerCompactStartGrace
	workerCompactCooldown = 5 * time.Minute
	workerCompactTimeout = 3 * time.Second
	workerCompactProbeWait = time.Second
	workerCompactSubmitWait = 2 * time.Second
	workerCompactPoll = 15 * time.Millisecond
	workerCompactStartGrace = 80 * time.Millisecond
	t.Cleanup(func() {
		workerCompactCooldown = origCooldown
		workerCompactTimeout = origTimeout
		workerCompactProbeWait = origProbe
		workerCompactSubmitWait = origSubmit
		workerCompactPoll = origPoll
		workerCompactStartGrace = origGrace
	})
}

func setupCompactWorker(t *testing.T, kind string) (*fakeHerdr, *Super, *fakePane, *Worker) {
	t.Helper()
	fastWorkerCompactTimings(t)
	f, sp, p := simAgent(t)
	f.mu.Lock()
	p.kind = kind
	p.status = "idle"
	f.mu.Unlock()
	w := &Worker{
		Name:        "worker-1",
		Kind:        kind,
		Cwd:         "/",
		Thread:      mainThread,
		Status:      "idle",
		PaneID:      "wA:p1",
		WorkspaceID: "wA",
		Session:     "sess-1",
		CreatedAt:   time.Now().Add(-time.Minute),
	}
	sp.mu.Lock()
	sp.st.Workers[w.Name] = w
	sp.mu.Unlock()
	return f, sp, p, w
}

// installCompactHandler attaches an onPrompt handler to fakePane that preserves
// default simAgent prompt delivery for ordinary prompts while invoking
// onCompact when `/compact` is submitted.
func installCompactHandler(f *fakeHerdr, p *fakePane, onCompact func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p.onPrompt = func(text string) {
		p.box += text
		p.enter()
		if text == workerCompactCommand && onCompact != nil {
			onCompact()
		}
	}
}

func compactingScreenFor(kind string) string {
	switch externalKinds[kind] {
	case "claude":
		return "✽ Compacting conversation… (1s)\n────────\n❯\n────────\n⏵⏵ bypass permissions on · esc to interrupt"
	case "codex":
		return "◦ Compacting context (1s • Esc to interrupt)\n› Ask Codex to do anything"
	case "agy":
		return "> /compact\n⣯  Compacting conversation… (1s · esc to cancel)\nesc to cancel   auto"
	default:
		return ""
	}
}

func settledScreenFor(kind string) string {
	switch externalKinds[kind] {
	case "claude":
		return "● Compacted (saved tokens)\n────────\n❯\n────────\n"
	case "codex":
		return "• Context compacted\n› Ask Codex to do anything\n"
	case "agy":
		return "Conversation compacted\n3 steps summarized\n>\n? for shortcuts   auto\n"
	default:
		return ""
	}
}

func queueWorkerSendTrigger(sp *Super, workerName, text string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.ingestLocked("router", mainThread, routerName, text, "", workerName, "")
}

func countSaid(f *fakeHerdr, p *fakePane, want string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, s := range p.said {
		if s == want {
			n++
		}
	}
	return n
}

func snapshotSaid(f *fakeHerdr, p *fakePane) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), p.said...)
}

func TestWorkerAutoCompactBelowThresholdSendsDirectly(t *testing.T) {
	f, sp, p, _ := setupCompactWorker(t, "claude")
	sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
		return ctxUsage{Used: 158_000, Window: 200_000} // 79% < 80%
	}

	tr := queueWorkerSendTrigger(sp, "worker-1", "continue phase 2")
	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

	said := snapshotSaid(f, p)
	if len(said) != 1 || !strings.Contains(said[0], "continue phase 2") {
		t.Fatalf("expected direct delivery without /compact, got said=%q", said)
	}
	if tr.Status != "delivered" {
		t.Fatalf("trigger status = %q, want delivered", tr.Status)
	}
}

func TestWorkerAutoCompactAboveThresholdAcrossEngines(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "antigravity"} {
		t.Run(kind, func(t *testing.T) {
			f, sp, p, w := setupCompactWorker(t, kind)
			var usagePct atomic.Int32
			usagePct.Store(85)
			sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
				return ctxUsage{Used: int(usagePct.Load()) * 1000, Window: 100_000}
			}

			installCompactHandler(f, p, func() {
				p.status = "working"
				p.screen = compactingScreenFor(kind)
				p.sim = false
				go func() {
					time.Sleep(40 * time.Millisecond)
					usagePct.Store(22)
					f.mu.Lock()
					p.status = "done"
					p.completionSeq++
					p.screen = settledScreenFor(kind)
					p.sim = true
					f.mu.Unlock()
				}()
			})

			tr := queueWorkerSendTrigger(sp, "worker-1", "apply follow-up fix")
			sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

			said := snapshotSaid(f, p)
			if len(said) != 2 {
				t.Fatalf("expected [/compact, original], got %d prompts: %q", len(said), said)
			}
			if said[0] != workerCompactCommand {
				t.Fatalf("first prompt = %q, want %q", said[0], workerCompactCommand)
			}
			if !strings.Contains(said[1], "apply follow-up fix") || !strings.Contains(said[1], "#"+tr.ID) {
				t.Fatalf("second prompt missing original message: %q", said[1])
			}
			if tr.Status != "delivered" {
				t.Fatalf("trigger status = %q, want delivered", tr.Status)
			}

			// Verify CompletionSeq was synced so tickWorkersLocked does not emit a
			// spurious completion trigger for the /compact turn.
			sp.mu.Lock()
			gotCompSeq := w.CompletionSeq
			var compactEvents int
			for _, e := range sp.st.Entries {
				if e.Role == "event" && e.Ref == "worker-1" && strings.Contains(e.Text, "/compact") {
					compactEvents++
				}
			}
			sp.mu.Unlock()
			if gotCompSeq != 1 {
				t.Fatalf("worker CompletionSeq = %d, want 1 after compact", gotCompSeq)
			}
			if compactEvents != 1 {
				t.Fatalf("expected 1 compact info event, got %d", compactEvents)
			}
		})
	}
}

func TestWorkerAutoCompactSpawnResume(t *testing.T) {
	f, sp, p, w := setupCompactWorker(t, "claude")
	w.FirstSession = "" // explicit --resume leaves FirstSession empty
	w.Session = "resumed-conv-123"
	sp.workerUsageFn = func(_ context.Context, kind, _, session, _ string) ctxUsage {
		if kind == "claude" && session == "resumed-conv-123" {
			return ctxUsage{Used: 172_000, Window: 200_000} // 86%
		}
		return ctxUsage{}
	}
	installCompactHandler(f, p, func() {
		go func() {
			time.Sleep(25 * time.Millisecond)
			f.mu.Lock()
			p.status = "idle"
			p.completionSeq++
			f.mu.Unlock()
		}()
	})

	briefText := workerBrief("collie", &Worker{Name: "worker-1", Thread: mainThread, Task: "resume task work"})
	brief := sp.Ingest("system", mainThread, routerName, briefText, "", "worker-1", "worker-1")
	sp.deliver(context.Background(), "worker-1", []*Trigger{brief})

	said := snapshotSaid(f, p)
	if len(said) != 2 || said[0] != workerCompactCommand || !strings.Contains(said[1], "resume task work") {
		t.Fatalf("expected compact before resumed brief, got %q", said)
	}
	if brief.Status != "delivered" {
		t.Fatalf("brief status = %q, want delivered", brief.Status)
	}
}

func TestWorkerAutoCompactCooldownAndSettings(t *testing.T) {
	f, sp, p, _ := setupCompactWorker(t, "claude")
	now := time.Now()
	sp.nowFn = func() time.Time { return now }
	sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
		return ctxUsage{Used: 170_000, Window: 200_000} // 85%
	}
	installCompactHandler(f, p, func() {
		go func() {
			time.Sleep(20 * time.Millisecond)
			f.mu.Lock()
			p.status = "idle"
			p.completionSeq++
			f.mu.Unlock()
		}()
	})

	t1 := queueWorkerSendTrigger(sp, "worker-1", "first follow-up")
	sp.deliver(context.Background(), "worker-1", []*Trigger{t1})
	if countSaid(f, p, workerCompactCommand) != 1 {
		t.Fatalf("expected 1 compact after first send, got %d", countSaid(f, p, workerCompactCommand))
	}

	// Second send within cooldown: even if usage stays 85%, do NOT re-compact.
	f.mu.Lock()
	p.status = "idle"
	f.mu.Unlock()
	now = now.Add(2 * time.Minute)
	t2 := queueWorkerSendTrigger(sp, "worker-1", "second follow-up")
	sp.deliver(context.Background(), "worker-1", []*Trigger{t2})
	if countSaid(f, p, workerCompactCommand) != 1 {
		t.Fatalf("cooldown failed to suppress repeat compact, count=%d", countSaid(f, p, workerCompactCommand))
	}
	if t2.Status != "delivered" {
		t.Fatalf("second trigger status = %q, want delivered", t2.Status)
	}

	// Once cooldown elapses, auto-compact can trigger again.
	f.mu.Lock()
	p.status = "idle"
	f.mu.Unlock()
	now = now.Add(workerCompactCooldown + time.Second)
	t3 := queueWorkerSendTrigger(sp, "worker-1", "third follow-up")
	sp.deliver(context.Background(), "worker-1", []*Trigger{t3})
	if countSaid(f, p, workerCompactCommand) != 2 {
		t.Fatalf("expected compact after cooldown expired, count=%d", countSaid(f, p, workerCompactCommand))
	}

	// Disabled via WorkerCompactPct = -1.
	f.mu.Lock()
	p.status = "idle"
	f.mu.Unlock()
	now = now.Add(workerCompactCooldown + time.Second)
	sp.mu.Lock()
	sp.st.Settings.WorkerCompactPct = -1
	sp.mu.Unlock()
	t4 := queueWorkerSendTrigger(sp, "worker-1", "fourth follow-up")
	sp.deliver(context.Background(), "worker-1", []*Trigger{t4})
	if countSaid(f, p, workerCompactCommand) != 2 || t4.Status != "delivered" {
		t.Fatalf("disabled compact should skip /compact and deliver: count=%d status=%s", countSaid(f, p, workerCompactCommand), t4.Status)
	}

	// Verify HTTP settings endpoint normalizes WorkerCompactPct bounds.
	for _, tc := range []struct {
		in   int
		want int
	}{
		{85, 85},
		{-5, -1},
		{10, 0},
		{99, 0},
	} {
		body, _ := json.Marshal(map[string]any{"settings": Settings{
			RouterKind:          "claude",
			WorkerAgentSettings: WorkerAgentSettings{WorkerKind: "claude", WorkerCwd: "~"},
			WorkerCompactPct:    tc.in,
		}})
		req := httptest.NewRequest(http.MethodPost, "/api/super/settings", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		sp.s.superSaveSettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("save settings(%d) code=%d body=%s", tc.in, rec.Code, rec.Body.String())
		}
		if got := sp.settings().WorkerCompactPct; got != tc.want {
			t.Fatalf("WorkerCompactPct(%d) normalized to %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestWorkerAutoCompactUnsupportedEnginesSkipped(t *testing.T) {
	cases := []struct {
		name       string
		workerKind string
		paneKind   string
	}{
		{"shell", "shell", "shell"},
		{"custom-engine", "custom-cli", "custom-cli"},
		{"empty-worker-unsupported-pane", "", "custom-cli"},
		{"live-pane-mismatch", "claude", "shell"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, sp, p, w := setupCompactWorker(t, tc.workerKind)
			f.mu.Lock()
			p.kind = tc.paneKind
			f.mu.Unlock()
			w.Kind = tc.workerKind
			sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
				return ctxUsage{Used: 190_000, Window: 200_000} // 95%
			}

			tr := queueWorkerSendTrigger(sp, "worker-1", "never send /compact to unsupported")
			sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

			said := snapshotSaid(f, p)
			if countSaid(f, p, workerCompactCommand) != 0 {
				t.Fatalf("sent /compact to unsupported engine (%s/%s): %q", tc.workerKind, tc.paneKind, said)
			}
			if len(said) != 1 || !strings.Contains(said[0], "never send /compact to unsupported") {
				t.Fatalf("original message not delivered directly: %q", said)
			}
			if tr.Status != "delivered" {
				t.Fatalf("trigger status = %q, want delivered", tr.Status)
			}
		})
	}
}

func TestWorkerAutoCompactSkipsBusyAndRouter(t *testing.T) {
	t.Run("busy-worker-skips-compact", func(t *testing.T) {
		f, sp, p, w := setupCompactWorker(t, "claude")
		f.mu.Lock()
		p.status = "working"
		f.mu.Unlock()
		w.Status = "working"
		sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
			return ctxUsage{Used: 185_000, Window: 200_000} // 92%
		}

		tr := queueWorkerSendTrigger(sp, "worker-1", "urgent mid-turn steering")
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		if countSaid(f, p, workerCompactCommand) != 0 {
			t.Fatalf("must not send /compact while worker is working: %q", snapshotSaid(f, p))
		}
		if tr.Status != "delivered" {
			t.Fatalf("mid-turn message status = %q, want delivered", tr.Status)
		}
	})

	t.Run("router-never-uses-worker-compact", func(t *testing.T) {
		fastWorkerCompactTimings(t)
		f := newFakeHerdr(t)
		sp := newRouterTestSuper(t, f)
		pane := f.add("wR", routerLabel, routerName, "claude", sp.routerDir())
		f.mu.Lock()
		p := f.panes[pane]
		p.sim = true
		p.status = "idle"
		f.mu.Unlock()
		sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
			return ctxUsage{Used: 190_000, Window: 200_000}
		}

		tr := sp.Ingest("chat", mainThread, "you", "hello router", "", routerName, "")
		sp.tick(context.Background())

		if countSaid(f, p, workerCompactCommand) != 0 {
			t.Fatalf("router must not receive worker /compact: %q", snapshotSaid(f, p))
		}
		if tr.Status != "delivered" {
			t.Fatalf("router trigger status = %q, want delivered", tr.Status)
		}
	})
}

func TestWorkerAutoCompactConcurrentSendDeduplicates(t *testing.T) {
	f, sp, p, _ := setupCompactWorker(t, "claude")
	sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
		return ctxUsage{Used: 176_000, Window: 200_000} // 88%
	}
	var compactCalls atomic.Int32
	installCompactHandler(f, p, func() {
		compactCalls.Add(1)
		p.status = "working"
		p.screen = compactingScreenFor("claude")
		p.sim = false
		go func() {
			time.Sleep(60 * time.Millisecond)
			f.mu.Lock()
			p.status = "idle"
			p.completionSeq++
			p.screen = settledScreenFor("claude")
			p.sim = true
			f.mu.Unlock()
		}()
	})

	const n = 5
	triggers := make([]*Trigger, n)
	for i := range n {
		triggers[i] = queueWorkerSendTrigger(sp, "worker-1", fmt.Sprintf("concurrent msg %d", i))
	}

	var wg sync.WaitGroup
	for i := range n {
		tr := triggers[i]
		wg.Go(func() {
			sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
		})
	}
	wg.Wait()

	if got := compactCalls.Load(); got != 1 {
		t.Fatalf("concurrent sends triggered %d /compact calls, want exactly 1", got)
	}
	if got := countSaid(f, p, workerCompactCommand); got != 1 {
		t.Fatalf("pane received %d /compact prompts, want 1", got)
	}
	for i, tr := range triggers {
		if tr.Status != "delivered" {
			t.Fatalf("trigger %d status = %q, want delivered", i, tr.Status)
		}
	}
}

func TestWorkerAutoCompactTimeoutFallbackStillDelivers(t *testing.T) {
	f, sp, p, _ := setupCompactWorker(t, "claude")
	workerCompactTimeout = 120 * time.Millisecond
	workerCompactPoll = 20 * time.Millisecond

	sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
		return ctxUsage{Used: 180_000, Window: 200_000} // 90%
	}

	// Simulate /compact getting stuck in working beyond workerCompactTimeout.
	installCompactHandler(f, p, func() {
		p.status = "working"
	})

	tr := queueWorkerSendTrigger(sp, "worker-1", "must deliver despite compact timeout")
	start := time.Now()
	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})
	elapsed := time.Since(start)

	if elapsed > 3*time.Second {
		t.Fatalf("deliver hung on compact timeout: elapsed=%s", elapsed)
	}
	said := snapshotSaid(f, p)
	if len(said) != 2 || said[0] != workerCompactCommand || !strings.Contains(said[1], "must deliver despite compact timeout") {
		t.Fatalf("expected [/compact, original] after timeout fallback, got %q", said)
	}
	if tr.Status != "delivered" {
		t.Fatalf("original trigger status = %q, want delivered", tr.Status)
	}

	sp.mu.Lock()
	hasTimeoutEvent := false
	for _, e := range sp.st.Entries {
		if e.Role == "event" && e.Ref == "worker-1" && strings.Contains(e.Text, "自动压缩超时") {
			hasTimeoutEvent = true
			break
		}
	}
	sp.mu.Unlock()
	if !hasTimeoutEvent {
		t.Fatal("expected observable timeout fallback event")
	}
}

func TestWorkerAutoCompactSubmitFailureFallbackStillDelivers(t *testing.T) {
	f, sp, p, _ := setupCompactWorker(t, "claude")
	origConfirm := promptConfirmWait
	promptConfirmWait = 80 * time.Millisecond
	t.Cleanup(func() { promptConfirmWait = origConfirm })
	workerCompactSubmitWait = 350 * time.Millisecond

	sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
		return ctxUsage{Used: 176_000, Window: 200_000} // 88%
	}

	// Deterministically fail `/compact` (prompt_unconfirmed) while accepting
	// the subsequent original message without any racy background goroutines.
	f.mu.Lock()
	p.onPrompt = func(text string) {
		if text == workerCompactCommand {
			return
		}
		p.box += text
		p.enter()
	}
	p.onKeys = func([]string) {
		if p.box == workerCompactCommand {
			p.box = ""
		}
	}
	f.mu.Unlock()

	tr := queueWorkerSendTrigger(sp, "worker-1", "deliver after compact submit error")
	sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

	said := snapshotSaid(f, p)
	if len(said) != 1 || !strings.Contains(said[0], "deliver after compact submit error") {
		t.Fatalf("expected original message delivered after /compact submit error, got %q", said)
	}
	if tr.Status != "delivered" {
		t.Fatalf("original trigger status = %q, want delivered", tr.Status)
	}

	sp.mu.Lock()
	hasFailEvent := false
	for _, e := range sp.st.Entries {
		if e.Role == "event" && e.Ref == "worker-1" && strings.Contains(e.Text, "自动压缩未成功") {
			hasFailEvent = true
			break
		}
	}
	sp.mu.Unlock()
	if !hasFailEvent {
		t.Fatal("expected observable submit failure fallback event")
	}
}

func TestWorkerAutoCompactTickAsyncNonBlocking(t *testing.T) {
	f, sp, p1, w1 := setupCompactWorker(t, "claude")
	p2ID := f.add("wB", "w", "worker-2", "claude", "/")
	f.mu.Lock()
	p2 := f.panes[p2ID]
	p2.sim = true
	p2.status = "idle"
	f.mu.Unlock()
	w2 := &Worker{
		Name:      "worker-2",
		Kind:      "claude",
		Thread:    mainThread,
		Status:    "idle",
		PaneID:    p2ID,
		Session:   "sess-2",
		CreatedAt: time.Now().Add(-time.Minute),
	}
	sp.mu.Lock()
	sp.st.Workers[w2.Name] = w2
	sp.mu.Unlock()

	sp.workerUsageFn = func(_ context.Context, _, pane, _, _ string) ctxUsage {
		if pane == w1.PaneID {
			return ctxUsage{Used: 180_000, Window: 200_000} // 90%
		}
		return ctxUsage{Used: 20_000, Window: 200_000} // 10%
	}

	releaseCompact := make(chan struct{})
	compactEntered := make(chan struct{}, 1)
	installCompactHandler(f, p1, func() {
		p1.status = "working"
		p1.screen = compactingScreenFor("claude")
		p1.sim = false
		select {
		case compactEntered <- struct{}{}:
		default:
		}
		go func() {
			<-releaseCompact
			f.mu.Lock()
			p1.status = "done"
			p1.completionSeq++
			p1.screen = settledScreenFor("claude")
			p1.sim = true
			f.mu.Unlock()
		}()
	})

	tr1 := queueWorkerSendTrigger(sp, "worker-1", "worker-1 payload")
	tr2 := queueWorkerSendTrigger(sp, "worker-2", "worker-2 payload")

	// First tick: worker-2 delivers immediately; worker-1 starts async compact
	// WITHOUT blocking tick().
	tickDone := make(chan struct{})
	go func() {
		sp.tick(context.Background())
		close(tickDone)
	}()

	select {
	case <-tickDone:
	case <-time.After(2 * time.Second):
		close(releaseCompact)
		t.Fatal("tick() blocked on worker-1 auto-compact")
	}

	if tr2.Status != "delivered" {
		close(releaseCompact)
		t.Fatalf("worker-2 was not delivered immediately: status=%q", tr2.Status)
	}
	if tr1.Status != "queued" {
		close(releaseCompact)
		t.Fatalf("worker-1 trigger should stay queued during compact, got %q", tr1.Status)
	}

	select {
	case <-compactEntered:
	case <-time.After(2 * time.Second):
		close(releaseCompact)
		t.Fatal("worker-1 async /compact did not run")
	}

	// Second tick while compacting must not re-send /compact or drop tr1.
	sp.tick(context.Background())
	if countSaid(f, p1, workerCompactCommand) != 1 || tr1.Status != "queued" {
		close(releaseCompact)
		t.Fatalf("tick during compact misbehaved: compact=%d status=%q", countSaid(f, p1, workerCompactCommand), tr1.Status)
	}

	// Release compact and wait for routerWakeCh signal.
	close(releaseCompact)
	select {
	case <-sp.routerWakeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("completion of async auto-compact did not wake scheduler loop")
	}

	// Next tick delivers worker-1's original message immediately without re-compacting.
	sp.tick(context.Background())
	if tr1.Status != "delivered" {
		t.Fatalf("worker-1 original message not delivered after compact: status=%q", tr1.Status)
	}
	said1 := snapshotSaid(f, p1)
	if len(said1) != 2 || said1[0] != workerCompactCommand || !strings.Contains(said1[1], "worker-1 payload") {
		t.Fatalf("worker-1 prompt sequence = %q, want [/compact, original]", said1)
	}
}

func TestWorkerAutoCompactStopMidCompactCancelsCleanly(t *testing.T) {
	f, sp, p, _ := setupCompactWorker(t, "claude")
	workerCompactTimeout = 10 * time.Second
	sp.workerUsageFn = func(context.Context, string, string, string, string) ctxUsage {
		return ctxUsage{Used: 184_000, Window: 200_000} // 92%
	}

	compactStarted := make(chan struct{}, 1)
	installCompactHandler(f, p, func() {
		p.status = "working"
		p.screen = "⠋ Working… (1s)\n────────\n❯\n────────\n⏵⏵ bypass permissions on · esc to interrupt"
		p.sim = false
		select {
		case compactStarted <- struct{}{}:
		default:
		}
	})
	f.mu.Lock()
	p.onKeys = func(keys []string) {
		for _, k := range keys {
			if k == "esc" || k == "escape" || k == "ctrl+c" {
				p.status = "idle"
				p.screen = "────────\n❯\n────────\n"
			}
		}
	}
	f.mu.Unlock()

	tickCtx, cancelTick := context.WithCancel(t.Context())
	defer cancelTick()

	tr := queueWorkerSendTrigger(sp, "worker-1", "canceled mid compact")
	sp.tick(tickCtx)

	select {
	case <-compactStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("compact did not start")
	}

	sp.mu.Lock()
	doneCh := sp.workerCompacts["worker-1"].done
	sp.mu.Unlock()
	t.Cleanup(func() {
		cancelTick()
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
		}
	})

	// Stopping cancels the in-flight auto-compact and cleans up the worker.
	if err := sp.s.stopWorker(t.Context(), "worker-1"); err != nil {
		t.Fatalf("stopWorker failed: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("stopping worker did not cancel in-flight auto-compact")
	}
	if tr.Status == "delivered" {
		t.Fatalf("stopped worker trigger should not be delivered, got %q", tr.Status)
	}
}

func TestWorkerContextUsageRealTranscriptAndRemoteNode(t *testing.T) {
	t.Run("local-claude-jsonl-triggers-auto-compact", func(t *testing.T) {
		f, sp, p, w := setupCompactWorker(t, "claude")
		home := t.TempDir()
		sp.s.home = home
		sid := "11111111-2222-3333-4444-555555555555"
		w.Session = sid
		projDir := filepath.Join(home, ".claude", "projects", "-tmp-repo")
		if err := os.MkdirAll(projDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// 170,000 / 200,000 = 85% >= 80% default threshold.
		line := `{"type":"assistant","message":{"model":"claude-sonnet-4-5","usage":{"input_tokens":160000,"cache_read_input_tokens":8000,"cache_creation_input_tokens":1000,"output_tokens":1000}}}` + "\n"
		if err := os.WriteFile(filepath.Join(projDir, sid+".jsonl"), []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		installCompactHandler(f, p, func() {
			go func() {
				time.Sleep(20 * time.Millisecond)
				f.mu.Lock()
				p.status = "idle"
				p.completionSeq++
				f.mu.Unlock()
			}()
		})

		tr := queueWorkerSendTrigger(sp, "worker-1", "real transcript trigger")
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		said := snapshotSaid(f, p)
		if len(said) != 2 || said[0] != workerCompactCommand || !strings.Contains(said[1], "real transcript trigger") {
			t.Fatalf("expected auto-compact from real Claude transcript, got %q", said)
		}
	})

	t.Run("local-codex-rollout-triggers-auto-compact", func(t *testing.T) {
		f, sp, p, w := setupCompactWorker(t, "codex")
		home := t.TempDir()
		sp.s.home = home
		sid := "22222222-3333-4444-5555-666666666666"
		w.Session = sid
		sessDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "08")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// 400,000 / 475,000 = 84% >= 80% default threshold.
		line := `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":400000},"model_context_window":475000}}}` + "\n"
		if err := os.WriteFile(filepath.Join(sessDir, "rollout-2026-12-08-"+sid+".jsonl"), []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		installCompactHandler(f, p, func() {
			go func() {
				time.Sleep(20 * time.Millisecond)
				f.mu.Lock()
				p.status = "idle"
				p.completionSeq++
				f.mu.Unlock()
			}()
		})

		tr := queueWorkerSendTrigger(sp, "worker-1", "real codex rollout trigger")
		sp.deliver(context.Background(), "worker-1", []*Trigger{tr})

		said := snapshotSaid(f, p)
		if len(said) != 2 || said[0] != workerCompactCommand || !strings.Contains(said[1], "real codex rollout trigger") {
			t.Fatalf("expected auto-compact from real Codex rollout, got %q", said)
		}
	})

	t.Run("remote-node-context-endpoint", func(t *testing.T) {
		f, sp, _, _ := setupCompactWorker(t, "codex")
		hub, machine := remoteNode(t, f, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/context" {
				http.NotFound(w, r)
				return
			}
			if r.URL.Query().Get("kind") != "codex" || r.URL.Query().Get("pane") != "w1:p9" {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			writeJSON(w, http.StatusOK, ctxUsage{Used: 420_000, Window: 475_000})
		}), true)
		sp.s.herdr = hub

		u := sp.workerContextUsage(context.Background(), "codex", join("w1:p9", machine.ID), "sess-remote", "/repo")
		if u.Pct() != 88 {
			t.Fatalf("remote worker context pct = %d, want 88 (%+v)", u.Pct(), u)
		}
	})
}
