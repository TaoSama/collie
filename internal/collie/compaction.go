package collie

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"
)

const compacting = "compacting"

var (
	claudeCompactLine = regexp.MustCompile(`^[*✻✽✶✳✢·]\s+Compacting (?:conversation|context)(?:…|\.\.\.)?(?:\s+\(.*)?$`)
	codexCompactLine  = regexp.MustCompile(`^[•◦]\s+Compacting context(?:…|\.\.\.)?(?:\s+\(.*)?$`)
	agyCompactLine    = regexp.MustCompile(`^[\x{2800}-\x{28ff}]\s+Compacting conversation(?:…|\.\.\.)?(?:\s+\(.*)?$`)
)

func canCompact(kind, status string) bool {
	return (kind == "claude" || kind == "codex" || kind == "agy") &&
		(status == "working" || status == "idle" || status == "done" || status == "unknown")
}

// screenCompacting only reads the live footer. Quoted status text, slash
// commands, completion notices, and the error from a failed compact don't
// count as a compaction in progress.
func screenCompacting(kind, screen string) bool {
	var re *regexp.Regexp
	switch kind {
	case "claude":
		re = claudeCompactLine
	case "codex":
		re = codexCompactLine
	case "agy":
		re = agyCompactLine
	default:
		return false
	}
	lines := strings.Split(screen, "\n")
	interruptBelow := false
	for i, seen := len(lines)-1, 0; i >= 0 && seen < 8; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		seen++
		interrupt := strings.Contains(line, "esc to interrupt") || strings.Contains(line, "esc to cancel")
		if re.MatchString(line) && (interrupt || interruptBelow) {
			return true
		}
		interruptBelow = interruptBelow || interrupt
	}
	return false
}

// markCompacting checks active turns before their raw state can settle them.
func (sp *Super) markCompacting(ctx context.Context, live map[string]liveAgent) {
	var candidates []string
	sp.mu.Lock()
	for name, a := range live {
		if a.LaunchPending || !canCompact(a.Kind, a.Status) {
			continue
		}
		w := sp.st.Workers[name]
		if name == routerName || (w != nil && !w.Ended && (a.Status == "working" || w.Status == "working" ||
			w.Background != nil || w.DraftTrigger != "" || a.CompletionSeq > w.CompletionSeq)) {
			candidates = append(candidates, name)
		}
	}
	sp.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var reads sync.WaitGroup
	detected := make(chan string, len(candidates))
	for _, name := range candidates {
		a := live[name]
		reads.Go(func() {
			if screen, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0); err == nil && screenCompacting(a.Kind, screen.Text) {
				detected <- name
			}
		})
	}
	reads.Wait()
	close(detected)
	for name := range detected {
		a := live[name]
		a.Status = compacting
		live[name] = a
	}
}
