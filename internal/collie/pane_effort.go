package collie

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	claudeEffortCommand  = "/effort"
	claudeEffortHint     = "←/→ to adjust · Enter to confirm · s for this session only · Esc to cancel"
	claudeEffortSaveHint = "←/→ to adjust · s to use this session only · Enter to save · Esc to cancel"
	claudeEffortWait     = 3 * time.Second
)

var (
	claudeEffortTrack  = regexp.MustCompile(`^( *─*▲─*)(?: +Ultracode +(?:off|on))?$`)
	claudeEffortLevels = regexp.MustCompile(`\S+`)
	claudeEffortSaved  = regexp.MustCompile(`^Set effort level to ([a-z]+) \(this session only\)(?::|$)`)
	claudeEffortLocked = regexp.MustCompile(`^CLAUDE_CODE_EFFORT_LEVEL=([a-z]+) overrides this session`)
)

func claudeEffortError(message string) error {
	return &HerdrError{Code: "claude_effort", Message: message}
}

// The terminal can wrap the footer, so a picker we cannot automate can
// still be recognized as a picker rather than an approval.
func claudeEffortDialog(screen string) bool {
	if !strings.Contains(screen, "\n  Effort\n") {
		return false
	}
	footer := strings.Join(strings.Fields(screen), " ")
	return strings.HasSuffix(footer, claudeEffortHint) || strings.HasSuffix(footer, claudeEffortSaveHint)
}

// claudeEffortPicker reads the slider at the bottom of the visible screen.
// The selected level is the label whose center is nearest the marker.
func claudeEffortPicker(screen string) (levels []string, selected int) {
	lines := strings.Split(screen, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	n := len(lines)
	if n < 5 || strings.TrimSpace(lines[n-5]) != "Effort" {
		return nil, -1
	}
	switch strings.TrimSpace(lines[n-1]) {
	case claudeEffortHint, claudeEffortSaveHint:
	default:
		return nil, -1
	}
	track := claudeEffortTrack.FindStringSubmatch(strings.TrimRight(lines[n-3], " \r"))
	if track == nil {
		return nil, -1
	}
	marker := utf8.RuneCountInString(strings.SplitN(track[1], "▲", 2)[0])
	closest := utf8.RuneCountInString(track[1])
	for _, pos := range claudeEffortLevels.FindAllStringIndex(lines[n-2], -1) {
		level := lines[n-2][pos[0]:pos[1]]
		if level == "Tab" {
			break
		}
		if !slices.Contains(allEfforts, level) || slices.Contains(levels, level) {
			return nil, -1
		}
		center := (pos[0] + pos[1] - 1) / 2
		distance := max(center-marker, marker-center)
		if distance < closest {
			selected, closest = len(levels), distance
		}
		levels = append(levels, level)
	}
	if len(levels) < 2 {
		return nil, -1
	}
	return levels, selected
}

func claudeEffortPrompt(screen string) (above, input string, ok bool) {
	lines := strings.Split(screen, "\n")
	last := -1
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.Trim(line, "─") != "" {
			continue
		}
		if last == -1 {
			last = i
			continue
		}
		input = strings.TrimSpace(strings.Join(lines[i+1:last], "\n"))
		return strings.Join(lines[:i], "\n"), input, strings.HasPrefix(input, "❯")
	}
	return "", "", false
}

// claudeEffortReceipt only accepts a reply to the latest /effort shown just
// above an empty input box. Receipts in earlier scrollback cannot confirm it.
func claudeEffortReceipt(screen string) (string, error) {
	above, input, ok := claudeEffortPrompt(screen)
	if !ok || input != "❯" {
		return "", nil
	}
	command := "\n❯ " + claudeEffortCommand + "\n"
	above = "\n" + above
	i := strings.LastIndex(above, command)
	if i < 0 {
		return "", nil
	}
	reply := above[i+len(command):]
	reply = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(reply), "⎿"))
	if m := claudeEffortLocked.FindStringSubmatch(reply); m != nil {
		return "", claudeEffortError("CLAUDE_CODE_EFFORT_LEVEL 锁定了这个会话的思考强度（" + m[1] + "）")
	}
	if m := claudeEffortSaved.FindStringSubmatch(reply); m != nil && slices.Contains(allEfforts, m[1]) {
		return m[1], nil
	}
	return "", nil
}

