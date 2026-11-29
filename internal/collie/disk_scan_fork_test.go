package collie

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDiskScanForkMatchesSequentialWalk(t *testing.T) {
	home := t.TempDir()
	for i := range 12 {
		for j := range 6 {
			dir := filepath.Join(home, fmt.Sprintf("branch-%02d", i), fmt.Sprintf("leaf-%d", j))
			if j%3 == 0 {
				dir = filepath.Join(dir, ".ssh")
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "file"), make([]byte, 4096*(i+j+1)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	walk := func(slots chan struct{}) diskUpdate {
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
		walk := diskWalk{
			ctx: t.Context(), base: home, rootDir: dir, bulk: diskCanReadBulk(dir), folder: folder,
			scope: &diskScanScope{dev: uint64(info.Dev), slots: slots}, next: time.Now(), sample: func() {},
		}
		if slots != nil {
			slots <- struct{}{} // The walker's own slot.
		}
		walk.walk(dir, folder, 0, info.Ino)
		if slots != nil && len(slots) != 1 {
			t.Fatalf("%d slots held after the walk", len(slots))
		}
		return walk.update(0, true)
	}

	sequential := walk(nil)
	for range 3 {
		if forked := walk(make(chan struct{}, 4)); !reflect.DeepEqual(forked, sequential) {
			t.Fatalf("forked walk differs\nforked:     %+v\nsequential: %+v", forked, sequential)
		}
	}
	if sequential.counts.Files != 48 {
		t.Fatalf("counted %d public files", sequential.counts.Files)
	}
}
