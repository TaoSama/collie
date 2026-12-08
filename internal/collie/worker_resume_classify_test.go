package collie

import (
	"strings"
	"testing"
	"time"
)

func TestWorkerScreenStopToRecoveryDecisions(t *testing.T) {
	base := time.Date(2026, 12, 7, 7, 47, 0, 0, time.UTC)

	t.Run("prefixless region, locked-account, and Error:401/403 hand off immediately", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			screen string
			want   string
		}{
			{"codex region en", "■ User location is not supported for the API use\n›", "User location is not supported for the API use"},
			{"codex region zh", "■ 当前网络出口落在了该引擎不支持的地区\n›", "当前网络出口落在了该引擎不支持的地区"},
			{"codex account switch", "■ 当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号\n›", "当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号"},
			{"gateway account switch", "∷ 当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号\n❯", "当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号"},
			{"generic Error 403", "■ Error: 403\n›", "Error: 403"},
			{"generic Error 401", "■ Error: 401\n›", "Error: 401"},
			{"generic Error paren 403", "■ Error: (403)\n›", "Error: (403)"},
			{"generic Error 409", "■ Error: 409\n›", "Error: 409"},
			{"marked bare 403", "■ 403\n›", "403"},
			{"marked bare 401", "■ 401\n›", "401"},
			{"prefixed 409", "∷ API Error: 409 当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号。请使用有权访问原账号的 API key\n❯", "API Error: 409 当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号。请使用有权访问原账号的 API key"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				msg := agentStopLine(tc.screen, "")
				if msg != tc.want {
					t.Fatalf("agentStopLine(%q) = %q, want %q", tc.screen, msg, tc.want)
				}
				if got := classifyStop(msg); got != stopHandOff {
					t.Fatalf("classifyStop(%q) = %d, want stopHandOff", msg, got)
				}
				sp, w := resumeTestSuper()
				sp.workerStoppedLocked(w, msg, "", base)
				if !w.ResumeAt.IsZero() || w.Resumed != 0 || w.recovery() != "error" {
					t.Fatalf("%s: must hand off without retry: resumeAt=%v resumed=%d recovery=%q", tc.name, w.ResumeAt, w.Resumed, w.recovery())
				}
				if heard := routerHeard(sp); len(heard) != 1 || !strings.Contains(heard[0], "stopped on an error from its agent") {
					t.Fatalf("%s: Router heard %q", tc.name, heard)
				}
			})
		}
		for _, direct := range []string{"■ Error: 403", "■ 403", "■ 401"} {
			if got := classifyStop(direct); got != stopHandOff {
				t.Fatalf("classifyStop(%q) = %d, want stopHandOff", direct, got)
			}
		}
		for _, incidental := range []string{
			"API Error: step at index 403 failed: operation canceled",
			"executor error; stopped after 403 ms",
		} {
			if got := classifyStop(incidental); got != stopBlip {
				t.Fatalf("classifyStop(%q) = %d, want stopBlip", incidental, got)
			}
		}
	})

	t.Run("locked-account 429 anchors to explicit UTC time, handles >200B lines, and falls back to relative duration", func(t *testing.T) {
		shortScreen := "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 11:02 UTC (in 3h15m)\n❯"
		longScreen := "∷ API Error: Request rejected (429) · " + strings.Repeat("该会话绑定的账号当前额度不足请等待额度恢复，", 8) + "可于 11:02 UTC (in 3h15m)\n❯"
		wantAt := time.Date(2026, 12, 7, 11, 3, 0, 0, time.UTC)

		// Same diagnostic read at 07:47 UTC and 07:50 UTC (3 minutes later) must both plan 11:03 UTC.
		for _, tc := range []struct {
			name    string
			screen  string
			readAt  time.Time
			clipped bool
		}{
			{"short at 07:47", shortScreen, base, false},
			{"short read 3m later at 07:50", shortScreen, base.Add(3 * time.Minute), false},
			{"long >200B at 07:47", longScreen, base, true},
			{"long >200B read 3m later at 07:50", longScreen, base.Add(3 * time.Minute), true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				msg := agentStopLine(tc.screen, "")
				if msg == "" {
					t.Fatal("agentStopLine missed locked-account 429")
				}
				sp, w := resumeTestSuper()
				sp.workerStoppedLocked(w, msg, "", tc.readAt)
				if !w.ResumeAt.Equal(wantAt) || w.Resumed != 1 {
					t.Fatalf("plan %v resumed %d, want %v (1)", w.ResumeAt, w.Resumed, wantAt)
				}
				heard := routerHeard(sp)
				if len(heard) != 1 || !strings.Contains(heard[0], "after the limit resets") || !strings.Contains(heard[0], "collie stop w1") {
					t.Fatalf("Router heard %q", heard)
				}
				if tc.clipped && (strings.Contains(heard[0], "可于 11:02 UTC") || !strings.Contains(heard[0], "…")) {
					t.Fatalf("long diagnostic was not clipped in Router notice: %q", heard[0])
				}
			})
		}

		// Without an explicit clock, relative "(in 3h15m)" is used.
		relScreen := "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足 (in 3h15m)\n❯"
		sp, w := resumeTestSuper()
		sp.workerStoppedLocked(w, agentStopLine(relScreen, ""), "", base)
		if !w.ResumeAt.Equal(base.Add(3*time.Hour+15*time.Minute+resumeAfterReset)) || w.Resumed != 1 || len(routerHeard(sp)) != 1 {
			t.Fatalf("relative-only 429: plan %v resumed %d heard %q", w.ResumeAt, w.Resumed, routerHeard(sp))
		}
	})

	t.Run("503 auth service unavailable still retries after 20s", func(t *testing.T) {
		for _, screen := range []string{
			"■ API Error: 503 authentication service is unavailable\n›",
			"■ API Error: 503; the upstream authentication service is unavailable\n›",
			"■ Error: 403; HTTP 503 Service Unavailable\n›",
		} {
			msg := agentStopLine(screen, "")
			if msg == "" {
				t.Fatalf("agentStopLine(%q) returned empty", screen)
			}
			sp, w := resumeTestSuper()
			sp.workerStoppedLocked(w, msg, "", base)
			if !w.ResumeAt.Equal(base.Add(routerRetryWait[0])) || w.Resumed != 1 || len(routerHeard(sp)) != 0 {
				t.Fatalf("%q: resumeAt=%v resumed=%d heard=%q, want 20s retry", screen, w.ResumeAt, w.Resumed, routerHeard(sp))
			}
		}
	})

	t.Run("summary exclusion and non-error lines stay ignored", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			screen  string
			summary string
		}{
			{"summary matches region en", "■ User location is not supported for the API use\n›", "看到报错 User location is not supported for the API use"},
			{"summary matches region zh", "■ 当前网络出口落在了该引擎不支持的地区\n›", "日志提示当前网络出口落在了该引擎不支持的地区"},
			{"summary matches account switch", "■ 当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号\n›", "根因是当前请求与会话绑定的账号或路由不一致；该会话不允许切换账号"},
			{"bash tool command not found", "  ⎿  bash: foo: command not found\n⏺ 已排查\n❯", "已排查"},
			{"codex indented tool cross output", "• Ran run_checks\n  └ check output follows\n    ✗ command not found\n• 已切换到备用命令并通过。\n›", "已切换到备用命令并通过。"},
			{"codex indented tool square output", "• Ran run_checks\n  └ check output follows\n    ■ command not found\n• 已切换到备用命令并通过。\n›", "已切换到备用命令并通过。"},
			{"unindented non-provider cross", "✗ command not found\n›", ""},
			{"soft warning with permanent phrase", "⚠ Warning: model not found; falling back to default\n❯", ""},
			{"ordinary assistant prose", "⏺ 当前网络出口落在了该引擎不支持的地区\n❯", ""},
		} {
			if got := agentStopLine(tc.screen, tc.summary); got != "" {
				t.Errorf("%s: agentStopLine = %q, want empty", tc.name, got)
			}
		}
	})
}
