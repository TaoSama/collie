//go:build linux

package collie

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

var (
	extProcRoot   = "/proc"
	extCgroupRoot = "/sys/fs/cgroup"
)

const extMaxTreePIDs = 128

// extProcessGroupPIDs returns rootPID plus any descendants or peers in its
// process group (since extensions run with Setpgid: true), excluding Collie.
func extProcessGroupPIDs(rootPID int) []int {
	if rootPID <= 1 {
		return nil
	}
	self := os.Getpid()
	seen := map[int]bool{}
	var out []int
	add := func(pid int) {
		if pid <= 1 || pid == self || seen[pid] || len(out) >= extMaxTreePIDs {
			return
		}
		seen[pid] = true
		out = append(out, pid)
	}
	add(rootPID)

	// Walk /proc/<pid>/task/*/children BFS.
	for i := 0; i < len(out) && len(out) < extMaxTreePIDs; i++ {
		p := out[i]
		childrenFiles, _ := filepath.Glob(filepath.Join(extProcRoot, strconv.Itoa(p), "task", "*", "children"))
		for _, f := range childrenFiles {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, field := range strings.Fields(string(b)) {
				if child, err := strconv.Atoi(field); err == nil {
					add(child)
				}
			}
		}
	}

	// Also match any process in the same process group (pgrp == rootPID).
	if entries, err := os.ReadDir(extProcRoot); err == nil {
		for _, e := range entries {
			if len(out) >= extMaxTreePIDs {
				break
			}
			if !e.IsDir() {
				continue
			}
			pid, err := strconv.Atoi(e.Name())
			if err != nil || seen[pid] || pid <= 1 || pid == self {
				continue
			}
			if pgrp, ok := readProcPGRP(pid); ok && pgrp == rootPID {
				add(pid)
			}
		}
	}

	if len(out) > 1 {
		sort.Ints(out[1:])
	}
	return out
}

func readProcPGRP(pid int) (int, bool) {
	b, err := os.ReadFile(filepath.Join(extProcRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	// Format: pid (comm) state ppid pgrp ...
	// comm may contain spaces and ')', so locate the last ')'.
	idx := strings.LastIndexByte(string(b), ')')
	if idx < 0 || idx+2 >= len(b) {
		return 0, false
	}
	fields := strings.Fields(string(b[idx+2:]))
	if len(fields) < 3 {
		return 0, false
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0, false
	}
	return pgrp, true
}

// applyExtOOMScoreAdj writes score to /proc/<pid>/oom_score_adj for the
// extension process and its process group / descendants. Best-effort: never
// blocks extension startup if the kernel or container restricts writes.
func applyExtOOMScoreAdj(pid int, score int) (applied int, note string) {
	score = clampInt(score, -1000, 1000)
	want := strconv.Itoa(score)
	for _, p := range extProcessGroupPIDs(pid) {
		file := filepath.Join(extProcRoot, strconv.Itoa(p), "oom_score_adj")
		if cur, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(cur)) == want {
			applied++
			continue
		}
		if err := os.WriteFile(file, []byte(want+"\n"), 0o644); err != nil {
			if p == pid && !os.IsNotExist(err) && note == "" {
				note = err.Error()
			}
			continue
		}
		applied++
	}
	return applied, note
}

// observeExtMemory sums VmRSS across the extension's process group / tree.
func observeExtMemory(pid int) (rssBytes uint64, procCount int) {
	for _, p := range extProcessGroupPIDs(pid) {
		b, err := os.ReadFile(filepath.Join(extProcRoot, strconv.Itoa(p), "status"))
		if err != nil {
			continue
		}
		procCount++
		for _, line := range strings.Split(string(b), "\n") {
			if rest, ok := strings.CutPrefix(line, "VmRSS:"); ok {
				fields := strings.Fields(rest)
				if len(fields) > 0 {
					if kb, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
						rssBytes += kb * 1024
					}
				}
				break
			}
		}
	}
	return rssBytes, procCount
}

// extCgroupMemEventsPath locates the cgroup v2 memory.events file for pid
// while it is alive so oom_kill deltas can still be checked after pid exits.
func extCgroupMemEventsPath(pid int) string {
	b, err := os.ReadFile(filepath.Join(extProcRoot, strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rel, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			clean := path.Clean("/" + strings.TrimSpace(rel))
			candidate := filepath.Join(extCgroupRoot, filepath.FromSlash(strings.TrimPrefix(clean, "/")), "memory.events")
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	return ""
}

func readCgroupOOMKillsFile(file string) (uint64, bool) {
	if file == "" {
		return 0, false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "oom_kill" {
			n, err := strconv.ParseUint(fields[1], 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func readHostMemSummary() (used, total uint64) {
	b, err := os.ReadFile(filepath.Join(extProcRoot, "meminfo"))
	if err != nil {
		return 0, 0
	}
	kb := func(v string) uint64 {
		fields := strings.Fields(v)
		if len(fields) == 0 {
			return 0
		}
		n, _ := strconv.ParseUint(fields[0], 10, 64)
		return n * 1024
	}
	m := keyValues(string(b), ":")
	total = kb(m["MemTotal"])
	avail := kb(m["MemAvailable"])
	if _, ok := m["MemAvailable"]; !ok {
		avail = kb(m["MemFree"]) + kb(m["Buffers"]) + kb(m["Cached"])
	}
	if total > 0 && avail <= total {
		return total - avail, total
	}
	return 0, total
}

func rusageMaxRSSBytes(ps *os.ProcessState) uint64 {
	if ps == nil {
		return 0
	}
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok || ru == nil || ru.Maxrss <= 0 {
		return 0
	}
	// Linux reports ru_maxrss in KiB.
	return uint64(ru.Maxrss) * 1024
}
