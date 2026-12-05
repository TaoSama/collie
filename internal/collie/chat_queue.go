package collie

import (
	"slices"
	"strings"
)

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

// Antigravity displays queue previews immediately above the active composer.
// Scope the rows to that composer so a similar line in scrollback is ignored.
func agyQueuePreview(screen string) []string {
	const footer = "Press up to edit queued messages"
	const shortcut = " (alt+m to send immediately)"
	lines := strings.Split(screen, "\n")
	hasQueue := false
	prompt := len(lines) - 1
	for ; prompt >= 1; prompt-- {
		line := strings.TrimSpace(lines[prompt])
		hasQueue = hasQueue || strings.HasPrefix(line, footer)
		if (line == ">" || strings.HasPrefix(line, "> ")) && strings.HasPrefix(strings.TrimSpace(lines[prompt-1]), "────────────") {
			break
		}
	}
	if !hasQueue {
		return nil
	}
	var queue []string
	for i := prompt - 2; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		// Only this status can follow the queue before the composer.
		status, marked := strings.CutPrefix(line, "⎿")
		if i == prompt-2 && marked && strings.TrimSpace(status) == "Sending to agent..." {
			continue
		}
		text, ok := strings.CutPrefix(line, "▸ ")
		if !ok {
			break
		}
		if text = visibleQueuedText(strings.TrimSuffix(text, shortcut)); text != "" {
			queue = append(queue, text)
		}
	}
	slices.Reverse(queue)
	return queue
}
