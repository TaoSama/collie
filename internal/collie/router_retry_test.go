package collie

import (
	"strings"
	"testing"
	"time"
)

func TestRouterScreenErrorWarningsAndExplicitStops(t *testing.T) {
	// Non-fatal warnings (including warnings quoting an earlier recovered API
	// error in prose, and their ordinary tree continuations) must be ignored.
	for _, screen := range []string{
		"⚠ Warning: model preview is deprecated\n  ⎿  continuing with default settings\n  └  details\n❯",
		"⚠ 警告：当前会话较长\n  │ 建议稍后交接\n❯",
		"⚠ gpt-x is no longer available. Using gpt-y instead\n❯",
		"⚠ Warning: model fallback recovered after API Error: connection reset; continuing\n❯",
		"⚠ Warning: rate limit approaching\n  └  recovered after API Error: connection reset\n❯",
	} {
		if msg, _ := routerScreenError(screen, false); msg != "" {
			t.Errorf("non-fatal warning matched as fatal error: %q from %q", msg, screen)
		}
	}

	// Explicit CLI API error on a continuation line after a warning must NOT be swallowed.
	for _, tc := range []struct {
		screen string
		want   string
	}{
		{"⚠ Warning: retry fallback active\n⎿ API Error: connection reset\n❯", "⎿ API Error: connection reset"},
		{"⚠ Warning: model fallback\n  ⎿  API Error: Overloaded\n❯", "⎿  API Error: Overloaded"},
		{"⚠ API Error: 429 Too Many Requests\n❯", "⚠ API Error: 429 Too Many Requests"},
	} {
		if got, _ := routerScreenError(tc.screen, false); got != tc.want {
			t.Fatalf("routerScreenError(%q) = %q, want %q", tc.screen, got, tc.want)
		}
	}

	// Region 400 and quick-cancel executor errors must be detected.
	for _, tc := range []struct {
		screen string
		want   routerErrorClass
	}{
		{"■ API Error: 400 FAILED_PRECONDITION: User location is not supported for the API use\n❯", routerErrRegionTransient},
		{"■ Agent executor error: CORTEX_STEP_STATUS_CANCELLED\n❯", routerErrQuickTransient},
		{"■ API Error: 404 model not found\n❯", routerErrPermanent},
	} {
		msg, _ := routerScreenError(tc.screen, false)
		if msg == "" {
			t.Fatalf("missed router error on screen: %q", tc.screen)
		}
		if got := classifyRouterTurnError(msg); got != tc.want {
			t.Fatalf("classifyRouterTurnError(%q) = %v, want %v", msg, got, tc.want)
		}
	}
}

