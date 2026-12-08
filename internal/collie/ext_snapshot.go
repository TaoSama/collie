package collie

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

var extCrashSeq atomic.Uint64

// extCrashDir is the fixed per-host directory storing extension crash/OOM
// post-mortem snapshots.
func extCrashDir(home string) string {
	return filepath.Join(home, "diagnostics", "ext-crashes")
}

// extCrashSnapshot is the lightweight post-mortem record saved whenever an
// extension subprocess exits unexpectedly.
type extCrashSnapshot struct {
	Timestamp        string            `json:"timestamp"`
	ExtensionID      string            `json:"extension_id"`
	ExtensionVersion string            `json:"extension_version,omitempty"`
	HostOS           string            `json:"host_os"`
	HostArch         string            `json:"host_arch"`
	PID              int               `json:"pid,omitempty"`
	StartedAt        string            `json:"started_at,omitempty"`
	UptimeSeconds    float64           `json:"uptime_seconds"`
	ExitCode         *int              `json:"exit_code,omitempty"`
	Signal           string            `json:"signal,omitempty"`
	SignalNum        int               `json:"signal_num,omitempty"`
	ExitError        string            `json:"exit_error,omitempty"`
	StopReason       string            `json:"stop_reason,omitempty"`
	SuspectedOOM     bool              `json:"suspected_oom"`
	OOMReason        string            `json:"oom_reason,omitempty"`
	OOMEvidence      []string          `json:"oom_evidence,omitempty"`
	Isolation        extIsolationInfo  `json:"isolation"`
	Memory           extMemObservation `json:"memory"`
	StderrTail       []string          `json:"stderr_tail,omitempty"`
	StdoutTail       []string          `json:"stdout_tail,omitempty"`
	OOMRecentCount   int               `json:"oom_recent_count,omitempty"`
	CircuitTripped   bool              `json:"circuit_tripped,omitempty"`
	SnapshotPath     string            `json:"snapshot_path,omitempty"`
}

// extCrashRef is the compact crash reference carried in extProcState for status
// and error views.
type extCrashRef struct {
	At             string `json:"at"`
	Summary        string `json:"summary"`
	Path           string `json:"path,omitempty"`
	SuspectedOOM   bool   `json:"suspected_oom,omitempty"`
	OOMReason      string `json:"oom_reason,omitempty"`
	ExitCode       *int   `json:"exit_code,omitempty"`
	Signal         string `json:"signal,omitempty"`
	PeakRSSBytes   uint64 `json:"peak_rss_bytes,omitempty"`
	CircuitTripped bool   `json:"circuit_tripped,omitempty"`
}

func saveExtCrashSnapshot(home string, snap *extCrashSnapshot) (string, error) {
	return saveExtCrashSnapshotWithLimits(home, snap, extCrashKeepPerExt, extCrashKeepTotal)
}

func saveExtCrashSnapshotWithLimits(home string, snap *extCrashSnapshot, keepPerExt, keepTotal int) (string, error) {
	if home == "" || snap == nil {
		return "", nil
	}
	dir := extCrashDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	at := time.Now().UTC()
	if snap.Timestamp != "" {
		if parsed, err := time.Parse(time.RFC3339, snap.Timestamp); err == nil {
			at = parsed.UTC()
		}
	} else {
		snap.Timestamp = at.Format(time.RFC3339)
	}
	extID := sanitizeSnapshotToken(snap.ExtensionID)
	if extID == "" {
		extID = "ext"
	}
	seq := extCrashSeq.Add(1)
	name := fmt.Sprintf("%s-%s-pid%d-%06d.json", at.Format("20060102T150405.000Z"), extID, snap.PID, seq)
	fullPath := filepath.Join(dir, name)
	snap.SnapshotPath = fullPath

	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return "", err
	}
	b = append(b, '\n')
	tmp := fullPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, fullPath); err != nil {
		os.Remove(tmp)
		return "", err
	}
	pruneExtCrashSnapshots(dir, extID, keepPerExt, keepTotal)
	return fullPath, nil
}

func sanitizeSnapshotToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pruneExtCrashSnapshots removes oldest crash snapshots beyond keepPerExt (for
// extID) and keepTotal (across all extensions). Filenames start with a UTC
// timestamp + sequence so lexical ordering is chronological.
func pruneExtCrashSnapshots(dir, extID string, keepPerExt, keepTotal int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var all []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".json") {
			all = append(all, name)
		}
	}
	sort.Strings(all)

	removed := map[string]bool{}
	if keepPerExt > 0 && extID != "" {
		var mine []string
		for _, name := range all {
			if crashSnapshotExtID(name) == extID {
				mine = append(mine, name)
			}
		}
		if excess := len(mine) - keepPerExt; excess > 0 {
			for _, name := range mine[:excess] {
				if os.Remove(filepath.Join(dir, name)) == nil {
					removed[name] = true
				}
			}
		}
	}

	if keepTotal > 0 {
		remaining := all[:0]
		for _, name := range all {
			if !removed[name] {
				remaining = append(remaining, name)
			}
		}
		if excess := len(remaining) - keepTotal; excess > 0 {
			for _, name := range remaining[:excess] {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}
}

// crashSnapshotExtID extracts <extID> from "<ts>-<extID>-pid<N>-<seq>.json".
func crashSnapshotExtID(name string) string {
	_, rest, ok := strings.Cut(name, "-")
	if !ok {
		return ""
	}
	idx := strings.LastIndex(rest, "-pid")
	if idx <= 0 {
		return ""
	}
	return rest[:idx]
}

// summarizeExtStdoutLine turns a raw stdout line from an extension into a safe
// diagnostic summary: valid protocol frames record only envelope metadata
// (never params/result, so secrets and private messages never leak), while
// unexpected non-JSON output (tracebacks/panics) is clipped.
func summarizeExtStdoutLine(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	var f extproto.Frame
	if json.Unmarshal([]byte(trimmed), &f) == nil && (f.Method != "" || f.Event != "" || f.ID != "" || f.Error != nil) {
		var parts []string
		if f.Method != "" {
			parts = append(parts, "method="+f.Method)
		}
		if f.Event != "" {
			parts = append(parts, "event="+f.Event)
		}
		if f.ID != "" {
			parts = append(parts, "id="+f.ID)
		}
		if f.Error != nil {
			parts = append(parts, "err="+clip(f.Error.Error(), 120))
		}
		return "[frame " + strings.Join(parts, " ") + "]"
	}
	return clip(trimmed, extCrashLineMax)
}

func formatExtCrashSummary(snap *extCrashSnapshot, window time.Duration) string {
	if snap == nil {
		return ""
	}
	var base string
	switch {
	case snap.CircuitTripped:
		if window <= 0 {
			window = extOOMWindow
		}
		reason := snap.OOMReason
		if reason == "" {
			reason = "oom"
		}
		base = fmt.Sprintf("paused auto-restart after %d suspected OOM exits in %s (%s)", snap.OOMRecentCount, formatShortDuration(window), reason)
	case snap.SuspectedOOM:
		reason := snap.OOMReason
		if reason == "" {
			reason = "oom"
		}
		base = fmt.Sprintf("suspected OOM (%s)", reason)
	case snap.ExitError != "":
		base = snap.ExitError
	case snap.Signal != "":
		base = "signal: " + snap.Signal
	case snap.ExitCode != nil:
		base = fmt.Sprintf("exit status %d", *snap.ExitCode)
	default:
		base = "unexpected exit"
	}
	if peak := snap.Memory.effectivePeakBytes(); peak > 0 {
		base += ", peak RSS " + formatBytesIEC(peak)
	}
	return base
}

func formatExtCrashError(snap *extCrashSnapshot, window time.Duration) string {
	summary := formatExtCrashSummary(snap, window)
	if snap != nil && snap.SnapshotPath != "" {
		return summary + "; snapshot: " + snap.SnapshotPath
	}
	return summary
}

func formatShortDuration(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.String()
}
