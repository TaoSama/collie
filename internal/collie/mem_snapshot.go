package collie

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	memSnapDefaultThresholdPct = 75.0
	memSnapKeep                = 5
	memSnapCooldown            = 10 * time.Minute
	memSnapMaxSectionBytes     = 512 << 10 // cap heap/goroutine sections so snapshots stay lightweight
)

var memSnapSeq atomic.Uint64

// memSnapDir is the fixed per-host directory storing high-watermark memory and
// goroutine snapshots for the Collie main process (hub or node).
func memSnapDir(home string) string {
	return filepath.Join(home, "diagnostics", "mem-snapshots")
}

type memSnapshotter struct {
	dir          string
	role         string
	thresholdPct float64
	keep         int
	cooldown     time.Duration
	extSummary   func() []extProcMemSummary

	mu          sync.Mutex
	lastCapture time.Time
	capturing   bool
}

type extProcMemSummary struct {
	ID           string
	State        string
	PID          int
	LastRSSBytes uint64
	PeakRSSBytes uint64
}

func newMemSnapshotter(home, role string) *memSnapshotter {
	threshold := memSnapDefaultThresholdPct
	if raw, ok := os.LookupEnv("COLLIE_MEM_SNAP_THRESHOLD_PCT"); ok {
		v := strings.TrimSpace(strings.ToLower(raw))
		switch v {
		case "":
		case "off", "none", "false", "disabled", "0":
			threshold = 0
		default:
			if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 100 {
				threshold = f
			}
		}
	}
	return &memSnapshotter{
		dir:          memSnapDir(home),
		role:         role,
		thresholdPct: threshold,
		keep:         memSnapKeep,
		cooldown:     memSnapCooldown,
		extSummary:   localExtProcs.memSummaries,
	}
}

func (m *memSnapshotter) shouldTriggerLocked(at time.Time, s sysSample) (float64, bool) {
	if m == nil || m.dir == "" || m.thresholdPct <= 0 || s.MemTotal == 0 {
		return 0, false
	}
	pct := float64(s.MemUsed) * 100 / float64(s.MemTotal)
	if pct < m.thresholdPct {
		return pct, false
	}
	if m.capturing {
		return pct, false
	}
	if !m.lastCapture.IsZero() && at.Sub(m.lastCapture) < m.cooldown {
		return pct, false
	}
	return pct, true
}

// maybeCaptureAsync checks the threshold synchronously and writes the snapshot
// in a background goroutine so sysmon sampling never stalls.
func (m *memSnapshotter) maybeCaptureAsync(at time.Time, s sysSample) {
	if m == nil {
		return
	}
	m.mu.Lock()
	pct, ok := m.shouldTriggerLocked(at, s)
	if !ok {
		m.mu.Unlock()
		return
	}
	m.capturing = true
	m.mu.Unlock()
	go func() {
		path, err := m.writeSnapshot(at, s, pct)
		m.mu.Lock()
		m.capturing = false
		if err == nil {
			m.lastCapture = at
		}
		m.mu.Unlock()
		if err != nil {
			log.Printf("sysmon: memory snapshot failed: %v", err)
			return
		}
		log.Printf("sysmon: host memory %.1f%% >= %.0f%%, saved snapshot: %s", pct, m.thresholdPct, path)
	}()
}

// maybeCapture synchronously writes a snapshot when above threshold and outside
// cooldown (used by tests and deterministic triggers).
func (m *memSnapshotter) maybeCapture(at time.Time, s sysSample) (string, bool, error) {
	if m == nil {
		return "", false, nil
	}
	m.mu.Lock()
	pct, ok := m.shouldTriggerLocked(at, s)
	if !ok {
		m.mu.Unlock()
		return "", false, nil
	}
	m.capturing = true
	m.mu.Unlock()

	path, err := m.writeSnapshot(at, s, pct)
	m.mu.Lock()
	m.capturing = false
	if err == nil {
		m.lastCapture = at
	}
	m.mu.Unlock()
	if err != nil {
		return "", false, err
	}
	return path, true, nil
}

