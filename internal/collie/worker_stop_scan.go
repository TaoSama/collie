package collie

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Antigravity activity summaries can quote error text from the commands they
// ran or the work they inspected. The summary itself is not a stop diagnostic.
var agyActivityStart = regexp.MustCompile(`^[●○] (?:Ran|Explored|Edited|Called|Thought)\b`)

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
	inTool, sawToolBody, afterBlank, nonEmpty := false, false, false, 0
	for i := start; i < len(lines); i++ {
		raw := strings.TrimRight(lines[i], " \t\r")
		line := strings.TrimSpace(raw)
		if line == "" {
			afterBlank = true
			continue
		}
		nonEmpty++
		topLevel := raw == line
		if topLevel {
			afterBlank = false
			if routerToolStart.MatchString(line) || agyActivityStart.MatchString(line) {
				inTool, sawToolBody = true, false
				cands = nil
				continue
			}
			inTool, sawToolBody = false, false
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
		} else {
			if inTool && afterBlank && sawToolBody && isClaudeIndentedStop(raw, line) {
				inTool, sawToolBody = false, false
			}
			afterBlank = false
			if inTool || !isClaudeIndentedStop(raw, line) {
				inTool, sawToolBody = true, true
				continue
			}
		}
		if !isWorkerStopLine(raw, line) {
			if topLevel && isAssistantOutputLine(line) {
				cands = nil // newer assistant output supersedes an earlier stop
			}
			continue
		}
		head := strings.Trim(line, "⎿⏺●•✗✘⚠■│∷ ")
		if head == "" {
			continue
		}
		headKind := classifyStop(head)
		full := head
		if headKind.retryable() && canJoinDiagContinuation(raw, line) {
			parentCode, _ := extractExplicitHTTPStatus(head)
			bareCode := head == "401" || head == "403" || head == "429"
			for i+1 < len(lines) {
				if headKind == stopQuota {
					cand, consumed, ok := matchQuotaContinuation(lines, i+1, full, headKind, parentCode, bareCode)
					if !ok {
						break
					}
					full, bareCode = cand, false
					i += consumed
					nonEmpty += consumed
					continue
				}
				detail, indent, ok := diagContinuationLine(lines[i+1], headKind, parentCode)
				if !ok || indent >= 4 {
					break
				}
				cand := joinDiag(full, detail, bareCode)
				if classifyStop(cand) != headKind {
					break
				}
				full, bareCode = cand, false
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

func canJoinDiagContinuation(raw, line string) bool {
	if raw != line {
		return isClaudeIndentedStop(raw, line)
	}
	body := strings.TrimSpace(strings.TrimLeft(line, "■⚠⎿●⏺∷"))
	if strings.HasPrefix(strings.ToLower(body), "api error:") {
		return true
	}
	return strings.HasPrefix(line, "■") || strings.HasPrefix(line, "∷") || strings.HasPrefix(line, "⚠") || strings.HasPrefix(line, "⎿")
}

func joinDiag(full, detail string, bareCode bool) string {
	if bareCode {
		return full + " · " + detail
	}
	return full + " " + detail
}

func diagContinuationLine(nextRaw string, headKind agentStop, parentCode int) (string, int, bool) {
	next := strings.TrimRight(nextRaw, " \t\r")
	detail := strings.TrimSpace(next)
	indent := len(next) - len(strings.TrimLeft(next, " "))
	if detail == "" || indent < 2 || indent != len(next)-len(detail) || isWarnContinuation(detail) || routerToolStart.MatchString(detail) {
		return "", 0, false
	}
	for _, p := range []string{"■", "∷", "⚠", "⎿", "⏺", "●", "•", "✗", "✘", "✻", "✶", "─", "╭", "╮", "╯", "❯", "›", ">", "? ", "← "} {
		if strings.HasPrefix(detail, p) {
			return "", 0, false
		}
	}
	lower := strings.ToLower(detail)
	if strings.HasPrefix(lower, "api error:") || strings.HasPrefix(lower, "error:") || strings.HasPrefix(lower, "send message error") {
		return "", 0, false
	}
	code, hasHTTP := extractExplicitHTTPStatus(detail)
	if hasHTTP && (headKind == stopQuota || (parentCode != 0 && code != parentCode)) {
		return "", 0, false
	}
	return detail, indent, true
}

func hasExplicitResetClause(s string) bool {
	if resetUnixRe.MatchString(s) || resetRelativeDuration(s) > 0 {
		return true
	}
	m := resetAtRe.FindStringSubmatch(s)
	return m != nil && resetClockRe.MatchString(m[1])
}

func validResetAfterPrefix(prefix, rest string) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(prefix)), "try again in") {
		return resetDurSuffixRe.MatchString(rest)
	}
	if !resetAtValueFullRe.MatchString(rest) {
		return false
	}
	_, ok := parseResetAt("resets "+rest, time.Time{}, time.Unix(0, 0).UTC(), 0)
	return ok
}

