package collie

import (
	"regexp"
	"slices"
	"strings"
)

var queuedOtherEventRe = regexp.MustCompile(`#t\d+\s*·\s*`)

type claudeQueueItem struct {
	id, text string
}

func (t *transcript) updateClaudeQueue(op, id, text string) {
	switch op {
	case "enqueue":
		t.claudeQueue = append(t.claudeQueue, claudeQueueItem{id: id, text: text})
	case "dequeue":
		if len(t.claudeQueue) != 0 {
			t.claudeQueue = slices.Delete(t.claudeQueue, 0, 1)
		}
	case "popAll":
		t.claudeQueue = nil
	case "remove":
		i := -1
		if id != "" {
			i = slices.IndexFunc(t.claudeQueue, func(item claudeQueueItem) bool { return item.id == id })
		}
		if i < 0 && text != "" {
			i = slices.IndexFunc(t.claudeQueue, func(item claudeQueueItem) bool {
				return (id == "" || item.id == "") && item.text == text
			})
		}
		if i >= 0 {
			t.claudeQueue = slices.Delete(t.claudeQueue, i, i+1)
		}
	}
}

func (t *transcript) claudeQueuePreview() []string {
	var queue []string
	for _, item := range t.claudeQueue {
		if text := visibleQueuedText(item.text); text != "" {
			queue = append(queue, text)
		}
	}
	return queue
}

func visibleQueuedText(text string) string {
	if isWBAskPrompt(text) {
		return ""
	}
	if body, ok := collieBody(text); ok {
		text = body
	}
	if noise(text) {
		return ""
	}
	return strings.TrimSpace(text)
}

// Antigravity displays queue previews immediately above or below the active
// composer. Scope the rows to that composer so scrollback lines are ignored.
func agyQueuePreview(screen string) []string {
	raw := agyQueuedRaw(screen)
	if len(raw) == 0 {
		return nil
	}
	var queue []string
	for _, text := range raw {
		if text = visibleQueuedText(text); text != "" {
			queue = append(queue, text)
		}
	}
	return queue
}

const (
	agyQueueFooter   = "press up to edit queued messages"
	agyQueueShortcut = " (alt+m to send immediately)"
)

func isComposerTopRule(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	if strings.HasPrefix(t, "╭") {
		return true
	}
	return len([]rune(t)) >= 4 && strings.Trim(t, "─━") == ""
}

// composerBounds locates the active composer's top rule (or prompt line),
// prompt line, and closing rule (or len(lines) when unclosed).
func composerBounds(lines []string, kind string) (top, box, bottom int, ok bool) {
	box = -1
	for i := len(lines) - 1; i >= 0; i-- {
		if isPromptLine(lines[i]) {
			box = i
			break
		}
	}
	if box < 0 {
		return -1, -1, -1, false
	}
	if externalKinds[kind] == "claude" {
		if ct, cb, ruled := claudePromptRules(lines); ruled && ct < box && box < cb &&
			isPromptLine(lines[ct+1]) && strings.HasPrefix(strings.TrimSpace(lines[ct+1]), "❯") {
			return ct, ct + 1, cb, true
		}
	}
	top = box
	if box > 0 && isComposerTopRule(lines[box-1]) {
		top = box - 1
	}
	bottom = len(lines)
	for i := box + 1; i < len(lines); i++ {
		if isComposerBottomRule(lines[i]) {
			bottom = i
			break
		}
	}
	return top, box, bottom, true
}

func isAgySendingLine(line string) bool {
	status, marked := strings.CutPrefix(strings.TrimSpace(line), "⎿")
	return marked && strings.TrimSpace(status) == "Sending to agent..."
}

func stripAgyQueueShortcut(text string) (string, bool) {
	low := strings.ToLower(text)
	if strings.HasSuffix(low, agyQueueShortcut) {
		return strings.TrimSpace(text[:len(text)-len(agyQueueShortcut)]), true
	}
	return strings.TrimSpace(text), false
}

