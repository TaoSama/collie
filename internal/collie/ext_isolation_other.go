//go:build !linux

package collie

import (
	"os"
	"runtime"
	"syscall"
)

// applyExtOOMScoreAdj degrades gracefully on non-Linux platforms (e.g. macOS).
func applyExtOOMScoreAdj(pid int, score int) (applied int, note string) {
	return 0, "unsupported_platform"
}

func observeExtMemory(pid int) (rssBytes uint64, procCount int) {
	return 0, 0
}

func extCgroupMemEventsPath(pid int) string {
	return ""
}

func readCgroupOOMKillsFile(file string) (uint64, bool) {
	return 0, false
}

func readHostMemSummary() (used, total uint64) {
	return 0, 0
}

func rusageMaxRSSBytes(ps *os.ProcessState) uint64 {
	if ps == nil {
		return 0
	}
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok || ru == nil || ru.Maxrss <= 0 {
		return 0
	}
	if runtime.GOOS == "darwin" {
		// macOS reports ru_maxrss in bytes.
		return uint64(ru.Maxrss)
	}
	return uint64(ru.Maxrss) * 1024
}