func isAnchoredResetClause(s string) bool {
	if resetUnixRe.MatchString(s) || resetParenInRe.MatchString(s) {
		return true
	}
	if m := resetClauseSplitRe.FindStringSubmatch(s); m != nil {
		prefix := m[1]
		if prefix == "" {
			prefix = m[2]
		}
		return validResetAfterPrefix(prefix, m[3])
	}
	return false
}

func canOpenQuotaContinuation(full, acc string) bool {
	if !hasExplicitResetClause(full) && resetPrefixOnlyRe.MatchString(acc) {
		return true
	}
	if resetRelativeDuration(full) != 0 || !resetOpenParenTailRe.MatchString(acc) {
		return false
	}
	before := strings.TrimSpace(resetOpenParenTailRe.ReplaceAllString(acc, ""))
	return before == "" || completesQuotaReset(full, before)
}

func matchQuotaContinuation(lines []string, start int, full string, headKind agentStop, parentCode int, bareCode bool) (string, int, bool) {
	d1, _, ok := diagContinuationLine(lines[start], headKind, parentCode)
	if !ok {
		return "", 0, false
	}
	if completesQuotaReset(full, d1) {
		if cand := joinDiag(full, d1, bareCode); classifyStop(cand) == headKind {
			return cand, 1, true
		}
		return "", 0, false
	}
	if !canOpenQuotaContinuation(full, d1) {
		return "", 0, false
	}
	acc := d1
	for consumed := 2; consumed <= 3 && start+consumed-1 < len(lines); consumed++ {
		next, _, ok := diagContinuationLine(lines[start+consumed-1], headKind, parentCode)
		if !ok {
			return "", 0, false
		}
		acc += " " + next
		if completesQuotaReset(full, acc) {
			if cand := joinDiag(full, acc, bareCode); classifyStop(cand) == headKind {
				return cand, consumed, true
			}
			return "", 0, false
		}
		if !canOpenQuotaContinuation(full, acc) {
			return "", 0, false
		}
	}
	return "", 0, false
}