func TestClassifyRouterTurnErrorFourTiersAndPrecedence(t *testing.T) {
	for _, tc := range []struct {
		msg      string
		want     routerErrorClass
		wantKind agentStop
	}{
		// Quick transient (2s, 5s) — incidental numbers like "429 ms" or "index 503" must NOT hijack classification
		{"Agent executor error: CORTEX_STEP_STATUS_CANCELLED", routerErrQuickTransient, stopBlip},
		{"expected pending step, got completed", routerErrQuickTransient, stopBlip},
		{"Send Message Error: Failed to start a conversation: backend returned an empty conversation id", routerErrQuickTransient, stopBlip},
		{"operation canceled", routerErrQuickTransient, stopBlip},
		{"API Error: step at index 503 failed: operation canceled", routerErrQuickTransient, stopBlip},
		{"executor error; stopped after 429 ms", routerErrQuickTransient, stopBlip},
		// Region transient (2.5s x 1) — explicit 400 wins even when body mentions tenant 403
		{"API Error: 400 FAILED_PRECONDITION: User location is not supported for the API use", routerErrRegionTransient, stopBlip},
		{"API Error: 400; region is not supported in tenant 403", routerErrRegionTransient, stopBlip},
		{"API Error: 400; tenant (403 Forbidden); region is not supported", routerErrRegionTransient, stopBlip},
		{"API Error: Bad Request (400); User location is not supported", routerErrRegionTransient, stopBlip},
		{"API Error: tenant (403); region is not supported", routerErrRegionTransient, stopBlip},
		{"Error: country, region, or territory not supported", routerErrRegionTransient, stopBlip},
		{"当前网络出口落在了该引擎不支持的地区", routerErrRegionTransient, stopBlip},
		// Server transient (20s, 1m, 3m) — explicit labeled HTTP status wins over incidental parens/phrases/words
		{"429", routerErrServerTransient, stopQuota},
		{"API Error: 429 Too Many Requests", routerErrServerTransient, stopQuota},
		{"API Error: Too Many Requests (429); region is not supported", routerErrServerTransient, stopQuota},
		{"API Error: Request rejected (429); region is not supported", routerErrServerTransient, stopQuota},
		{"API Error: 501; region is not supported", routerErrServerTransient, stopBlip},
		{"API Error: 503 Service Unavailable", routerErrServerTransient, stopBlip},
		{"API Error: Service Unavailable (503); region is not supported", routerErrServerTransient, stopBlip},
		{"API Error: 503 Service Unavailable; region is not supported", routerErrServerTransient, stopBlip},
		{"API Error: 503; the upstream authentication service is unavailable", routerErrServerTransient, stopBlip},
		{"Send Message Error: tenant (403); HTTP 503 Service Unavailable", routerErrServerTransient, stopBlip},
		{"Send Message Error: tenant (403 Forbidden); HTTP 503 Service Unavailable", routerErrServerTransient, stopBlip},
		{"API Error: tenant (403 Forbidden); status code 503", routerErrServerTransient, stopBlip},
		{"API Error: tenant (403); status code 503", routerErrServerTransient, stopBlip},
		{"API Error: 408 Request Timeout; region is not supported", routerErrServerTransient, stopBlip},
		{"Send Message Error: Connection dropped", routerErrServerTransient, stopBlip},
		{"API Error: Request rejected (429) · 该会话绑定的账号当前额度不足 可于 03:02 UTC 后重试", routerErrServerTransient, stopQuota},
		// Permanent (0 retries) — 413 (including compact, text-prefixed & parenthesized) produces stopPayload; explicit 4xx wins over region
		{"Not logged in", routerErrPermanent, stopHandOff},
		{"API Error: 401 Unauthorized", routerErrPermanent, stopHandOff},
		{"API Error: 403 Forbidden; user location is not supported", routerErrPermanent, stopHandOff},
		{"API Error: Forbidden (403); user location is not supported", routerErrPermanent, stopHandOff},
		{"API Error: (403 Forbidden)", routerErrPermanent, stopHandOff},
		{"API Error: 404 model not found", routerErrPermanent, stopBlip},
		{"API Error: Not Found (404)", routerErrPermanent, stopBlip},
		{"API Error: Unsupported Media Type (415)", routerErrPermanent, stopBlip},
		{"Error: 415 Unsupported Media Type", routerErrPermanent, stopBlip},
		{"API Error: Payment Required (402)", routerErrPermanent, stopHandOff},
		{"API Error: 414 URI Too Long", routerErrPermanent, stopBlip},
		{"API Error: Request Header Fields Too Large (431)", routerErrPermanent, stopBlip},
		{"API Error: HTTP Version Not Supported (505)", routerErrServerTransient, stopBlip},
		{"API Error: Request rejected (410); region is not supported", routerErrPermanent, stopBlip},
		{"API Error: 451 Unavailable For Legal Reasons; region is not supported", routerErrPermanent, stopBlip},
		{"API Error: 400 invalid_request_error", routerErrPermanent, stopBlip},
		{"API Error: 400 context length exceeded", routerErrPermanent, stopBlip},
		{"unexpected status 413 Payload Too Large", routerErrPermanent, stopPayload},
		{"API Error: 413 Payload Too Large; user location is not supported", routerErrPermanent, stopPayload},
		{"API Error:(413)", routerErrPermanent, stopPayload},
		{"API Error: (413)", routerErrPermanent, stopPayload},
		{"API Error: Content Too Large (413)", routerErrPermanent, stopPayload},
		{"API Error: Payload Too Large (413); user location is not supported", routerErrPermanent, stopPayload},
		{"API Error: Request rejected (413)", routerErrPermanent, stopPayload},
		{"API Error: Request rejected (413); user location is not supported", routerErrPermanent, stopPayload},
		{"Send Message Error: Failed to start a conversation: unauthorized", routerErrPermanent, stopHandOff},
		{"Send Message Error: Failed to start a conversation: HTTP 413 Payload Too Large", routerErrPermanent, stopPayload},
		{"Send Message Error: Request rejected (413)", routerErrPermanent, stopPayload},
		{"Send Message Error:(413)", routerErrPermanent, stopPayload},
	} {
		gotClass, gotKind := classifyRouterFailure(tc.msg)
		if gotClass != tc.want || gotKind != tc.wantKind {
			t.Errorf("classifyRouterFailure(%q) = (%v, %v), want (%v, %v)", tc.msg, gotClass, gotKind, tc.want, tc.wantKind)
		}
	}

	for _, msg413 := range []string{
		"API Error: 413 Payload Too Large; user location is not supported",
		"API Error:(413)",
		"API Error: Content Too Large (413)",
		"API Error: Request rejected (413)",
		"Send Message Error: Request rejected (413)",
		"Send Message Error:(413)",
	} {
		class, kind := classifyRouterFailure(msg413)
		if waits := routerRetrySchedule(class); len(waits) != 0 {
			t.Fatalf("%q must have 0 retries, got %v", msg413, waits)
		}
		if notice := formatRouterErrorNotice(msg413, msg413, kind, class, 0, false); !strings.Contains(notice, routerPayloadStopNotice) {
			t.Fatalf("%q notice = %q, want payload notice", msg413, notice)
		}
		turn := &routerTurn{Alerted: true, FailReason: msg413}
		if got := turn.problem(); got != routerPayloadStopNotice {
			t.Fatalf("%q turn.problem() = %q, want %q", msg413, got, routerPayloadStopNotice)
		}
	}
}

