package collie

import (
	"context"
	"regexp"
	"strings"
	"time"
)

type askCheck struct {
	at           time.Time
	from, status string
}

// idleButAsking corrects herdr's "idle" for a startup or approval dialog.
func (h *Herdr) idleButAsking(ctx context.Context, pane string) bool {
	return h.cachedDialogStatus(ctx, pane, "", "idle") == "blocked"
}

func (h *Herdr) cachedDialogStatus(ctx context.Context, pane, kind, raw string) string {
	ttl := 3 * time.Second
	if raw == "blocked" {
		ttl = 500 * time.Millisecond
	}
	h.mu.RLock()
	c, ok := h.asks[pane]
	h.mu.RUnlock()
	if ok && c.from == raw && time.Since(c.at) < ttl {
		return c.status
	}
	status := raw
	cacheable := true
	if raw != "blocked" {
		if res, err := h.Read(ctx, pane, "detection", "text", 0); err == nil {
			switch {
			case screenAsks(res.Text):
				status = "blocked"
			case screenCompacting(kind, res.Text):
				cacheable = false
			case (raw == "done" || raw == "idle" || raw == "unknown") && screenWorking(kind, res.Text):
				status = "working"
				cacheable = false
			}
		}
	} else {
		screen, err := h.Read(ctx, pane, "visible", "ansi", 0)
		if err != nil {
			return status
		}
		if claudeEffortDialog(plainClaudeEffort(screen.Text)) {
			status = "unknown"
		} else if _, effort, refused := claudeEffortReceipt(screen.Text); effort != "" || refused != nil {
			// Herdr may still report blocked just after the picker closed.
			status = "idle"
		}
	}
	if cacheable {
		h.mu.Lock()
		h.asks[pane] = askCheck{time.Now(), raw, status}
		h.mu.Unlock()
	}
	return status
}

// fixStatus distinguishes real approvals from Claude's effort picker and
// catches prompts or active turns that Herdr sees as idle, done, unknown, or starting.
func (h *Herdr) fixStatus(ctx context.Context, item map[string]any) bool {
	pane, _ := item["pane_id"].(string)
	status, _ := item["agent_status"].(string)
	kind, _ := item["agent"].(string)
	checkAsks := status == "idle" || status == "done" || status == "unknown" || status == "starting"
	checkEffort := status == "blocked" && kind == "claude"
	if pane == "" || kind == "" || (!checkAsks && !checkEffort) {
		return false
	}
	if corrected := h.cachedDialogStatus(ctx, pane, kind, status); corrected != status {
		item["agent_status"] = corrected
		return true
	}
	return false
}

// ScreenAsks reports whether a pane's screen shows a question with choices.
func (h *Herdr) ScreenAsks(ctx context.Context, pane string) bool {
	asking, ok := h.screenAsksChecked(ctx, pane)
	return ok && asking
}

// screenAsksChecked distinguishes "read succeeded with no dialog" from a read
// error so key-injection guards fail closed when detection cannot be read.
func (h *Herdr) screenAsksChecked(ctx context.Context, pane string) (asking, ok bool) {
	res, err := h.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return false, false
	}
	return screenAsks(res.Text), true
}

// ReadAsk reads the screen a dialog would be on. Codex hides mid-turn questions
// under "Queued follow-up inputs" until Shift+Left opens them. The hint reads
// "⇧← to answer" or "shift+← to answer" on Linux.
func (h *Herdr) ReadAsk(ctx context.Context, pane string) (string, error) {
	res, err := h.Read(ctx, pane, "detection", "text", 0)
	if err != nil || !codexQueuedAsk(res.Text) {
		return res.Text, err
	}
	h.mu.Lock()
	recent := time.Since(h.unfolded[pane]) < unfoldEvery
	if !recent {
		h.unfolded[pane] = time.Now()
	}
	h.mu.Unlock()
	if recent {
		return res.Text, nil // pressed a moment ago: don't press again while it opens
	}
	if err := h.SendKeys(ctx, pane, "shift+left"); err != nil {
		return res.Text, err
	}
	for until := time.Now().Add(unfoldWait); time.Now().Before(until); {
		if err := sleepCtx(ctx, unfoldPoll); err != nil {
			return res.Text, err
		}
		if r, err := h.Read(ctx, pane, "detection", "text", 0); err == nil && !codexQueuedAsk(r.Text) {
			return r.Text, nil
		}
	}
	return res.Text, nil
}

const (
	unfoldEvery = 3 * time.Second
	unfoldWait  = 2 * time.Second
	unfoldPoll  = 150 * time.Millisecond
)

// Claude repaints this warning while the approval is open. It can wrap
// between words, so accept a line break at each space but never a blank line.
var claudeApprovalCountdown = regexp.MustCompile(strings.ReplaceAll(
	`(?m)^([\t\x20]*⚠\x{FE0F}? Claude Code will automatically block this request in )(?:[0-9]+:[0-9]{2}|about [0-9]+ (?:minute|second)s?)(, to avoid holding up an unattended session[\t\x20]*)$`,
	" ", `(?:[ \t]+|[ \t]*\n[ \t]*)`,
))

var queuedQuestionRe = regexp.MustCompile(`^\?\s+\d+\s+questions?$`)

// codexQueuedAsk reports a question count followed by "⇧← to answer"
// or the Linux hint "shift+← to answer".
func codexQueuedAsk(screen string) bool {
	prev := ""
	for _, l := range strings.Split(screen, "\n") {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if (t == "⇧← to answer" || t == "shift+← to answer") && queuedQuestionRe.MatchString(prev) {
			return true
		}
		prev = t
	}
	return false
}

func screenAsks(screen string) bool {
	_, ok := visibleApproval(screen)
	return ok
}

// visibleApproval reports a live dialog at the bottom of the screen. An idle prompt
// ("❯ Try …") over a status line is not one, and nor is a list or dialog the
// agent printed in its reply, which has the input box below it:
//   - an empty prompt or the input box's footer under the menu rules it out;
//   - numbered options need a key hint ("Enter to confirm · Esc to cancel")
//     or exactly one selection cursor ("❯ 1. Yes");
//   - unnumbered options need both.
func visibleApproval(screen string) (Approval, bool) {
	a := parseApproval(screen)
	if len(a.Choices) < 2 || a.idleBelow || a.after > maxBelowMenu {
		return a, false
	}
	if a.Choices[0].Text == "" {
		return a, a.Hint != "" && a.cursors == 1
	}
	return a, a.Hint != "" || a.cursors == 1
}

// maxBelowMenu: a live dialog has at most a footer or status line or two
// under its options (agy: "auto · Gemini 4 Carbon · high").
const maxBelowMenu = 4

// Antigravity's multi-select Enter submits the boxes already checked, even
// when the cursor rests on an unchecked choice.
func agyCheckboxChoice(c *Choice) {
	if label, ok := strings.CutPrefix(c.Label, "[ ] "); ok {
		c.Label = label
		c.Keys[len(c.Keys)-1] = "space"
		c.Keys = append(c.Keys, "enter")
	} else {
		c.Label = strings.TrimPrefix(c.Label, "[x] ")
	}
}