func completesQuotaReset(full, detail string) bool {
	if !hasExplicitResetClause(full) {
		if isAnchoredResetClause(detail) {
			return true
		}
		if m := resetTailPrefixRe.FindStringSubmatch(full); m != nil {
			return validResetAfterPrefix(m[1], detail)
		}
		return false
	}
	if !resetZoneRe.MatchString(full) && resetZoneSuffixRe.MatchString(detail) {
		return true
	}
	if resetRelativeDuration(full) == 0 && (resetParenInRe.MatchString(detail) || (resetOpenParenTailRe.MatchString(full) && resetCloseParenRe.MatchString(detail))) {
		return true
	}
	return resetRelativeDuration(full) > 0 && resetDurSuffixRe.MatchString(detail) && resetRelativeDuration(full+" "+detail) > resetRelativeDuration(full)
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

const (
	resetZoneAtom    = `(?:[(（](?:[A-Za-z]+(?:/[A-Za-z_]+)+|UTC|GMT)[)）]|\b(?:UTC|GMT)\b)`
	resetDurListAtom = `(?:(?:and|,|\s)*\d+\s*(?:days?|hours?|hrs?|minutes?|mins?|seconds?|secs?|[dhms]))`
)

var (
	resetUnixRe           = regexp.MustCompile(`\|(\d{10})\b`)
	resetInRe             = regexp.MustCompile(`(?i)(?:try again in\s+(.+)|[(（]\s*in\s+(\d[^)）]*)[)）])`)
	resetDurRe            = regexp.MustCompile(`(?i)(\d+)\s*(days?|hours?|hrs?|minutes?|mins?|seconds?|secs?|[dhms])`)
	resetAtRe             = regexp.MustCompile(`(?i)(?:(?:resets?(?: at| on)?|try again at|continuing automatically at)\s+|可于\s*)(.+)`)
	resetClauseSplitRe    = regexp.MustCompile(`(?i)^(?:(resets?(?:\s+(?:at|on))?|try again (?:at|in)|continuing automatically at)\s*[:：]?\s+|(可于)\s*[:：]?\s*)(.+)$`)
	resetTailPrefixRe     = regexp.MustCompile(`(?i)(resets?(?:\s+(?:at|on))?|try again (?:at|in)|continuing automatically at|可于)\s*[:：]?$`)
	resetPrefixOnlyRe     = regexp.MustCompile(`(?i)^(?:resets?(?:\s+(?:at|on))?|try again (?:at|in)|continuing automatically at|可于)\s*[:：]?$`)
	resetAtValueFullRe    = regexp.MustCompile(`(?i)^(?:(?:(?:sun|mon|tue|wed|thu|fri|sat)[a-z]*\.?|(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+\d{1,2}(?:st|nd|rd|th)?(?:,?\s+\d{4})?|\d{1,2}(?:st|nd|rd|th)?\s+(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?(?:,?\s+\d{4})?)(?:,|\s+at|\s+on)?\s+)?(?:\d{1,2}(?::\d{2})?\s*(?:am|pm)\b|\d{1,2}:\d{2}\b)(?:\s*` + resetZoneAtom + `)?(?:\s*[(（]\s*in\s+` + resetDurListAtom + `+\s*[)）])?(?:\s*后重试)?[.。!?]?$`)
	resetZoneSuffixRe     = regexp.MustCompile(`(?i)^` + resetZoneAtom + `(?:\s*(?:后重试|[(（]\s*in\s+` + resetDurListAtom + `+\s*[)）]))?[.。!?]?$`)
	resetDurSuffixRe      = regexp.MustCompile(`(?i)^` + resetDurListAtom + `+[.。!?]?$`)
	resetParenInRe       = regexp.MustCompile(`(?i)^[(（]\s*in\s+` + resetDurListAtom + `+\s*[)）][.。!?]?$`)
	resetOpenParenTailRe = regexp.MustCompile(`(?i)[(（]\s*in(?:\s+` + resetDurListAtom + `*)?\s*$`)
	resetCloseParenRe    = regexp.MustCompile(`(?i)^` + resetDurListAtom + `+\s*[)）][.。!?]?$`)
	resetZoneRe           = regexp.MustCompile(`[(（]([A-Za-z]+(?:/[A-Za-z_]+)+|UTC|GMT)[)）]|\b(UTC|GMT)\b`)
	resetClockRe          = regexp.MustCompile(`(?i)\b(\d{1,2})(?::(\d{2}))?\s*(am|pm)\b|\b(\d{1,2}):(\d{2})\b`)
	resetMDRe             = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?\b(?:,?\s+(\d{4})\b)?`)
	resetDMRe             = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?(?:,?\s+(\d{4})\b)?`)
	resetDayRe            = regexp.MustCompile(`(?i)\b(sun|mon|tue|wed|thu|fri|sat)[a-z]*\b`)
)

var resetMonths = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func parseResetDuration(s string) time.Duration {
	var d time.Duration
	prevEnd := -1
	for _, idx := range resetDurRe.FindAllStringSubmatchIndex(s, -1) {
		start, end := idx[0], idx[1]
		if start > 0 && start != prevEnd && isASCIIAlpha(s[start-1]) {
			continue
		}
		if end < len(s) && isASCIIAlpha(s[end]) {
			continue
		}
		v, _ := strconv.Atoi(s[idx[2]:idx[3]])
		unit := map[byte]time.Duration{'d': 24 * time.Hour, 'h': time.Hour, 'm': time.Minute, 's': time.Second}[strings.ToLower(s[idx[4]:idx[5]])[0]]
		d += time.Duration(v) * unit
		prevEnd = end
	}
	return d
}

func resetRelativeDuration(line string) time.Duration {
	for _, m := range resetInRe.FindAllStringSubmatch(line, -1) {
		dur := m[1]
		if dur == "" {
			dur = m[2]
		}
		if d := parseResetDuration(dur); d > 0 {
			return d
		}
	}
	return 0
}

// resetTime reads when a usage limit resets from the line an agent stopped
// on: "resets 3:45pm (Asia/Shanghai)", "resets Mon 12:00am", "try again at
// Apr 13th, 2026 12:46 AM", "try again at 20 Aug 2026, 16:29", "try again in
// 2 hours 15 minutes", "可于 11:02 UTC (in 3h15m)", "…limit reached|1749470400".
// A time without a zone is the hub's local time.
func resetTime(line string, now time.Time) (time.Time, bool) {
	return resetTimeWindow(line, time.Time{}, now, now)
}

// resetTimeWindow resolves dateless clocks using the turn's feasible emission
// interval [minAt, maxAt], while keeping pure relative waits anchored to now.
func resetTimeWindow(line string, minAt, maxAt, now time.Time) (time.Time, bool) {
	if m := resetUnixRe.FindStringSubmatch(line); m != nil {
		sec, _ := strconv.ParseInt(m[1], 10, 64)
		return time.Unix(sec, 0), true
	}
	rel := resetRelativeDuration(line)
	if maxAt.IsZero() || maxAt.After(now) {
		maxAt = now
	}
	if t, ok := parseResetAt(line, minAt, maxAt, rel); ok {
		return t, true
	}
	if rel > 0 {
		return now.Add(rel), true
	}
	return time.Time{}, false
}