func (h *Herdr) waitEffortScreen(ctx context.Context, pane, timeoutMessage string, match func(string) bool) error {
	for until := time.Now().Add(claudeEffortWait); ; {
		screen, err := h.Read(ctx, pane, "visible", "text", 0)
		if err != nil {
			return err
		}
		if match(screen.Text) {
			return nil
		}
		if time.Now().After(until) {
			return claudeEffortError(timeoutMessage)
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

func (h *Herdr) switchClaudeEffort(ctx context.Context, pane, effort string) (string, error) {
	var found struct {
		Agent Agent `json:"agent"`
	}
	if err := h.Call(ctx, "agent.get", map[string]any{"target": pane}, &found); err != nil {
		return "", err
	}
	if deref(found.Agent.Agent) != "claude" {
		return "", claudeEffortError("只有 herdr 托管的 Claude Code 会话可以切换思考强度")
	}
	switch found.Agent.AgentStatus {
	case "idle", "done":
	case "blocked":
		return "", claudeEffortError("Claude 正在等你确认，请先处理终端里的问题")
	default:
		return "", claudeEffortError("Claude 还没有空闲，请等这轮结束再换思考强度")
	}
	before, err := h.Read(ctx, pane, "visible", "text", 0)
	if err != nil {
		return "", err
	}
	if screenAsks(before.Text) {
		return "", claudeEffortError("Claude 正在等你确认，请先处理终端里的问题")
	}
	_, input, ok := claudeEffortPrompt(before.Text)
	if !ok {
		return "", claudeEffortError("没认出 Claude 的空闲输入框，请查看会话终端")
	}
	if input != "❯" {
		return "", claudeEffortError("Claude 终端有输入草稿，请先发送或清空")
	}
	// Read the picker ourselves. Prompt's normal retry can press Enter,
	// which would save the default if a picker did open.
	if err := h.submit(ctx, pane, pane, claudeEffortCommand); err != nil {
		return "", err
	}
	var levels []string
	var selected int
	if err := h.waitEffortScreen(ctx, pane, "没认出 Claude 的会话专用思考强度选择器，请查看会话终端", func(screen string) bool {
		levels, selected = claudeEffortPicker(screen)
		return selected >= 0
	}); err != nil {
		return "", err
	}
	target := slices.Index(levels, effort)
	if target < 0 {
		if err := h.SendKeys(ctx, pane, "escape"); err != nil {
			return "", err
		}
		return "", claudeEffortError("Claude 当前模型不提供这个思考强度（" + effort + "）")
	}
	if target != selected {
		key := "right"
		if target < selected {
			key = "left"
		}
		keys := make([]string, max(target-selected, selected-target))
		for i := range keys {
			keys[i] = key
		}
		if err := h.SendKeys(ctx, pane, keys...); err != nil {
			return "", err
		}
		if err := h.waitEffortScreen(ctx, pane, "未能确认 Claude 选择了这个档位，请查看会话终端", func(screen string) bool {
			now, selected := claudeEffortPicker(screen)
			return selected == target && slices.Equal(now, levels)
		}); err != nil {
			return "", err
		}
	}
	// The picker's only session-scoped commit key is s.
	if err := h.SendKeys(ctx, pane, "s"); err != nil {
		return "", err
	}
	var actual string
	var refused error
	if err := h.waitEffortScreen(ctx, pane, "未读到 Claude 的思考强度生效回执，请查看会话终端", func(screen string) bool {
		actual, refused = claudeEffortReceipt(screen)
		return actual != "" || refused != nil
	}); err != nil {
		return "", err
	}
	return actual, refused
}
