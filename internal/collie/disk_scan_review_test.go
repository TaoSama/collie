package collie

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDiskScanKeepsSensitiveDirectoryBytesAnonymous(t *testing.T) {
	home := t.TempDir()
	sensitive := []string{
		".ssh", ".gnupg", ".credentials", ".aws", ".kube", ".password-store",
		".config/op", "Library/Keychains", "workspace/backup/.SSH",
	}
	var protectedBytes uint64
	for _, path := range sensitive {
		dir := filepath.Join(home, path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "private-filename")
		if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{file, dir} {
			info, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			protectedBytes += newDiskEntry(name, info).Bytes
		}
	}

	assertAnonymous := func(v any) {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range append(sensitive, "private-filename") {
			if strings.Contains(string(raw), name) {
				t.Fatalf("sensitive name %q was serialized", name)
			}
		}
	}
	report, err := scanDisk(t.Context(), home, []diskRoot{{home, "personal"}}, func(p diskReport) { assertAnonymous(p) })
	if err != nil {
		t.Fatal(err)
	}
	assertAnonymous(report)
	if len(report.Groups) != 1 || report.Files != 0 {
		t.Fatalf("sensitive files leaked into the public file count: %+v", report)
	}
	var anonymous func(diskEntry) uint64
	anonymous = func(entry diskEntry) uint64 {
		if entry.Name == "其他" && entry.Path == "" {
			return entry.Bytes
		}
		var total uint64
		for _, child := range entry.Children {
			total += anonymous(child)
		}
		return total
	}
	if got := anonymous(report.Groups[0].diskEntry); got < protectedBytes {
		t.Fatalf("anonymous buckets total %d, want at least %d", got, protectedBytes)
	}

	w := diskWalker{
		report:     diskReport{Home: home},
		categories: []diskGroup{{Category: "personal"}},
		current: &diskFolder{diskEntry: diskEntry{Path: home}, active: &diskFolder{
			private:   true,
			diskEntry: diskEntry{Path: filepath.Join(home, ".ssh"), Bytes: 4096},
			active:    &diskFolder{private: true, diskEntry: diskEntry{Path: "private-filename", Bytes: 8192}},
		}},
	}
	w.skip(filepath.Join(home, ".ssh/private-filename"), fs.ErrPermission, true)
	progress := w.snapshot()
	assertAnonymous(progress)
	if got := anonymous(progress.Groups[0].diskEntry); got != 12288 || progress.Skipped != 1 || len(progress.Unreadable) != 0 {
		t.Fatalf("unexpected active scan: %+v", progress)
	}
}

func TestDiskScanSkipsKnownMountBeforeReading(t *testing.T) {
	realHome := t.TempDir()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(realHome, home); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mount", "normal"} {
		dir := filepath.Join(home, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(root)
	info, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	w := diskWalker{
		ctx: t.Context(), dev: uint64(info.Sys().(*syscall.Stat_t).Dev), next: time.Now().Add(time.Minute),
		mounts:     diskScanMounts{home: home, realHome: realHome, points: map[string]bool{realHome: true, filepath.Join(realHome, "mount"): true}},
		categories: []diskGroup{{Category: "personal"}, {Category: "cache"}},
		report:     diskReport{Home: home},
	}
	w.mounts.homeMount = w.mounts.volume(home)
	w.scanRoot(root, diskRoot{home, "personal"})
	w.scanRoot(root, diskRoot{filepath.Join(home, "mount"), "cache"})
	var named []string
	for _, entry := range w.categories[0].Children {
		if entry.Path != "" {
			named = append(named, entry.Name)
		}
	}
	if w.report.Files != 1 || len(named) != 1 || named[0] != "normal" || w.categories[1].Bytes != 0 {
		t.Fatalf("mount contributed scan entries: %+v", w.categories)
	}
}

func TestDiskScanDeadlinePrefersQueuedFinalSample(t *testing.T) {
	done := make(chan diskScanResult, 1)
	progress := make(chan diskReport, 1)
	progress <- diskReport{Files: 42}
	done <- diskScanResult{report: diskReport{Files: 43, TimedOut: true}}
	if got := diskResultAtDeadline(done, progress, diskReport{}); got.report.Files != 43 || !got.report.TimedOut {
		t.Fatalf("queued final sample was dropped: %+v", got)
	}
	if got := diskResultAtDeadline(done, progress, diskReport{}); got.report.Files != 42 || !got.report.TimedOut || got.report.Elapsed != diskScanLimit.Milliseconds() {
		t.Fatalf("deadline fallback did not take newest progress: %+v", got)
	}
	err := errors.New("filesystem failed")
	done <- diskScanResult{err: err}
	if got := diskResultAtDeadline(done, progress, diskReport{}); !errors.Is(got.err, err) {
		t.Fatalf("queued error was dropped: %v", got.err)
	}
}

func TestDiskScanBoundsHardLinkTable(t *testing.T) {
	w := diskWalker{inodes: make(map[uint64]struct{})}
	for i := uint64(0); i < diskInodeLimit; i++ {
		if !w.countDiskInode(i) {
			t.Fatalf("new inode %d was skipped before the limit", i)
		}
	}
	if w.countDiskInode(1) || w.report.InodeLimit {
		t.Fatal("duplicate inode should be skipped without reaching the limit")
	}
	if w.countDiskInode(diskInodeLimit) || !w.report.InodeLimit || len(w.inodes) != diskInodeLimit {
		t.Fatal("new inode past the limit should stay uncounted and mark the sample partial")
	}
}

func TestDiskScanMapBudgetPrioritizesLargeBranches(t *testing.T) {
	makeChildren := func(n int) []diskEntry {
		return make([]diskEntry, n)
	}
	groups := []diskGroup{
		{Category: "personal", diskEntry: diskEntry{Bytes: 100, Children: []diskEntry{
			{Name: "small", Bytes: 4, Children: makeChildren(16)},
		}}},
		{Category: "cache", diskEntry: diskEntry{Bytes: 90, Children: []diskEntry{
			{Name: "big", Bytes: 90, Children: makeChildren(diskMapEntries - 2)},
		}}},
	}
	limitDiskEntries(groups)
	if len(groups[0].Children[0].Children) != 0 || len(groups[1].Children[0].Children) != diskMapEntries-2 {
		t.Fatal("the heap should retain the larger branch before the smaller one")
	}
}
