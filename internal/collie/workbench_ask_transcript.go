package collie

import (
	"strconv"
	"strings"
)

const wbAskPromptIntro = "Private Workbench question. Send each answer with `collie reply --re "

// Match the delivery envelope before the indented question and module data.
func isWBAskPrompt(text string) bool {
	const event = "[collie] 1 new event\n\n#"
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[collie] Session start.") {
		_, rest, ok := strings.Cut(text, "\n"+event)
		if !ok {
			return false
		}
		text = event + rest
	}
	header, ok := strings.CutPrefix(text, event)
	if !ok {
		return false
	}
	line, body, _ := strings.Cut(header, "\n")
	id, _, private := strings.Cut(line, " · "+wbAskSource+" · ")
	n := idNum(id)
	if !private || n <= 0 || id != "t"+strconv.FormatInt(n, 10) {
		return false
	}
	reply, ok := strings.CutPrefix(body, wbAskPromptIntro+wbAskReplyPrefix)
	ref, _, closed := strings.Cut(reply, "` and its text on stdin.")
	if !ok || !closed || len(ref) < 26 {
		return false
	}
	return strings.IndexFunc(ref, func(c rune) bool {
		return (c < 'A' || c > 'Z') && (c < '2' || c > '7')
	}) == -1
}

func (s *Server) privateWorkbenchPane(id string) bool {
	if s.sup == nil {
		return false
	}
	s.sup.mu.Lock()
	defer s.sup.mu.Unlock()
	return s.sup.privateAskPane == id
}

func (s *Server) isWorkbenchRouterDir(cwd string) bool {
	if cwd == "" {
		return false
	}
	if s.node {
		return cwd == nodeRouterDir()
	}
	return s.sup != nil && cwd == s.sup.routerDir()
}

// Tool calls and results belong to the preceding user message. A truncated
// transcript can begin mid-turn, so wait for the first known user boundary.
func withoutWBAskTurns(messages []*Message, partial bool) []*Message {
	private := partial
	var visible []*Message
	for _, m := range messages {
		if m.Kind == "user" {
			private = isWBAskPrompt(m.Text)
		}
		if !private {
			visible = append(visible, m)
		}
	}
	return visible
}