func parseResetAt(line string, minAt, maxAt time.Time, relDur time.Duration) (time.Time, bool) {
	m := resetAtRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	rest, loc := m[1], maxAt.Location()
	if z := resetZoneRe.FindStringSubmatch(rest); z != nil {
		zone := z[1]
		if zone == "" {
			zone = z[2]
		}
		if l, err := time.LoadLocation(zone); err == nil {
			loc = l
		}
		rest = strings.Replace(rest, z[0], " ", 1)
	}
	c := resetClockRe.FindStringSubmatchIndex(rest)
	if c == nil {
		return time.Time{}, false
	}
	group := func(i int) string {
		if c[2*i] < 0 {
			return ""
		}
		return rest[c[2*i]:c[2*i+1]]
	}
	hh, mm, ampm := group(1), group(2), strings.ToLower(group(3))
	if hh == "" {
		hh, mm = group(4), group(5)
	}
	hour, _ := strconv.Atoi(hh)
	minute, _ := strconv.Atoi(mm)
	if ampm != "" {
		hour %= 12
		if ampm == "pm" {
			hour += 12
		}
	}
	if hour > 23 || minute > 59 {
		return time.Time{}, false
	}
	date := rest[:c[0]] + " " + rest[c[1]:] // the clock taken out
	local := maxAt.In(loc)
	year, month, day := local.Date()
	explicit, hasYear := false, false
	if d := resetMDRe.FindStringSubmatch(date); d != nil {
		month, day, explicit = time.Month(slices.Index(resetMonths, strings.ToLower(d[1][:3]))+1), atoi(d[2]), true
		year, hasYear = cmpYear(d[3], year)
	} else if d := resetDMRe.FindStringSubmatch(date); d != nil {
		month, day, explicit = time.Month(slices.Index(resetMonths, strings.ToLower(d[2][:3]))+1), atoi(d[1]), true
		year, hasYear = cmpYear(d[3], year)
	}
	t := time.Date(year, month, day, hour, minute, 0, 0, loc)
	switch {
	case explicit:
		if !hasYear && t.Before(maxAt.Add(-24*time.Hour)) {
			t = t.AddDate(1, 0, 0) // "Jan 2" read on Dec 31
		}
		return t, true
	case resetDayRe.MatchString(date): // "Mon 12:00am": straddling pair (prev <= maxAt < next)
		d := resetDayRe.FindStringSubmatch(date)
		t = t.AddDate(0, 0, int(weekdayNames[strings.ToLower(d[1][:3])]-t.Weekday()+7)%7)
		prev, next := t, t.AddDate(0, 0, 7)
		if t.After(maxAt) {
			prev, next = t.AddDate(0, 0, -7), t
		}
		return resolveBoundedReset(prev, next, minAt, maxAt, relDur, minAt.IsZero() && t.After(maxAt)), true
	}
	prev, next := t, t.AddDate(0, 0, 1)
	if t.After(maxAt) {
		prev, next = t.AddDate(0, 0, -1), t
	}
	return resolveBoundedReset(prev, next, minAt, maxAt, relDur, minAt.IsZero() && t.After(maxAt)), true
}

func resolveBoundedReset(prev, next, minAt, maxAt time.Time, relDur time.Duration, skipNextUpper bool) time.Time {
	const resetClockSlack = 2 * time.Minute
	if relDur > 0 {
		prevOK := minAt.IsZero() || !prev.Add(-relDur).Before(minAt.Add(-resetClockSlack))
		nextLowerOK := minAt.IsZero() || !next.Add(-relDur).Before(minAt.Add(-resetClockSlack))
		nextUpperOK := skipNextUpper || !next.Add(-relDur).After(maxAt.Add(resetPastGrace))
		nextOK := nextLowerOK && nextUpperOK
		switch {
		case prevOK && !nextOK:
			return prev
		case !prevOK && nextOK:
			return next
		case !prevOK && !nextOK:
			return prev // incompatible window/metadata: bounded 1m recheck
		case maxAt.Sub(prev) <= next.Sub(maxAt):
			return prev
		default:
			return next
		}
	}
	if !minAt.IsZero() && prev.Before(minAt.Add(-time.Minute)) {
		return next
	}
	if maxAt.Sub(prev) <= resetPastGrace {
		return prev
	}
	return next
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// cmpYear is the year written, or this year when none is.
func cmpYear(s string, this int) (int, bool) {
	if s == "" {
		return this, false
	}
	return atoi(s), true
}
