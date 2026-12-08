//go:build linux

package collie

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLinuxOOMScoreAdjAndMemoryObservation(t *testing.T) {
	fakeProc := t.TempDir()
	fakeCG := t.TempDir()

	origProc, origCG := extProcRoot, extCgroupRoot
	extProcRoot, extCgroupRoot = fakeProc, fakeCG
	t.Cleanup(func() {
		extProcRoot, extCgroupRoot = origProc, origCG
	})

	writeProc := func(rel, body string, perm os.FileMode) {
		p := filepath.Join(fakeProc, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), perm); err != nil {
			t.Fatal(err)
		}
	}

	// Root extension PID 4000, child 4001 via task/children, pgrp peer 4002 via stat
	// (with spaces and parens in comm), unrelated PID 5000, and self PID (must be skipped).
	selfPID := os.Getpid()
	writeProc("4000/oom_score_adj", "0\n", 0o644)
	writeProc("4000/status", "Name:\tlarkx\nVmRSS:\t102400 kB\n", 0o644)
	writeProc("4000/stat", "4000 (python3) S 1 4000 4000 0 -1\n", 0o644)
	writeProc("4000/task/4000/children", "4001\n", 0o644)
	writeProc("4000/cgroup", "0::/user.slice/collie-ext\n", 0o644)

	writeProc("4001/oom_score_adj", "0\n", 0o644)
	writeProc("4001/status", "Name:\thelper\nVmRSS:\t20480 kB\n", 0o644)
	writeProc("4001/stat", "4001 (sub worker) S 4000 4000 4000 0 -1\n", 0o644)

	writeProc("4002/oom_score_adj", "0\n", 0o644)
	writeProc("4002/status", "Name:\tpeer\nVmRSS:\t10240 kB\n", 0o644)
	writeProc("4002/stat", "4002 (node (v20)) S 4001 4000 4000 0 -1\n", 0o644)

	writeProc("5000/oom_score_adj", "0\n", 0o644)
	writeProc("5000/status", "Name:\tother\nVmRSS:\t500000 kB\n", 0o644)
	writeProc("5000/stat", "5000 (other) S 1 5000 5000 0 -1\n", 0o644)

	writeProc(strconv.Itoa(selfPID)+"/oom_score_adj", "0\n", 0o644)
	writeProc(strconv.Itoa(selfPID)+"/stat", strconv.Itoa(selfPID)+" (collie) S 1 4000 4000 0 -1\n", 0o644)

	writeProc("meminfo", "MemTotal:       16777216 kB\nMemAvailable:    4194304 kB\n", 0o644)

	cgEvents := filepath.Join(fakeCG, "user.slice/collie-ext/memory.events")
	if err := os.MkdirAll(filepath.Dir(cgEvents), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cgEvents, []byte("low 0\nhigh 0\nmax 2\noom 1\noom_kill 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	applied, note := applyExtOOMScoreAdj(4000, 500)
	if applied != 3 || note != "" {
		t.Fatalf("applyExtOOMScoreAdj = (%d, %q), want (3, \"\")", applied, note)
	}
	for _, pid := range []string{"4000", "4001", "4002"} {
		b, err := os.ReadFile(filepath.Join(fakeProc, pid, "oom_score_adj"))
		if err != nil || strings.TrimSpace(string(b)) != "500" {
			t.Errorf("pid %s oom_score_adj = %q (%v), want 500", pid, strings.TrimSpace(string(b)), err)
		}
	}
	// Unrelated and self PID must remain untouched.
	for _, pid := range []string{"5000", strconv.Itoa(selfPID)} {
		b, err := os.ReadFile(filepath.Join(fakeProc, pid, "oom_score_adj"))
		if err != nil || strings.TrimSpace(string(b)) != "0" {
			t.Errorf("pid %s oom_score_adj modified: %q (%v)", pid, strings.TrimSpace(string(b)), err)
		}
	}

	rss, nproc := observeExtMemory(4000)
	wantRSS := uint64(102400+20480+10240) * 1024
	if rss != wantRSS || nproc != 3 {
		t.Fatalf("observeExtMemory = (%d, %d), want (%d, 3)", rss, nproc, wantRSS)
	}

	evPath := extCgroupMemEventsPath(4000)
	if evPath != cgEvents {
		t.Fatalf("extCgroupMemEventsPath = %q, want %q", evPath, cgEvents)
	}
	kills, ok := readCgroupOOMKillsFile(evPath)
	if !ok || kills != 3 {
		t.Fatalf("readCgroupOOMKillsFile = (%d, %v), want (3, true)", kills, ok)
	}

	used, total := readHostMemSummary()
	if total != 16777216*1024 || used != (16777216-4194304)*1024 {
		t.Fatalf("readHostMemSummary = (%d, %d)", used, total)
	}
}

func TestLinuxOOMScoreAdjBestEffortOnPermissionError(t *testing.T) {
	fakeProc := t.TempDir()
	origProc := extProcRoot
	extProcRoot = fakeProc
	t.Cleanup(func() { extProcRoot = origProc })

	// Create oom_score_adj as a directory so WriteFile fails deterministically
	// even if tests run as root.
	dirPath := filepath.Join(fakeProc, "4100", "oom_score_adj")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	applied, note := applyExtOOMScoreAdj(4100, 500)
	if applied != 0 || note == "" {
		t.Fatalf("expected best-effort failure note, got applied=%d note=%q", applied, note)
	}
}