func TestRouterFourTierSilentRetryAndTerminalNotices(t *testing.T) {
	t.Run("quick transient retries silently at 2s and 5s then surfaces once", func(t *testing.T) {
		f := newFakeHerdr(t)
		sp := newRouterTestSuper(t, f)
		cur := time.Date(2026, 12, 7, 17, 20, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return cur }

		pane := f.add("router", routerLabel, routerName, "agy", sp.routerDir())
		p := f.panes[pane]
		p.sim = true
		if _, _, err := sp.sayLocked("work", "", "", ""); err != nil {
			t.Fatal(err)
		}
		sp.tick(t.Context())
		entriesBefore := len(sp.st.Entries)

		p.sim, p.status, p.screen = false, "idle", "■ Agent executor error: CORTEX_STEP_STATUS_CANCELLED\n❯"
		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)

		if sp.routerTurn == nil || !sp.routerTurn.RetryAt.Equal(cur.Add(2*time.Second)) || sp.routerTurn.Alerted {
			t.Fatalf("expected 2s silent retry: %+v", sp.routerTurn)
		}
		if len(sp.st.Entries) != entriesBefore {
			t.Fatalf("silent retry spammed chat: %+v", sp.st.Entries[entriesBefore:])
		}

		cur = cur.Add(2 * time.Second)
		p.onPrompt = func(s string) { p.said = append(p.said, s); p.seq++ }
		sp.routerSettled(t.Context(), pane)
		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)
		if sp.routerTurn.Retries != 1 || !sp.routerTurn.RetryAt.Equal(cur.Add(5*time.Second)) || sp.routerTurn.Alerted {
			t.Fatalf("expected 5s silent retry: %+v", sp.routerTurn)
		}
		if len(sp.st.Entries) != entriesBefore {
			t.Fatalf("second silent retry spammed chat: %+v", sp.st.Entries[entriesBefore:])
		}

		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)
		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)
		if !sp.routerTurn.Alerted || !sp.routerTurn.RetryAt.IsZero() {
			t.Fatalf("expected terminal alert after 2 retries: %+v", sp.routerTurn)
		}
		if len(sp.st.Entries) != entriesBefore+1 {
			t.Fatalf("expected exactly 1 terminal error entry, got %d", len(sp.st.Entries)-entriesBefore)
		}
		last := sp.st.Entries[len(sp.st.Entries)-1]
		if last.Tone != "error" || !strings.Contains(last.Text, "自动重试 2 次后仍未恢复") || !strings.Contains(last.Text, "换 Agent 重试") {
			t.Fatalf("unexpected terminal quick-retry notice: %+v", last)
		}
	})

	t.Run("region 400 retries silently once at 2.5s then gives proxy hint", func(t *testing.T) {
		f := newFakeHerdr(t)
		sp := newRouterTestSuper(t, f)
		cur := time.Date(2026, 12, 7, 17, 30, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return cur }

		pane := f.add("router", routerLabel, routerName, "claude", sp.routerDir())
		p := f.panes[pane]
		p.sim = true
		if _, _, err := sp.sayLocked("work", "", "", ""); err != nil {
			t.Fatal(err)
		}
		sp.tick(t.Context())
		entriesBefore := len(sp.st.Entries)

		p.sim, p.status, p.screen = false, "idle", "■ API Error: 400 FAILED_PRECONDITION: User location is not supported for the API use\n❯"
		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)

		if sp.routerTurn == nil || !sp.routerTurn.RetryAt.Equal(cur.Add(2500*time.Millisecond)) || sp.routerTurn.Alerted {
			t.Fatalf("expected 2.5s silent region retry: %+v", sp.routerTurn)
		}
		if len(sp.st.Entries) != entriesBefore {
			t.Fatalf("region silent retry should not post chat error: %+v", sp.st.Entries[entriesBefore:])
		}

		cur = cur.Add(2500 * time.Millisecond)
		p.onPrompt = func(s string) { p.said = append(p.said, s); p.seq++ }
		sp.routerSettled(t.Context(), pane)
		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)

		if !sp.routerTurn.Alerted || !sp.routerTurn.RetryAt.IsZero() {
			t.Fatalf("region error should stop retrying after 1 attempt: %+v", sp.routerTurn)
		}
		if len(sp.st.Entries) != entriesBefore+1 {
			t.Fatalf("expected 1 terminal region notice, got %d", len(sp.st.Entries)-entriesBefore)
		}
		last := sp.st.Entries[len(sp.st.Entries)-1]
		if !strings.Contains(last.Text, "不支持的地区") || !strings.Contains(last.Text, "代理") || !strings.Contains(last.Text, "换 Agent 重试") {
			t.Fatalf("unexpected region notice: %+v", last)
		}
		if !strings.Contains(sp.routerProblem, "代理") {
			t.Fatalf("routerProblem missing proxy hint: %q", sp.routerProblem)
		}
	})

	t.Run("generic 429 retries silently and private turn redacts notices", func(t *testing.T) {
		f := newFakeHerdr(t)
		sp := newRouterTestSuper(t, f)
		cur := time.Date(2026, 12, 7, 17, 40, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return cur }

		pane := f.add("router", routerLabel, routerName, "claude", sp.routerDir())
		p := f.panes[pane]
		p.sim = true
		if _, _, err := sp.sayLocked("work", "", "", ""); err != nil {
			t.Fatal(err)
		}
		sp.tick(t.Context())
		entriesBefore := len(sp.st.Entries)

		p.sim, p.status, p.screen = false, "idle", "API Error: 429 Too Many Requests\n❯"
		cur = cur.Add(5 * time.Second)
		sp.routerSettled(t.Context(), pane)
		if sp.routerTurn == nil || !sp.routerTurn.RetryAt.Equal(cur.Add(20*time.Second)) || sp.routerTurn.Alerted || len(sp.st.Entries) != entriesBefore {
			t.Fatalf("generic 429 should schedule 20s silent retry: turn=%+v entries=%d", sp.routerTurn, len(sp.st.Entries)-entriesBefore)
		}

		// Private turn redacts region/permanent errors while preserving classification.
		f2 := newFakeHerdr(t)
		sp2 := newRouterTestSuper(t, f2)
		sp2.nowFn = func() time.Time { return cur }
		pane2 := f2.add("router", routerLabel, routerName, "claude", sp2.routerDir())
		p2 := f2.panes[pane2]
		p2.sim = true
		sp2.Ingest("system", "ext:private:room", "fixture", "private work", "", routerName, "")
		sp2.tick(t.Context())
		p2.sim, p2.status, p2.screen = false, "idle", "■ API Error: 400 FAILED_PRECONDITION: User location is not supported (secret-proxy-token)\n❯"
		cur = cur.Add(5 * time.Second)
		sp2.routerSettled(t.Context(), pane2)
		if sp2.routerTurn.RetryAt.IsZero() || sp2.routerTurn.FailReason != "Agent API error" {
			t.Fatalf("private region turn = %+v", sp2.routerTurn)
		}
		cur = cur.Add(2500 * time.Millisecond)
		p2.onPrompt = func(s string) { p2.said = append(p2.said, s); p2.seq++ }
		sp2.routerSettled(t.Context(), pane2)
		cur = cur.Add(5 * time.Second)
		sp2.routerSettled(t.Context(), pane2)
		ev := chatEvents(sp2)
		if strings.Contains(ev, "secret-proxy-token") || !strings.Contains(ev, "Agent API error") || !strings.Contains(ev, "换 Agent 重试") {
			t.Fatalf("private turn leaked details or lost redaction: %q", ev)
		}
	})

	t.Run("explicit HTTP status drives both routerSettled and deliveryRejectedLocked", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			errLine     string
			wantWait    time.Duration
			wantPayload bool
		}{
			{"400 region with tenant 403", "API Error: 400; region is not supported in tenant 403", 2500 * time.Millisecond, false},
			{"503 with authentication wording", "API Error: 503; the upstream authentication service is unavailable", 20 * time.Second, false},
			{"labeled HTTP 503 beats tenant (403)", "Send Message Error: tenant (403); HTTP 503 Service Unavailable", 20 * time.Second, false},
			{"labeled HTTP 503 beats tenant (403 Forbidden)", "Send Message Error: tenant (403 Forbidden); HTTP 503 Service Unavailable", 20 * time.Second, false},
			{"executor error with 429 ms", "executor error; stopped after 429 ms", 2 * time.Second, false},
			{"compact API Error:(413) payload notice", "API Error:(413)", 0, true},
			{"text-prefixed Content Too Large (413) payload notice", "API Error: Content Too Large (413)", 0, true},
			{"text-prefixed Not Found (404) zero retry", "API Error: Not Found (404)", 0, false},
			{"text-prefixed Unsupported Media Type (415) zero retry", "API Error: Unsupported Media Type (415)", 0, false},
			{"forward Error: 415 Unsupported Media Type zero retry", "Error: 415 Unsupported Media Type", 0, false},
			{"long >240B diagnostic with trailing HTTP 503 after Not Found (404)", "API Error: previous check Not Found (404); " + strings.Repeat("diag ", 52) + "; HTTP 503 Service Unavailable", 20 * time.Second, false},
			{"long >240B diagnostic with trailing HTTP 413 Content Too Large", "API Error: upload staging " + strings.Repeat("detail ", 40) + "; HTTP 413 Content Too Large", 0, true},
			{"long >240B 400 diagnostic with trailing region wording", "API Error: 400 " + strings.Repeat("context ", 36) + "; User location is not supported for the API use", 2500 * time.Millisecond, false},
			{"parenthesized 413 payload notice", "API Error: Request rejected (413)", 0, true},
		} {
			t.Run("settled/"+tc.name, func(t *testing.T) {
				f := newFakeHerdr(t)
				sp := newRouterTestSuper(t, f)
				cur := time.Date(2026, 12, 7, 18, 40, 0, 0, time.UTC)
				sp.nowFn = func() time.Time { return cur }
				pane := f.add("router", routerLabel, routerName, "claude", sp.routerDir())
				p := f.panes[pane]
				p.sim = true
				if _, _, err := sp.sayLocked("work", "", "", ""); err != nil {
					t.Fatal(err)
				}
				sp.tick(t.Context())
				p.sim, p.status, p.screen = false, "idle", "■ "+tc.errLine+"\n❯"
				cur = cur.Add(5 * time.Second)
				sp.routerSettled(t.Context(), pane)
				if tc.wantPayload {
					if sp.routerTurn == nil || !sp.routerTurn.Alerted || !sp.routerTurn.RetryAt.IsZero() {
						t.Fatalf("expected 0-retry alerted payload turn: %+v", sp.routerTurn)
					}
					if sp.routerProblem != routerPayloadStopNotice || !strings.Contains(chatEvents(sp), routerPayloadStopNotice) {
						t.Fatalf("missing payload stop notice: problem=%q events=%q", sp.routerProblem, chatEvents(sp))
					}
					return
				}
				if tc.wantWait == 0 {
					if sp.routerTurn == nil || !sp.routerTurn.Alerted || !sp.routerTurn.RetryAt.IsZero() {
						t.Fatalf("expected 0-retry permanent turn: %+v", sp.routerTurn)
					}
					if sp.routerProblem == "" {
						t.Fatalf("expected non-empty routerProblem for permanent error: %+v", sp.routerTurn)
					}
					return
				}
				if sp.routerTurn == nil || !sp.routerTurn.RetryAt.Equal(cur.Add(tc.wantWait)) || sp.routerTurn.Alerted {
					t.Fatalf("got retryAt=%v alerted=%v, want +%s silent", sp.routerTurn.RetryAt, sp.routerTurn.Alerted, tc.wantWait)
				}
			})

			t.Run("rejected/"+tc.name, func(t *testing.T) {
				f := newFakeHerdr(t)
				sp := newRouterTestSuper(t, f)
				cur := time.Date(2026, 12, 7, 18, 45, 0, 0, time.UTC)
				sp.nowFn = func() time.Time { return cur }
				pane := f.add("router", routerLabel, routerName, "agy", sp.routerDir())
				_, tr, err := sp.sayLocked("work", "", "", "")
				if err != nil {
					t.Fatal(err)
				}
				sp.mu.Lock()
				sp.deliveryRejectedLocked(routerName, pane, []*Trigger{tr}, tc.errLine)
				sp.mu.Unlock()
				if tc.wantPayload {
					if tr.Status != "failed" || !strings.Contains(chatEvents(sp), routerPayloadStopNotice) {
						t.Fatalf("expected 0-retry payload notice on rejected delivery: status=%s events=%q", tr.Status, chatEvents(sp))
					}
					return
				}
				if tc.wantWait == 0 {
					if tr.Status != "failed" || (sp.routerTurn != nil && !sp.routerTurn.RetryAt.IsZero()) {
						t.Fatalf("expected 0-retry permanent rejected delivery: status=%s turn=%+v", tr.Status, sp.routerTurn)
					}
					return
				}
				if sp.routerTurn == nil || !sp.routerTurn.RetryAt.Equal(cur.Add(tc.wantWait)) || tr.Status != "queued" {
					t.Fatalf("rejected %s: turn=%+v status=%s, want +%s queued", tc.name, sp.routerTurn, tr.Status, tc.wantWait)
				}
			})
		}

		// Verify persisted FailClass survives SQLite reload after clipping a >240B 413 diagnostic.
		t.Run("long 413 FailClass persists across hub restart", func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			cur := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
			sp.nowFn = func() time.Time { return cur }
			pane := f.add("router", routerLabel, routerName, "claude", sp.routerDir())
			p := f.panes[pane]
			p.sim = true
			if _, _, err := sp.sayLocked("work", "", "", ""); err != nil {
				t.Fatal(err)
			}
			sp.tick(t.Context())
			long413 := "■ API Error: upload staging " + strings.Repeat("detail ", 40) + "; HTTP 413 Content Too Large\n❯"
			p.sim, p.status, p.screen = false, "idle", long413
			cur = cur.Add(5 * time.Second)
			sp.routerSettled(t.Context(), pane)
			if sp.routerProblem != routerPayloadStopNotice || sp.routerTurn.FailClass != "payload" {
				t.Fatalf("before reload: problem=%q failClass=%q", sp.routerProblem, sp.routerTurn.FailClass)
			}
			reopened := reopenRouterHub(t, sp)
			if reopened.routerProblem != routerPayloadStopNotice {
				t.Fatalf("after reload: problem=%q, want %q", reopened.routerProblem, routerPayloadStopNotice)
			}
		})
	})
}