func (m *memSnapshotter) writeSnapshot(at time.Time, s sysSample, pct float64) (string, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return "", err
	}
	if at.IsZero() {
		at = time.Now()
	}
	role := sanitizeSnapshotToken(m.role)
	if role == "" {
		role = "collie"
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Collie High-Memory Snapshot\n")
	fmt.Fprintf(&buf, "timestamp: %s\n", at.UTC().Format(time.RFC3339))
	fmt.Fprintf(&buf, "role: %s\n", role)
	fmt.Fprintf(&buf, "pid: %d\n", os.Getpid())
	fmt.Fprintf(&buf, "os_arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&buf, "host_memory: %.1f%% (%s / %s, threshold %.0f%%)\n", pct, formatBytesIEC(s.MemUsed), formatBytesIEC(s.MemTotal), m.thresholdPct)
	fmt.Fprintf(&buf, "go_goroutines: %d\n", runtime.NumGoroutine())
	fmt.Fprintf(&buf, "go_heap_alloc: %s (%d bytes)\n", formatBytesIEC(ms.HeapAlloc), ms.HeapAlloc)
	fmt.Fprintf(&buf, "go_heap_inuse: %s (%d bytes)\n", formatBytesIEC(ms.HeapInuse), ms.HeapInuse)
	fmt.Fprintf(&buf, "go_heap_sys: %s (%d bytes)\n", formatBytesIEC(ms.HeapSys), ms.HeapSys)
	fmt.Fprintf(&buf, "go_heap_objects: %d\n", ms.HeapObjects)
	fmt.Fprintf(&buf, "go_stack_inuse: %s (%d bytes)\n", formatBytesIEC(ms.StackInuse), ms.StackInuse)
	fmt.Fprintf(&buf, "go_sys: %s (%d bytes)\n", formatBytesIEC(ms.Sys), ms.Sys)
	fmt.Fprintf(&buf, "go_num_gc: %d\n", ms.NumGC)

	if m.extSummary != nil {
		if exts := m.extSummary(); len(exts) > 0 {
			fmt.Fprintf(&buf, "\n## Active Extensions\n")
			for _, e := range exts {
				fmt.Fprintf(&buf, "- %s: state=%s pid=%d last_rss=%s peak_rss=%s\n",
					e.ID, e.State, e.PID, formatBytesIEC(e.LastRSSBytes), formatBytesIEC(e.PeakRSSBytes))
			}
		}
	}

	writeProfileSection(&buf, "Heap Profile (debug=1)", "heap", 1)
	writeProfileSection(&buf, "Goroutine Profile (debug=1)", "goroutine", 1)

	seq := memSnapSeq.Add(1)
	name := fmt.Sprintf("%s-%s-pid%d-%06d.txt", at.UTC().Format("20060102T150405.000Z"), role, os.Getpid(), seq)
	fullPath := filepath.Join(m.dir, name)
	tmp := fullPath + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, fullPath); err != nil {
		os.Remove(tmp)
		return "", err
	}
	pruneMemSnapshots(m.dir, m.keep)
	return fullPath, nil
}

func writeProfileSection(dst *bytes.Buffer, title, profile string, debug int) {
	p := pprof.Lookup(profile)
	if p == nil {
		return
	}
	var sec bytes.Buffer
	if err := p.WriteTo(&sec, debug); err != nil {
		return
	}
	fmt.Fprintf(dst, "\n## %s\n", title)
	b := sec.Bytes()
	if len(b) > memSnapMaxSectionBytes {
		dst.Write(b[:memSnapMaxSectionBytes])
		fmt.Fprintf(dst, "\n... (truncated at %d bytes)\n", memSnapMaxSectionBytes)
		return
	}
	dst.Write(b)
}

func pruneMemSnapshots(dir string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".txt") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if excess := len(files) - keep; excess > 0 {
		for _, name := range files[:excess] {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
