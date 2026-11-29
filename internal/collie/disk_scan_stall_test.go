package collie

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// blockDiskOpen makes opening a directory with the given name hang until the
// returned function is called, like an open waiting on a privacy prompt.
func blockDiskOpen(t *testing.T, name string) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	open, limit := diskOpenat, diskStallLimit
	diskOpenat = func(dirfd int, path string, flags int, mode uint32) (int, error) {
		if path == name {
			<-gate
		}
		return open(dirfd, path, flags, mode)
	}
	diskStallLimit = 300 * time.Millisecond
	released := false
	release = func() {
		if !released {
			released = true
			close(gate)
		}
	}
	t.Cleanup(func() {
		release()
		diskOpenat, diskStallLimit = open, limit
	})
	return release
}

func writeDiskFixture(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, file := range files {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("allocated"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func waitDiskPathReleased(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); diskPathStalled(path); {
		if time.Now().After(deadline) {
			t.Fatalf("%s still marked as stalled", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDiskScanAbandonsBlockedJob(t *testing.T) {
	home := t.TempDir()
	writeDiskFixture(t, home, "a/one", "b/two", "stuck/three")
	release := blockDiskOpen(t, "stuck")
	stuck := filepath.Join(home, "stuck")
	scan := func() diskReport {
		start := time.Now()
		report, err := scanDisk(t.Context(), home, []diskRoot{{home, "personal"}}, func(diskReport) {})
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("scan waited %v on a blocked open", elapsed)
		}
		return report
	}

	report := scan()
	if report.Files != 2 || !slices.Contains(report.Unreadable, stuck) {
		t.Fatalf("blocked job: files=%d unreadable=%v", report.Files, report.Unreadable)
	}
	if !diskPathStalled(stuck) {
		t.Fatal("blocked job not remembered")
	}
	// The next scan skips the path at once instead of adding another walker.
	if report := scan(); report.Files != 2 || !slices.Contains(report.Unreadable, stuck) {
		t.Fatalf("repeat scan: files=%d unreadable=%v", report.Files, report.Unreadable)
	}
	release()
	waitDiskPathReleased(t, stuck)
	if report := scan(); report.Files != 3 || len(report.Unreadable) != 0 {
		t.Fatalf("after the prompt: files=%d unreadable=%v", report.Files, report.Unreadable)
	}
}

func TestDiskScanAbandonsBlockedFork(t *testing.T) {
	home := t.TempDir()
	writeDiskFixture(t, home, "ok/one", "slow/inner/two", "slow/three")
	release := blockDiskOpen(t, "inner")
	dir, err := os.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(dir)
	var info unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &info); err != nil {
		t.Fatal(err)
	}
	folder := &diskFolder{diskEntry: diskEntryForStat(home, &info)}
	scope := &diskScanScope{dev: uint64(info.Dev), slots: make(chan struct{}, 8)}
	scope.slots <- struct{}{}
	walk := diskWalk{ctx: t.Context(), base: home, rootDir: dir, bulk: diskCanReadBulk(dir), folder: folder,
		scope: scope, holding: true, next: time.Now(), sample: func() {}}
	start := time.Now()
	walk.walk(dir, folder, 0, info.Ino)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("walk waited %v on a blocked fork", elapsed)
	}
	slow := filepath.Join(home, "slow")
	// Both subdirectories fork onto free slots. The blocked one keeps what it
	// counted before the open hung.
	if walk.counts.Files < 1 || walk.counts.Files > 2 || !slices.Contains(walk.counts.Unreadable, slow) {
		t.Fatalf("files=%d unreadable=%v", walk.counts.Files, walk.counts.Unreadable)
	}
	if len(scope.slots) != 2 {
		t.Fatalf("%d slots held: the walker and the blocked fork", len(scope.slots))
	}
	release()
	waitDiskPathReleased(t, slow)
	for deadline := time.Now().Add(5 * time.Second); len(scope.slots) != 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("blocked fork kept its slot after the open returned")
		}
	}
}
