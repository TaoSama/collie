package collie

import (
	"regexp"
	"strings"
)

// Keep these tied to the CLI diagnostic. A task may discuss the same error.
const sendErrorPat = `^⚠\s+Send Message Error$`
const startConversationErrorPat = `^(?:Failed to start a conversation(?::.*)?|backend returned an empty conversation id)$`

var sendErrorHeading = regexp.MustCompile(`(?i)` + sendErrorPat)
var startConversationError = regexp.MustCompile(`(?i)` + startConversationErrorPat)

// sendError counts warning blocks and returns the one at the end of the
// current turn. A newer prompt or assistant message supersedes old output.
func sendError(screen string) (count int, message string, rejected bool) {
	const tailLines = 12
	left := 0
	for _, raw := range strings.Split(screen, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || emptyBoxRe.MatchString(line) {
			continue
		}
		left--
		switch {
		case sendErrorHeading.MatchString(strings.TrimRight(raw, " \t")):
			count++
			message, rejected, left = strings.TrimSpace(strings.TrimPrefix(line, "⚠")), false, tailLines
		case strings.HasPrefix(line, "⎿") && message != "" && left == tailLines-1:
			detail := strings.TrimSpace(strings.TrimPrefix(line, "⎿"))
			message += ": " + detail
			rejected = startConversationError.MatchString(detail)
		case isPromptLine(raw), strings.HasPrefix(line, workerResumeMark), strings.HasPrefix(line, routerRetryMark),
			strings.HasPrefix(line, "⏺"), strings.HasPrefix(line, "●"), strings.HasPrefix(line, "•"):
			message, rejected = "", false
		}
	}
	if left <= 0 {
		return count, "", false
	}
	return count, message, rejected
}
