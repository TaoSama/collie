package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemSnapshotTriggerCooldownAndRetention(t *testing.T) {
	t.Setenv("COLLIE_MEM_SNAP_THRESHOLD_PCT", "")
	home := t.TempDir()
	ms := newMemSnapshotter(home, "hub")
	ms.cooldown = 10 * time.Minute
	ms.extSummary = func() []extProcMemSummary {
		return []extProcMemSummary{{ID: "larkx", State: extRunning, PID: 1234, LastRSSBytes: 96 << 20, PeakRSSBytes: 120 << 20}}
	}

	t0 := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)

	// Below 75% threshold: no snapshot.
	if p, ok, err := ms.maybeCapture(t0, sysSample{MemUsed: 74 << 30, MemTotal: 100 << 30}); err != nil || ok || p != "" {
		t.Fatalf("below threshold captured: p=%q ok=%v err=%v", p, ok, err)
	}

	// At 76%: writes snapshot with heap + goroutine profiles + active extensions.
	p1, ok, err := ms.maybeCapture(t0, sysSample{MemUsed: 76 << 30, MemTotal: 100 << 30})
	if err != nil || !ok || p1 == "" {
		t.Fatalf("above threshold failed: p=%q ok=%v err=%v", p1, ok, err)
	}
	info, err := os.Stat(p1)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("snapshot perm = %o, want 0600", perm)
	}
	body, err := os.ReadFile(p1)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"# Collie High-Memory Snapshot",
		"role: hub",
		"host_memory: 76.0%",
		"go_goroutines:",
		"go_heap_alloc:",
		"larkx: state=running pid=1234",
		"## Heap Profile (debug=1)",
		"## Goroutine Profile (debug=1)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("snapshot missing %q", want)
		}
	}

	// Within cooldown: skipped.
	if p, ok, err := ms.maybeCapture(t0.Add(5*time.Minute), sysSample{MemUsed: 80 << 30, MemTotal: 100 << 30}); err != nil || ok || p != "" {
		t.Fatalf("within cooldown should skip: p=%q ok=%v err=%v", p, ok, err)
	}

	// Capture 6 more times past cooldown -> total 7 captures, rolling keep=5.
	var paths []string
	paths = append(paths, p1)
	for i := 1; i <= 6; i++ {
		at := t0.Add(time.Duration(i*15) * time.Minute)
		p, ok, err := ms.maybeCapture(at, sysSample{MemUsed: 80 << 30, MemTotal: 100 << 30})
		if err != nil || !ok {
			t.Fatalf("capture %d failed: ok=%v err=%v", i, ok, err)
		}
		paths = append(paths, p)
	}
	entries, err := os.ReadDir(memSnapDir(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != memSnapKeep {
		t.Fatalf("kept snapshots = %d, want %d", len(entries), memSnapKeep)
	}
	for i, p := range paths {
		_, err := os.Stat(p)
		if i < 2 && !os.IsNotExist(err) {
			t.Errorf("expected oldest snapshot %d (%s) pruned", i, p)
		}
		if i >= 2 && err != nil {
			t.Errorf("expected recent snapshot %d (%s) kept: %v", i, p, err)
		}
	}

	// Env "off" disables snapshots.
	t.Setenv("COLLIE_MEM_SNAP_THRESHOLD_PCT", "off")
	disabled := newMemSnapshotter(home, "node")
	if p, ok, err := disabled.maybeCapture(t0, sysSample{MemUsed: 95 << 30, MemTotal: 100 << 30}); err != nil || ok || p != "" {
		t.Fatalf("disabled snapshotter triggered: p=%q ok=%v err=%v", p, ok, err)
	}
}

type fakeMemSysProbe struct {
	used, total uint64
}

func (f fakeMemSysProbe) info() sysInfo { return sysInfo{OS: "test"} }
func (f fakeMemSysProbe) sample(s *sysSample) []sysDisk {
	s.MemUsed = f.used
	s.MemTotal = f.total
	return nil
}

func TestSysmonTriggersMemSnapshotAsync(t *testing.T) {
	t.Setenv("COLLIE_MEM_SNAP_THRESHOLD_PCT", "")
	home := t.TempDir()
	mon := &sysMonitor{
		home:  home,
		probe: fakeMemSysProbe{used: 82 << 30, total: 100 << 30},
		meter: newTokenMeter(home),
	}
	mon.enableMemSnapshots(home, "node")
	mon.tick(time.Now())

	dir := memSnapDir(home)
	waitFor(t, "async high-memory snapshot written", func() bool {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".txt") {
				return true
			}
		}
		return false
	})
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v (%v), want 1 snapshot", entries, err)
	}
	if _, err := os.Stat(filepath.Join(dir, entries[0].Name())); err != nil {
		t.Fatal(err)
	}
}
