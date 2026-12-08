package collie

import (
	"strings"
	"testing"
	"time"
)

func TestResetTimeTurnBoundAndDelayedNear24h(t *testing.T) {
	const near24h = "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 00:02 UTC (in 23h57m)"
	const midnightNear24h = "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 23:59 UTC (in 23h57m)"
	const near24h15m = "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 00:02 UTC (in 23h45m)"
	utc := func(d, h, m, s int) time.Time { return time.Date(2026, 12, d, h, m, s, 0, time.UTC) }

	for _, tc := range []struct {
		name      string
		line      string
		createdAt time.Time
		turnAt    time.Time
		reportAt  time.Time
		stopAt    time.Time
		readAt    time.Time
		wantAt    time.Time
	}{
		{
			name:   "no anchor read 8m past near-24h reset falls back bounded",
			line:   near24h,
			readAt: utc(8, 0, 10, 0),
			wantAt: utc(8, 0, 11, 0),
		},
		{
			name:   "no anchor read 58m past near-24h reset falls back bounded",
			line:   near24h,
			readAt: utc(8, 1, 0, 0),
			wantAt: utc(8, 1, 1, 0),
		},
		{
			name:   "no anchor midnight-wrapped near-24h read 8m past reset falls back bounded",
			line:   midnightNear24h,
			readAt: utc(9, 0, 7, 0),
			wantAt: utc(9, 0, 8, 0),
		},
		{
			name:      "old worker (>24h) without StopAt read 8m past reset falls back bounded",
			line:      near24h,
			createdAt: utc(6, 23, 0, 0),
			readAt:    utc(8, 0, 10, 0),
			wantAt:    utc(8, 0, 11, 0),
		},
		{
			name:      "worker created at turn start read 24h05m later (8m past reset) still falls back bounded",
			line:      near24h,
			createdAt: utc(7, 0, 5, 10),
			readAt:    utc(8, 0, 10, 0),
			wantAt:    utc(8, 0, 11, 0),
		},
		{
			name:      "fresh fast turn without working tick or StopAt commits to tomorrow",
			line:      near24h,
			createdAt: utc(7, 0, 4, 50),
			readAt:    utc(7, 0, 5, 0),
			wantAt:    utc(8, 0, 3, 0),
		},
		{
			name:      "fresh fast turn 15m past clock commits to tomorrow",
			line:      near24h15m,
			createdAt: utc(7, 0, 16, 0),
			readAt:    utc(7, 0, 17, 0),
			wantAt:    utc(8, 0, 3, 0),
		},
		{
			name:      "old worker with recent TurnAt (delivery or resume) commits to tomorrow",
			line:      near24h,
			createdAt: utc(5, 12, 0, 0),
			turnAt:    utc(7, 0, 4, 50),
			readAt:    utc(7, 0, 5, 0),
			wantAt:    utc(8, 0, 3, 0),
		},
		{
			name:      "old worker with recent ReportAt commits to tomorrow",
			line:      near24h,
			createdAt: utc(5, 12, 0, 0),
			reportAt:  utc(7, 0, 4, 50),
			readAt:    utc(7, 0, 5, 0),
			wantAt:    utc(8, 0, 3, 0),
		},
		{
			name:      "hub outage after persisted StopAt resolves to bounded fallback 8m after reset",
			line:      near24h,
			createdAt: utc(6, 20, 0, 0),
			stopAt:    utc(7, 0, 5, 0),
			readAt:    utc(8, 0, 10, 0),
			wantAt:    utc(8, 0, 11, 0),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp, w := resumeTestSuper()
			w.CreatedAt, w.TurnAt, w.ReportAt = tc.createdAt, tc.turnAt, tc.reportAt
			if !tc.stopAt.IsZero() {
				w.Background = &workerBackgroundWait{Since: tc.stopAt, StopAt: tc.stopAt}
			}
			sp.workerStoppedLocked(w, tc.line, "", tc.readAt)
			if !w.ResumeAt.Equal(tc.wantAt) || w.Resumed != 1 {
				t.Fatalf("plan %v resumed %d, want %v (1)", w.ResumeAt, w.Resumed, tc.wantAt)
			}
			if heard := routerHeard(sp); len(heard) != 1 || !strings.Contains(heard[0], "after the limit resets") {
				t.Fatalf("Router heard %q", heard)
			}
		})
	}
}

