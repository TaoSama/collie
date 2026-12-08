package collie

import "strings"

// agentStopLine scans a worker's terminal output after the last carry-on mark
// for an explicit CLI stop diagnostic, skipping indented tool output and
// non-fatal CLI warnings.
func agentStopLine(screen, summary string) string {
	if _, msg, _, _ := sendError(screen); msg != "" {
		return msg
	}
	lines := strings.Split(screen, "\n")
	start := 0
	for i, l := range lines {
		if strings.Contains(l, workerResumeMark) {
			start = i + 1 // what is above was handled when Collie said to carry on
		}
	}
	type candidate struct {
		idx int
		msg string
	}
	var cands []candidate
	inTool, nonEmpty := false, 0
	for i := start; i < len(lines); i++ {
		raw := strings.TrimRight(lines[i], " \t\r")
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		nonEmpty++
		topLevel := raw == line
		if topLevel {
			if routerToolStart.MatchString(line) {
				inTool = true
				cands = nil
				continue
			}
			inTool = false
			if routerWarnRe.MatchString(line) && !isExplicitStopLine(line) {
				for i+1 < len(lines) {
					next := strings.TrimSpace(lines[i+1])
					if next == "" || !isWarnContinuation(next) || isExplicitStopLine(next) {
						break
					}
					i++
					nonEmpty++
				}
				continue
			}
		} else if inTool || !isClaudeIndentedStop(raw, line) {
			inTool = true
			continue
		}
		if !isWorkerStopLine(raw, line) {
			if topLevel && isAssistantOutputLine(line) {
				cands = nil // newer assistant output supersedes an earlier stop
			}
			continue
		}
		full := line
		if topLevel && isTopLevelAPIStop(line) {
			for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "  ") {
				detail := strings.TrimSpace(lines[i+1])
				if detail == "" || isWarnContinuation(detail) || strings.HasPrefix(detail, "─") || strings.HasPrefix(detail, "╭") {
					break
				}
				full += " " + detail
				i++
				nonEmpty++
			}
		}
		trimmed := strings.Trim(full, "⎿⏺●•✗✘⚠■│∷ ")
		if trimmed == "" || strings.Contains(summary, trimmed) {
			if topLevel && isAssistantOutputLine(line) {
				cands = nil
			}
			continue
		}
		cands = append(cands, candidate{idx: nonEmpty, msg: trimmed})
	}
	cutoff := nonEmpty - 12
	for _, c := range cands {
		if c.idx > cutoff {
			return c.msg
		}
	}
	return ""
}

func isClaudeIndentedStop(raw, line string) bool {
	return strings.HasPrefix(line, "⎿") && (raw == "  "+line || raw == " "+line)
}

func isAssistantOutputLine(line string) bool {
	return strings.HasPrefix(line, "⏺") || strings.HasPrefix(line, "●") || strings.HasPrefix(line, "•")
}

func isTopLevelAPIStop(line string) bool {
	body := strings.TrimSpace(strings.TrimLeft(line, "■⚠⎿●⏺∷"))
	return strings.HasPrefix(strings.ToLower(body), "api error:")
}

// isWorkerStopLine reports whether a terminal tail line is a provider stop
// diagnostic. Indented lines are rejected unless they are standalone Claude
// "  ⎿" error lines, and explicit CLI error markers (■, ∷, non-warning ⚠)
// only apply on unindented top-level lines.
func isWorkerStopLine(raw, line string) bool {
	if raw != line && !isClaudeIndentedStop(raw, line) {
		return false
	}
	if strings.HasPrefix(line, "⚠") && routerWarnRe.MatchString(line) && !isExplicitStopLine(line) {
		return false
	}
	if workerStopRe.MatchString(line) {
		return true
	}
	if raw != line {
		return false
	}
	for _, p := range []string{"■", "∷", "⚠"} {
		if strings.HasPrefix(line, p) {
			body := strings.TrimSpace(strings.TrimLeft(line, "■∷⚠ "))
			_, hasHTTP := extractExplicitHTTPStatus(body)
			return hasHTTP || isRegionRestrictedError(body) || routerPermanentErrRe.MatchString(body)
		}
	}
	return false
}
