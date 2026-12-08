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
		if got := classifyStop("■ Error: 403"); got != stopHandOff {
			t.Fatalf("classifyStop(■ Error: 403) = %d, want stopHandOff", got)
		}
	})

	t.Run("locked-account 429 waits until reset and alerts Router once", func(t *testing.T) {
		screen := "∷ API Error: Request rejected (429) · 该会话绑定的账号当前额度不足，可于 11:02 UTC (in 3h15m)\n❯"
		msg := agentStopLine(screen, "")
		if msg == "" {
			t.Fatal("agentStopLine missed locked-account 429")
		}
		sp, w := resumeTestSuper()
		sp.workerStoppedLocked(w, msg, "", base)
		wantAt := time.Date(2026, 12, 7, 11, 3, 0, 0, time.UTC)
		if !w.ResumeAt.Equal(wantAt) || w.Resumed != 1 {
			t.Fatalf("plan %v resumed %d, want %v (1)", w.ResumeAt, w.Resumed, wantAt)
		}
		if heard := routerHeard(sp); len(heard) != 1 || !strings.Contains(heard[0], "after the limit resets") || !strings.Contains(heard[0], "collie stop w1") {
			t.Fatalf("Router heard %q", heard)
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
			{"soft warning with permanent phrase", "⚠ Warning: model not found; falling back to default\n❯", ""},
			{"ordinary assistant prose", "⏺ 当前网络出口落在了该引擎不支持的地区\n❯", ""},
		} {
			if got := agentStopLine(tc.screen, tc.summary); got != "" {
				t.Errorf("%s: agentStopLine = %q, want empty", tc.name, got)
			}
		}
	})
}
