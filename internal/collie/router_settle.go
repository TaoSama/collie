package collie

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

var routerErrorPrefix = regexp.MustCompile(`(?i)^[\W]*(⚠|■|error\b)`)

// Scan the output after the last prompt boundary. Prompts can include
// quoted error messages, and an earlier attempt can still be on screen.
func routerScreenError(screen string) (string, agentStop) {
	lines := strings.Split(screen, "\n")
	top, bottom, framed := claudePromptRules(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		if !isPromptLine(lines[i]) {
			continue
		}
		if framed && top < i && i < bottom && isPromptLine(lines[top+1]) {
			lines = lines[:top]
		} else if emptyBoxRe.MatchString(lines[i]) {
			lines = lines[:i]
		}
		break
	}
	start := 0
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Reply with `collie reply`") ||
			(strings.Contains(line, routerRetryMark) && !strings.HasPrefix(line, "⎿")) ||
			strings.HasPrefix(line, "❯ ") || strings.HasPrefix(line, "› ") {
			start = i + 1
		}
	}
	for i := len(lines) - 1; i >= start; i-- {
		line := strings.TrimSpace(lines[i])
		if workerStopRe.MatchString(line) || routerErrorPrefix.MatchString(line) {
			return clip(line, 240), classifyStop(line)
		}
	}
	return "", stopBlip
}

// The idle state is sampled by tick before it sends any new prompts.
func (sp *Super) routerSettled(ctx context.Context, pane string) {
	sp.mu.Lock()
	turn := sp.routerTurn
	if turn == nil || turn.Pane != pane || sp.privateAskPane == pane ||
		sp.routerRestarting || sp.routerSwitch != nil || sp.routerSending || time.Since(turn.LastAt) < 4*time.Second {
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	rr, err := sp.s.herdr.Read(ctx, pane, "recent_unwrapped", "text", 60)
	if err != nil {
		return // an unavailable screen can't settle this turn
	}
	msg, kind := routerScreenError(rr.Text)
	if msg != "" && (turn.RedactError || sp.s.privateWorkbenchScrollback(ctx, pane)) {
		msg = "Agent API error"
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.routerTurn != turn || sp.routerRestarting || sp.routerSwitch != nil || sp.routerSending || sp.privateAskPane == pane {
		return
	}
	if msg == "" {
		if sp.saveRouterProgressLocked(nil, sp.routerFresh) {
			sp.routerProblem = ""
		}
		return
	}

	if !turn.RetryAt.IsZero() {
		if !time.Now().Before(turn.RetryAt) {
			sp.retryRouterLocked(ctx, turn)
		}
		return
	}
	canRetry := kind != stopHandOff && turn.Retries < len(routerRetryWait)
	if !canRetry && turn.Failed && turn.FailReason == msg && sp.routerProblem != "" {
		return
	}
	next := *turn
	next.Failed, next.FailReason = true, msg
	if canRetry {
		wait := routerRetryWait[turn.Retries]
		next.RetryAt = time.Now().Add(wait)
		if sp.saveRouterProgressLocked(&next, sp.routerFresh) {
			sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 遇到 API 错误（%s），%s后自动重试", clip(msg, 80), waitText(wait)), "", "info")
		}
		return
	}
	if sp.saveRouterProgressLocked(&next, sp.routerFresh) {
		sp.routerProblem = "Agent 的请求失败。可以检查登录、额度和网络，或换一个 Agent。"
		sp.addEntryLocked("event", mainThread, "Collie 出错了："+msg+"。可以在终端里让它继续，或在 自动化 → 设置 里给 Collie 换一个 Agent。", routerName, "error")
	}
}

var routerRetryWait = []time.Duration{20 * time.Second, time.Minute, 3 * time.Minute}

const routerRetryMark = "[collie] Your last turn stopped"

func waitText(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	}
	return fmt.Sprintf("%d 分钟", int(d.Minutes()))
}

// Retries are driven by tick, with a durable deadline and the original pane.
func (sp *Super) retryRouterLocked(ctx context.Context, turn *routerTurn) {
	next := *turn
	next.Retries++
	next.RetryAt = time.Time{}
	next.LastAt = time.Now()
	if !sp.saveRouterProgressLocked(&next, sp.routerFresh) {
		return
	}
	sp.routerSending = true
	sp.mu.Unlock()
	err := sp.s.herdr.Prompt(ctx, turn.Pane, routerRetryMark+" on an API error. Carry on with what you were doing; the events you had are still yours to handle.")
	sp.mu.Lock()
	sp.routerSending = false
	if err != nil {
		log.Printf("router retry: %v", err)
	}
}
