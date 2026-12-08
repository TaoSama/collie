package collie

import (
	"regexp"
	"strings"
	"time"
)

// Smart replacement for the fixed post-report grace window: these routines
// decide from the live terminal screen whether a worker did substantive work
// after its latest `collie report` call. A closing report is followed at most
// by the agent's final reply, so new tool headers below the report line prove
// the next turn needs a fresh completion notice.

// postReportScreenTrack remembers terminal evidence gathered after the last
// `collie report` for a worker.
type postReportScreenTrack struct {
	initialized bool
	sawReport   bool
	worked      bool
	lastHash    string
	lastTool    string
	changes     int
	at          time.Time
}

var (
	// collieReportCmdRe matches a shell invocation of `collie report` in
	// command position, so commands like `git grep "collie report"` are not
	// mistaken for a report call.
	collieReportCmdRe = regexp.MustCompile(
		`(?i)(?:^|[;&|\n]\s*|\b(?:ba|z|da)?sh\s+-[a-z]*c\s+["']?|\bwsl\.exe\b[^\n]*?\s)(?:(?:env\s+)?(?:["']?[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"]*"|[^\s"']*)["']?\s+)*)["']?(?:[^\s"'` + "`" + `;&|]*[/\\])?collie(?:\.exe)?["']?(?:\s+--?[a-z0-9-]+(?:=\S+|\s+\S+)?)*\s+report(?:\s|$)`,
	)
	screenPlanToolRe   = regexp.MustCompile(`(?i)^[•●⏺✓✔✗✘✖]\s+(?:update_steps|todowrite|todo_write|update_plan)\s*[:(]`)
	toolCallHeaderRe   = regexp.MustCompile(`^[⏺•✓✔●◆▪]\s+`)
	screenToolDigitsRe = regexp.MustCompile(`\d+`)
)

func isPlanToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "update_steps", "todowrite", "todo_write", "update_plan":
		return true
	}
	return false
}

func screenLineIsCollieReport(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	if collieReportCmdRe.MatchString(t) {
		return true
	}
	if !toolCallHeaderRe.MatchString(t) {
		return false
	}
	// Strip TUI tool-header wrappers such as "⏺ Bash(collie report ...)",
	// "• Ran collie report ...", "✓ Command: collie report ...".
	body := ""
	if idx := strings.IndexByte(t, '('); idx >= 0 {
		body = strings.TrimSuffix(strings.TrimSpace(t[idx+1:]), ")")
	} else if idx := strings.IndexByte(t, ':'); idx >= 0 {
		body = strings.TrimSpace(t[idx+1:])
	} else if strings.HasPrefix(t, "•") {
		rest := strings.TrimSpace(strings.TrimPrefix(t, "•"))
		if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
			body = strings.TrimSpace(rest[sp+1:])
		}
	}
	return body != "" && collieReportCmdRe.MatchString(body)
}

func normalizeScreenToolHeader(line string) string {
	return strings.TrimSpace(screenToolDigitsRe.ReplaceAllString(strings.TrimSpace(line), ""))
}

// inspectScreenPostReportTools scans a terminal screen for `collie report`
// invocations and substantive non-plan tool headers. It returns whether a
// report was visible, whether a real tool header appears below the latest
// report line, and the normalized bottom-most non-plan, non-report header.
func inspectScreenPostReportTools(screen string) (sawReport, hasToolAfter bool, lastNonReportTool string) {
	if strings.TrimSpace(screen) == "" {
		return false, false, ""
	}
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	lastReportIdx := -1
	for i, raw := range lines {
		if strings.TrimSpace(raw) != "" && screenLineIsCollieReport(raw) {
			lastReportIdx = i
		}
	}
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" || !toolCallHeaderRe.MatchString(t) || screenPlanToolRe.MatchString(t) || screenLineIsCollieReport(t) {
			continue
		}
		norm := normalizeScreenToolHeader(t)
		if norm != "" {
			lastNonReportTool = norm
		}
		if lastReportIdx >= 0 && i > lastReportIdx {
			hasToolAfter = true
		}
	}
	return lastReportIdx >= 0, hasToolAfter, lastNonReportTool
}

// observePostReportScreen folds a fresh screen snapshot into the worker's
// post-report track. It is safe to call on every detection-screen read.
func (sp *Super) observePostReportScreenLocked(name string, screen string, now time.Time) {
	if sp == nil || name == "" {
		return
	}
	if sp.postReportScreen == nil {
		sp.postReportScreen = map[string]postReportScreenTrack{}
	}
	track := sp.postReportScreen[name]
	sawReport, hasToolAfter, lastTool := inspectScreenPostReportTools(screen)
	if sawReport {
		track.sawReport = true
	}
	if hasToolAfter {
		track.worked = true
		track.lastTool = lastTool
		track.at = now
		sp.postReportScreen[name] = track
		return
	}
	h := progressHash(screen)
	if !track.initialized {
		track.initialized = true
		track.lastHash = h
		track.lastTool = lastTool
		track.at = now
		sp.postReportScreen[name] = track
		return
	}
	if lastTool != "" && lastTool != track.lastTool {
		track.worked = true
		track.lastTool = lastTool
		track.at = now
		sp.postReportScreen[name] = track
		return
	}
	if h != track.lastHash {
		track.lastHash = h
		track.changes++
		track.at = now
	}
	sp.postReportScreen[name] = track
}

// resetPostReportTrack starts a fresh observation window when a worker files
// a new report.
func (sp *Super) resetPostReportTrack(name string, now time.Time) {
	if sp == nil || name == "" {
		return
	}
	if sp.postReportScreen == nil {
		sp.postReportScreen = map[string]postReportScreenTrack{}
	}
	sp.postReportScreen[name] = postReportScreenTrack{at: now}
}

// workerCompletionMaySettleLocked decides whether a completed worker turn may
// publish its completion notice. A turn is held back while the evidence says
// the completion is the closing reply of the worker's own report and no real
// work happened afterwards. When no screen evidence is available, or once the
// fixed grace window elapses, the legacy time-based behavior takes over so a
// notice can never be held indefinitely.
func (sp *Super) workerCompletionMaySettleLocked(w *Worker, now time.Time) bool {
	if w.ReportAt.IsZero() {
		return true
	}
	if now.Sub(w.ReportAt) > workerReportGrace {
		return true
	}
	track, hasTrack := sp.postReportScreen[w.Name]
	if hasTrack && track.worked {
		return true
	}
	if hasTrack && track.initialized && track.sawReport {
		return false
	}
	return false
}