func TestTickNear24hDelayed8mFastTurnAndCarryOnReplan(t *testing.T) {
	t.Run("old worker delayed 8m past near-24h reset falls back bounded", func(t *testing.T) {
		_, sp, p := simAgent(t)
		sp.st.Settings.Paused = false
		nowUTC := time.Now().UTC().Truncate(time.Minute)
		clock := nowUTC.Add(-8 * time.Minute).Format("15:04")
		w := &Worker{Name: "worker-1", Kind: "claude", Thread: mainThread, Status: "working", PaneID: "wA:p1", CreatedAt: time.Now().Add(-25 * time.Hour)}
		sp.st.Workers[w.Name] = w
		p.sim, p.status = false, "idle"
		p.detection = "working"
		p.screen = "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 " + clock + " UTC (in 23h57m)\n❯"

		sp.tick(t.Context())
		w.Background.clearAt = time.Now().Add(-backgroundFooterGrace)
		sp.tick(t.Context())

		wait := time.Until(w.ResumeAt)
		if wait < 30*time.Second || wait > 2*time.Minute || w.Resumed != 1 {
			t.Fatalf("delayed 8m first observation planned %v (in %v, resumed=%d), want bounded ~1m fallback", w.ResumeAt, wait, w.Resumed)
		}
	})

	t.Run("fresh fast turn without working tick commits to tomorrow", func(t *testing.T) {
		_, sp, p := simAgent(t)
		sp.st.Settings.Paused = false
		nowUTC := time.Now().UTC().Truncate(time.Minute)
		clock := nowUTC.Add(-3 * time.Minute).Format("15:04")
		w := &Worker{Name: "worker-1", Kind: "claude", Thread: mainThread, Status: "working", PaneID: "wA:p1", CreatedAt: time.Now().Add(-10 * time.Second)}
		sp.st.Workers[w.Name] = w
		p.sim, p.status = false, "idle"
		p.detection = "working"
		p.screen = "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 " + clock + " UTC (in 23h57m)\n❯"

		sp.tick(t.Context())
		w.Background.clearAt = time.Now().Add(-backgroundFooterGrace)
		sp.tick(t.Context())

		wait := time.Until(w.ResumeAt)
		if wait < 23*time.Hour || wait > 24*time.Hour+2*time.Minute || w.Resumed != 1 {
			t.Fatalf("fresh fast turn planned %v (in %v, resumed=%d), want tomorrow (~23h58m)", w.ResumeAt, wait, w.Resumed)
		}
	})

	t.Run("bounded fallback carry-on records TurnAt so immediate repeat commits to tomorrow", func(t *testing.T) {
		_, sp, p := simAgent(t)
		sp.st.Settings.Paused = false
		nowUTC := time.Now().UTC().Truncate(time.Minute)
		clock := nowUTC.Add(-8 * time.Minute).Format("15:04")
		w := &Worker{
			Name: "worker-1", Kind: "claude", Thread: mainThread, Status: "idle", PaneID: "wA:p1",
			CreatedAt: time.Now().Add(-25 * time.Hour),
			ResumeAt:  time.Now().Add(-time.Second),
			Resumed:   1,
		}
		sp.st.Workers[w.Name] = w
		p.sim, p.status = false, "idle"
		p.detection = "working"

		sp.resumeWorker(t.Context(), w)
		if w.TurnAt.IsZero() {
			t.Fatalf("resumeWorker did not record TurnAt")
		}

		p.screen = "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 " + clock + " UTC (in 23h51m)\n❯"
		sp.workerSettled(t.Context(), w, false)

		wait := time.Until(w.ResumeAt)
		if wait < 23*time.Hour || wait > 24*time.Hour+2*time.Minute || w.Resumed != 2 {
			t.Fatalf("post-carry-on repeat planned %v (in %v, resumed=%d), want tomorrow (~23h53m)", w.ResumeAt, wait, w.Resumed)
		}
	})
}