// agyQueuedRaw extracts raw queued message previews immediately above or below
// the active Antigravity composer, preserving order.
func agyQueuedRaw(screen string) []string {
	lines := strings.Split(screen, "\n")
	top, box, bottom, ok := composerBounds(lines, "agy")
	if !ok {
		return nil
	}
	belowStart := bottom + 1
	if bottom == len(lines) {
		belowStart = box + 1
	}
	hasFooter := false
	for i := belowStart; i < len(lines); i++ {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lines[i])), agyQueueFooter) {
			hasFooter = true
			break
		}
	}

	var above []string
	aboveShortcut := false
	if top > 0 && isComposerTopRule(lines[top]) {
		for i := top - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if i == top-1 && isAgySendingLine(line) {
				continue
			}
			text, prefixed := strings.CutPrefix(line, "▸ ")
			if !prefixed {
				break
			}
			cleaned, hasShort := stripAgyQueueShortcut(text)
			aboveShortcut = aboveShortcut || hasShort
			if cleaned != "" {
				above = append(above, cleaned)
			}
		}
		slices.Reverse(above)
	}
	if !hasFooter && !aboveShortcut {
		above = nil
	}

	var below []string
	belowShortcut := false
	for i := belowStart; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			if len(below) == 0 {
				continue
			}
			break
		}
		if len(below) == 0 && isAgySendingLine(line) {
			continue
		}
		text, prefixed := strings.CutPrefix(line, "▸ ")
		if !prefixed {
			break
		}
		cleaned, hasShort := stripAgyQueueShortcut(text)
		belowShortcut = belowShortcut || hasShort
		if cleaned != "" {
			below = append(below, cleaned)
		}
	}
	if !hasFooter && !belowShortcut {
		below = nil
	}
	if len(above) > 0 && len(below) > 0 {
		return append(above, below...)
	}
	if len(below) > 0 {
		return below
	}
	return above
}

func claudeQueueFooterLine(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	return strings.Contains(low, "edit queued") ||
		strings.Contains(low, "queued message") ||
		strings.Contains(low, "ctrl+x ctrl+s")
}

func stripQueuedItemPrefix(line string) (string, bool) {
	for _, p := range []string{"▸ ", "↳ ", "❯ ", "> ", "› "} {
		if rest, ok := strings.CutPrefix(line, p); ok {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

func trimQueuedSuffix(text string) (string, bool) {
	t := strings.TrimSpace(text)
	low := strings.ToLower(t)
	for _, suf := range []string{" (queued)", " [queued]", " · queued"} {
		if strings.HasSuffix(low, suf) {
			return strings.TrimSpace(t[:len(t)-len(suf)]), true
		}
	}
	if cleaned, ok := stripAgyQueueShortcut(t); ok {
		return cleaned, true
	}
	return t, false
}

// claudeQueuedRaw extracts queued prompt previews adjacent to the active Claude
// Code composer when a queue hint/marker is present.
func claudeQueuedRaw(screen string) []string {
	lines := strings.Split(screen, "\n")
	top, box, bottom, ok := composerBounds(lines, "claude")
	if !ok {
		return nil
	}
	belowStart := bottom + 1
	if bottom == len(lines) {
		belowStart = box + 1
	}
	hasFooter := false
	for i := belowStart; i < len(lines); i++ {
		if claudeQueueFooterLine(lines[i]) {
			hasFooter = true
			break
		}
	}

	var above []string
	sawMarker := false
	blanks := 0
	for i := top - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			if len(above) == 0 && blanks == 0 {
				blanks++
				continue
			}
			break
		}
		if claudeQueueFooterLine(line) {
			sawMarker = true
			continue
		}
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "queued") && (strings.HasSuffix(low, ":") || strings.Contains(low, "message") || strings.Contains(low, "(")) {
			sawMarker = true
			break
		}
		rest, prefixed := stripQueuedItemPrefix(line)
		if !prefixed {
			break
		}
		cleaned, marked := trimQueuedSuffix(rest)
		sawMarker = sawMarker || marked
		if cleaned != "" {
			above = append(above, cleaned)
		}
	}
	slices.Reverse(above)
	if !hasFooter && !sawMarker {
		above = nil
	}

	var below []string
	belowMarker := false
	for i := belowStart; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			if len(below) == 0 {
				continue
			}
			break
		}
		if claudeQueueFooterLine(line) {
			break
		}
		var rest string
		var prefixed bool
		for _, p := range []string{"▸ ", "↳ "} {
			if r, ok := strings.CutPrefix(line, p); ok {
				rest, prefixed = strings.TrimSpace(r), true
				break
			}
		}
		if !prefixed {
			break
		}
		cleaned, marked := trimQueuedSuffix(rest)
		belowMarker = belowMarker || marked
		if cleaned != "" {
			below = append(below, cleaned)
		}
	}
	if !hasFooter && !belowMarker {
		below = nil
	}
	if len(above) > 0 && len(below) > 0 {
		return append(above, below...)
	}
	if len(below) > 0 {
		return below
	}
	return above
}

