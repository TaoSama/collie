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

func TestDiskScanDarwinBulkMatchesStatAcrossBatches(t *testing.T) {
	home := t.TempDir()
	for i := range 1000 {
		path := filepath.Join(home, fmt.Sprintf("sample-%04d", i))
		var data []byte
		if i%100 == 0 {
			data = []byte("allocated")
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	nested := filepath.Join(home, "分支", ".ssh")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "private"), []byte("allocated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(home, "outside")); err != nil {
		t.Fatal(err)
	}

	read := func(bulk bool) diskUpdate {
		dir, err := os.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		defer closeDiskDir(dir)
		if bulk && !diskCanReadBulk(dir) {
			t.Skip("requires APFS")
		}
		var info unix.Stat_t
		if err := unix.Fstat(int(dir.Fd()), &info); err != nil {
			t.Fatal(err)
		}
		folder := &diskFolder{diskEntry: diskEntryForStat(home, &info)}
		walk := diskWalk{
			ctx: t.Context(), base: home, rootDir: dir, bulk: bulk, folder: folder,
			scope: &diskScanScope{dev: uint64(info.Dev)}, next: time.Now(), sample: func() {},
		}
		walk.walk(dir, folder, 0, info.Ino)
		return walk.update(0, true)
	}

	bulk, stat := read(true), read(false)
	if bulk.counts.Files != 1000 || !reflect.DeepEqual(bulk, stat) {
		t.Fatalf("bulk and stat reports differ\nbulk: %+v\nstat: %+v", bulk, stat)
	}
}

func TestDiskScanDarwinPathCheckAndDatalessDirectories(t *testing.T) {
	home := t.TempDir()
	child := filepath.Join(home, "placeholder")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "file"), []byte("allocated"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(root)
	dir, err := os.Open(child)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDiskDir(dir)
	if !diskDirAtPath(root, dir, "placeholder") || diskDirAtPath(root, dir, "other") {
		t.Fatal("kernel path check does not match the opened directory")
	}

	var info unix.Stat_t
	if err := unix.Fstat(int(root.Fd()), &info); err != nil {
		t.Fatal(err)
	}
	folder := &diskFolder{diskEntry: diskEntryForStat(home, &info)}
	walk := diskWalk{ctx: t.Context(), base: home, rootDir: root, folder: folder,
		scope: &diskScanScope{dev: uint64(info.Dev)}, next: time.Now(), sample: func() {}}
	var stat unix.Stat_t
	if err := unix.Fstatat(int(root.Fd()), "placeholder", &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.Fatal(err)
	}
	stat.Flags |= unix.SF_DATALESS
	walk.collectChild(root, folder, 0, "placeholder", &stat)
	if walk.counts.Files != 0 || len(folder.Children) != 0 {
		t.Fatalf("listed a dataless directory: files=%d children=%+v", walk.counts.Files, folder.Children)
	}
}