func TestBareStatusAndFourSpaceContinuationPrecedence(t *testing.T) {
	now := time.Date(2026, 12, 8, 7, 47, 0, 0, time.UTC)
	want1103 := time.Date(2026, 12, 8, 11, 3, 0, 0, time.UTC)

	t.Run("non-retryable heads never join continuations into quota waits", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			screen   string
			wantKind agentStop
		}{
			{"bare 403 with 4-space reset", "■ 403\n    Try again in 2 hours\n❯", stopHandOff},
			{"bare 403 with 2-space reset", "■ 403\n  Try again in 2 hours\n❯", stopHandOff},
			{"bare 401 with 4-space clock", "■ 401\n    可于 11:02 UTC (in 3h15m)\n❯", stopHandOff},
			{"Error 403 with 4-space reset", "■ Error: 403\n    Try again in 2 hours\n❯", stopHandOff},
			{"API Error 409 with 4-space reset", "■ API Error: 409 当前请求与会话绑定账号不一致\n    Try again in 2 hours\n❯", stopHandOff},
			{"HTTP 413 with 4-space reset", "■ HTTP 413 Payload Too Large\n    Try again in 2 hours\n❯", stopPayload},
		} {
			t.Run(tc.name, func(t *testing.T) {
				msg := agentStopLine(tc.screen, "")
				if msg == "" {
					t.Fatalf("agentStopLine returned empty for %q", tc.screen)
				}
				if got := classifyStop(msg); got != tc.wantKind {
					t.Fatalf("classifyStop(%q) = %v, want %v", msg, got, tc.wantKind)
				}
				sp, w := resumeTestSuper()
				sp.workerStoppedLocked(w, msg, "", now)
				if !w.RuntimeError || !w.ResumeAt.IsZero() || w.Resumed != 0 {
					t.Fatalf("expected immediate handoff for %q: runtime=%v resumeAt=%v resumed=%d", msg, w.RuntimeError, w.ResumeAt, w.Resumed)
				}
				if heard := routerHeard(sp); len(heard) != 1 || !strings.Contains(heard[0], "stopped on an error from its agent") {
					t.Fatalf("Router heard %q", heard)
				}
			})
		}
	})

	t.Run("bare 429 and quota heads join indented reset clauses without falling back to 20s", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			screen string
			wantAt time.Time
		}{
			{"bare 429 with 4-space UTC clock", "■ 429\n    可于 11:02 UTC (in 3h15m)\n❯", want1103},
			{"bare 429 with 2-space UTC clock", "■ 429\n  可于 11:02 UTC (in 3h15m)\n❯", want1103},
			{"colon marker bare 429 with 4-space UTC clock", "∷ 429\n    可于 11:02 UTC (in 3h15m)\n❯", want1103},
			{"claude indented bare 429 with 5-space UTC clock", "  ⎿  429\n     可于 11:02 UTC (in 3h15m)\n❯", want1103},
			{"bare 429 with 4-space relative wait", "■ 429\n    Try again in 2 hours\n❯", now.Add(2*time.Hour + time.Minute)},
			{"split clock clause across 4-space wrap", "■ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于\n    11:02 UTC 后重试\n❯", want1103},
		} {
			t.Run(tc.name, func(t *testing.T) {
				msg := agentStopLine(tc.screen, "")
				if got := classifyStop(msg); got != stopQuota {
					t.Fatalf("classifyStop(%q) = %v, want stopQuota", msg, got)
				}
				sp, w := resumeTestSuper()
				sp.workerStoppedLocked(w, msg, "", now)
				if !w.ResumeAt.Equal(tc.wantAt) || w.Resumed != 1 {
					t.Fatalf("msg=%q plan=%v resumed=%d, want %v (1)", msg, w.ResumeAt, w.Resumed, tc.wantAt)
				}
				if heard := routerHeard(sp); len(heard) != 1 || !strings.Contains(heard[0], "after the limit resets") {
					t.Fatalf("Router heard %q", heard)
				}
			})
		}
	})

	t.Run("retryable 429 and 503 ignore foreign indented HTTP statuses and 4-space non-quota waits", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			screen   string
			wantKind agentStop
		}{
			{"bare 429 followed by 4-space 409 marker", "■ 429\n    ■ API Error: 409 当前请求与会话绑定账号不一致\n❯", stopQuota},
			{"bare 429 followed by 4-space HTTP 409 with clock", "■ 429\n    HTTP 409 Conflict; resets 11:02 UTC\n❯", stopQuota},
			{"429 followed by 2-space HTTP 409", "■ API Error: Request rejected (429) · rate limit\n  HTTP 409 Conflict\n❯", stopQuota},
			{"503 followed by 4-space Try again in 2 hours", "■ API Error: 503 Service Unavailable\n    Try again in 2 hours\n❯", stopBlip},
		} {
			t.Run(tc.name, func(t *testing.T) {
				msg := agentStopLine(tc.screen, "")
				if got := classifyStop(msg); got != tc.wantKind {
					t.Fatalf("classifyStop(%q) = %v, want %v", msg, got, tc.wantKind)
				}
				sp, w := resumeTestSuper()
				sp.workerStoppedLocked(w, msg, "", now)
				wantAt := now.Add(routerRetryWait[0])
				if !w.ResumeAt.Equal(wantAt) || w.Resumed != 1 {
					t.Fatalf("msg=%q plan=%v resumed=%d, want 20s retry %v", msg, w.ResumeAt, w.Resumed, wantAt)
				}
				if heard := routerHeard(sp); len(heard) != 0 {
					t.Fatalf("expected 0 Router notices for %q, got %q", msg, heard)
				}
			})
		}
	})

	t.Run("incidental 403/429 numbers still do not match bare status", func(t *testing.T) {
		for _, msg := range []string{"403 ms elapsed", "429 items processed", "step failed after 403 ms"} {
			if code, ok := extractExplicitHTTPStatus(msg); ok {
				t.Fatalf("extractExplicitHTTPStatus(%q) = %d, want false", msg, code)
			}
		}
	})
}