func isCodexQueueEditHint(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	return strings.Contains(low, "edit queued") ||
		strings.Contains(low, "tab to queue") ||
		((strings.Contains(low, "alt") || strings.Contains(low, "⌥") || strings.Contains(low, "↑")) && strings.Contains(low, "edit"))
}

func isCodexQueueHeader(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	return strings.Contains(low, "queued follow-up") ||
		strings.Contains(low, "messages to be submitted after") ||
		strings.HasPrefix(low, "• queued") ||
		strings.HasPrefix(low, "queued:")
}

// queueSendKeys returns the native key sequence to flush a queued message
// immediately for the given agent kind. Codex treats mid-turn Enter as steering
// and injects the queued prompt after the active tool call completes; Esc would
// cancel the running tool, so Codex needs no extra key.
func queueSendKeys(kind string) []string {
	switch externalKinds[kind] {
	case "agy":
		return []string{"alt+m"}
	case "claude":
		return []string{"ctrl+x", "ctrl+s"}
	default:
		return nil
	}
}

// codexQueuedRaw extracts queued user prompt previews immediately above the
// active Codex composer (e.g. "↳ <text>" with "alt + ↑ edit" or under
// "• Queued follow-up inputs"), ignoring queued approval questions.
func codexQueuedRaw(screen string) []string {
	lines := strings.Split(screen, "\n")
	top, _, _, ok := composerBounds(lines, "codex")
	if !ok {
		return nil
	}
	var items []string
	sawHint := false
	sawArrow := false
	blanks := 0
	for i := top - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			if len(items) == 0 && blanks == 0 {
				blanks++
				continue
			}
			break
		}
		if isCodexQueueEditHint(line) {
			sawHint = true
			continue
		}
		if line == "⇧← to answer" || line == "shift+← to answer" || queuedQuestionRe.MatchString(line) {
			continue
		}
		if isCodexQueueHeader(line) {
			sawHint = true
			break
		}
		if rest, ok := strings.CutPrefix(line, "↳ "); ok {
			sawArrow = true
			if cleaned, _ := trimQueuedSuffix(rest); cleaned != "" {
				items = append(items, cleaned)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, "▸ "); ok {
			if cleaned, marked := trimQueuedSuffix(rest); cleaned != "" {
				sawHint = sawHint || marked
				items = append(items, cleaned)
			}
			continue
		}
		// Plain indented previews under "• Queued follow-up inputs" (only accepted if sawHint is set).
		if strings.HasPrefix(lines[i], "  ") && !strings.HasPrefix(line, "• ") && !strings.HasPrefix(line, "◦ ") {
			if cleaned, _ := trimQueuedSuffix(line); cleaned != "" {
				items = append(items, cleaned)
				continue
			}
		}
		break
	}
	slices.Reverse(items)
	if len(items) == 0 {
		return nil
	}
	if sawHint {
		return items
	}
	if sawArrow {
		// Accept "↳ " lines above the composer when a live working line is nearby.
		for i, seen := top-1, 0; i >= 0 && seen < 8; i-- {
			l := strings.TrimSpace(lines[i])
			if l == "" {
				continue
			}
			seen++
			if strings.Contains(strings.ToLower(l), "esc to interrupt") {
				return items
			}
		}
	}
	return nil
}

func screenQueuedRaw(kind, screen string) []string {
	switch externalKinds[kind] {
	case "agy":
		return agyQueuedRaw(screen)
	case "claude":
		return claudeQueuedRaw(screen)
	case "codex":
		return codexQueuedRaw(screen)
	default:
		return nil
	}
}

// queuedPromptCount counts only queue previews that can be attributed to probe.
// Truncated anonymous "[collie] ..." previews never match a specific event ID.
func queuedPromptCount(items []string, probe string) int {
	if len(items) == 0 || probe == "" {
		return 0
	}
	isEvent := strings.HasPrefix(probe, "#t") && strings.HasSuffix(probe, " · ")
	count := 0
	for _, raw := range items {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if strings.Contains(item, probe) {
			count++
			continue
		}
		if isEvent {
			continue
		}
		if queuedOtherEventRe.MatchString(item) {
			continue
		}
		trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(item, "..."), "…"))
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, probe) {
			count++
			continue
		}
		minRunes := min(len([]rune(probe)), 6)
		if len([]rune(trimmed)) >= minRunes && strings.HasPrefix(probe, trimmed) {
			count++
		}
	}
	return count
}
