//go:build !darwin

package collie

import (
	"os"

	"golang.org/x/sys/unix"
)

const diskScanWorkers = 4

func diskCanReadBulk(*os.File) bool { return false }

func diskDataless(*unix.Stat_t) bool { return false }

func diskPrivacyPath(_, _ string) bool { return false }

func diskPlatformRoots(string) []diskRoot { return nil }

func diskDirAtPath(_, _ *os.File, _ string) bool { return false }

func (w *diskWalk) readDir(dir *os.File, folder *diskFolder, depth int, inode uint64) {
	w.readDirNames(dir, folder, depth, inode)
}
