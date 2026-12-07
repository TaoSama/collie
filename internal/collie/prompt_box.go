package collie

import (
	"context"
	"log"
	"strings"
	"time"
)

func isComposerBottomRule(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	return strings.HasPrefix(t, "╰") || strings.Trim(t, "─━") == ""
}

// screenInputBox splits a terminal screen into the active composer input box
// (including continuation lines before any closing frame rule) and the
// scrollback lines above it.
func screenInputBox(screen, kind string) (in string, above []string) {
	lines := strings.Split(screen, "\n")
	box := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		if isPromptLine(lines[i]) {
			box = i
			break
		}
	}
	above = lines
	if box < len(lines) {
		end := len(lines)
		for i := box + 1; i < len(lines); i++ {
			if isComposerBottomRule(lines[i]) {
				end = i
				break
			}
		}
		in, above = strings.Join(lines[box:end], "\n"), lines[:box]
	}
	if kind == "claude" {
		top, bottom, ruled := claudePromptRules(lines)
		if ruled && top < box && box < bottom && isPromptLine(lines[top+1]) &&
			strings.HasPrefix(strings.TrimSpace(lines[top+1]), "❯") {
			in, above = strings.Join(lines[top+1:bottom], "\n"), lines[:top]
		}
	}
	return in, above
}

// screenHasUnsentPrompt reports whether the active composer box visibly holds
// an unsent paste badge or the prompt's opening snippet (swallowed Enter),
// without matching sent scrollback above an empty composer.
func screenHasUnsentPrompt(screen, prompt, kind string) bool {
	in, _ := screenInputBox(screen, kind)
	if in == "" {
		return false
	}
	low := strings.ToLower(in)
	if strings.Contains(low, "[pasted content") || strings.Contains(low, "[pasted text") {
		return true
	}
	first := strings.TrimSpace(firstLine(prompt))
	if r := []rune(first); len(r) > promptProbeRunes {
		first = string(r[:promptProbeRunes])
	}
	snippet := strings.TrimSpace(first)
	if len([]rune(snippet)) >= 6 && strings.Contains(in, snippet) {
		return true
	}
	return false
}

// pendingReadBackUnsent requires positive identity evidence linking the unsent
// input box to this delivery: the trigger's own event ID must be visible in
// the active input box. Anonymous collapsed paste badges stay read-only so two
// drafts sharing the same collapsed tag can never be mis-submitted.
func pendingReadBackUnsent(screen, kind, id string) bool {
	return screenPrompt(screen, receiptProbe(id), kind).probeTyped
}

// sendRecoveryEnter re-verifies grace deadline, live agent status, absence of
// an approval dialog, and the trigger's own event ID in a fresh read-back
// after EnterSent has been durably claimed, then presses Enter once.
func (sp *Super) sendRecoveryEnter(ctx context.Context, pane, kind, id string, until time.Time) {
	remaining := until.Sub(sp.now())
	if remaining <= 0 {
		log.Printf("receipt %s: grace expired during enter claim on %s; skipping send_keys", id, pane)
		return
	}
	checkCtx, cancelCheck := context.WithTimeout(ctx, min(time.Second, remaining))
	var info struct {
		Agent Agent `json:"agent"`
	}
	if err := sp.s.herdr.Call(checkCtx, "agent.get", map[string]any{"target": pane}, &info); err != nil {
		cancelCheck()
		log.Printf("receipt %s: fresh agent check failed before recovery enter on %s: %v", id, pane, err)
		return
	}
	if info.Agent.AgentStatus == "blocked" {
		cancelCheck()
		log.Printf("receipt %s: agent became blocked during enter claim on %s; skipping send_keys", id, pane)
		return
	}
	res, err := sp.s.herdr.Read(checkCtx, pane, "recent_unwrapped", "text", promptReadLines)
	cancelCheck()
	if err != nil {
		log.Printf("receipt %s: fresh screen read failed before recovery enter on %s: %v", id, pane, err)
		return
	}
	if screenAsks(res.Text) || receiptOnScreen(res.Text, kind, id) || !pendingReadBackUnsent(res.Text, kind, id) {
		log.Printf("receipt %s: composer changed during enter claim on %s; keeping read-only", id, pane)
		return
	}
	remaining = until.Sub(sp.now())
	if remaining <= 0 {
		log.Printf("receipt %s: grace expired during fresh check on %s; skipping send_keys", id, pane)
		return
	}
	enterCtx, cancelEnter := context.WithTimeout(ctx, min(2*time.Second, remaining))
	err = sp.s.herdr.SendKeys(enterCtx, pane, "enter")
	cancelEnter()
	if err != nil {
		log.Printf("receipt %s: recovery enter on %s uncertain: %v", id, pane, err)
		return
	}
	log.Printf("receipt %s: detected unsent prompt in composer on %s; sent enter", id, pane)
}
