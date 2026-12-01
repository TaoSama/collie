package collie

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const archiveDeleteCodexID = "38d7f3d4-6dda-405f-9712-31eaed874f33"

func codexDeleteFixture(t *testing.T, home, dir, suffix string) (sessionLifecycle, string) {
	t.Helper()
	dir = filepath.Join(home, dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-2026-12-02T00-00-00-"+archiveDeleteCodexID+".jsonl")
	payload := `{"type":"session_meta","payload":{"id":"` + archiveDeleteCodexID + `"}}` + "\n"
	if suffix == codexZstSuffix {
		compressRollout(t, path, payload)
	} else if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	path += suffix
	return sessionLifecycle{
		Ended:    Ended{Kind: "codex", Session: archiveDeleteCodexID},
		NativeAt: time.Now(),
	}, path
}

func codexDeleteStateFixture(t *testing.T, home, rollout string, archived bool) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	_, err = db.Exec(`CREATE TABLE threads(id TEXT PRIMARY KEY, archived INTEGER, rollout_path TEXT);
		INSERT INTO threads VALUES(?,?,?)`, archiveDeleteCodexID, archived, rollout)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestArchiveDeleteCodexIndexedCompressed(t *testing.T) {
	s := lifecycleFixture(t)
	home := s.codexHome()
	target, file := codexDeleteFixture(t, home, "archived_sessions", codexZstSuffix)
	db := codexDeleteStateFixture(t, home, file[:len(file)-len(codexZstSuffix)], true)
	other := filepath.Join(home, "archived_sessions", "rollout-2026-12-02T00-00-00-38d7f3d4-6dda-405f-9712-31eaed874f34.jsonl")
	if err := os.WriteFile(other, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	size, err := s.archivedCodexSize(t.Context(), target)
	if err != nil || size != info.Size() {
		t.Fatalf("archived size = %d, %v", size, err)
	}
	if err := s.deleteArchivedCodex(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	var remain int
	if err := db.QueryRow("SELECT COUNT(*) FROM threads WHERE id=?", target.Session).Scan(&remain); err != nil || remain != 0 {
		t.Fatalf("target index still exists: %d %v", remain, err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target rollout still exists: %v", err)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "unrelated" {
		t.Fatalf("unrelated rollout changed: %q, %v", b, err)
	}
}

func TestArchiveDeleteCodexPreflightRefusesUnsafeTargets(t *testing.T) {
	for _, name := range []string{"not archived", "restored", "live file", "outside index", "escaped symlink", "writer locked", "invalid id", "sidecar symlink", "sidecar hardlink"} {
		t.Run(name, func(t *testing.T) {
			s := lifecycleFixture(t)
			home := s.codexHome()
			target, file := codexDeleteFixture(t, home, "archived_sessions", "")
			switch name {
			case "not archived":
				target.NativeAt = time.Time{}
			case "restored":
				codexDeleteStateFixture(t, home, file, false)
			case "live file":
				codexDeleteFixture(t, home, "sessions/2026/12/02", "")
			case "outside index":
				codexDeleteStateFixture(t, home, filepath.Join(t.TempDir(), filepath.Base(file)), true)
			case "escaped symlink":
				other := filepath.Join(t.TempDir(), "outside")
				if err := os.Rename(file, other); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, file); err != nil {
					t.Fatal(err)
				}
			case "writer locked":
				dir := filepath.Join(home, "thread-writer-locks")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				lock, err := os.Create(filepath.Join(dir, target.Session+".lock"))
				if err != nil {
					t.Fatal(err)
				}
				if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := lock.Close(); err != nil {
						t.Error(err)
					}
				})
			case "invalid id":
				target.Session = "../" + filepath.Base(file)
			case "sidecar symlink", "sidecar hardlink":
				codexDeleteStateFixture(t, home, file, true)
				outside := filepath.Join(t.TempDir(), "outside")
				if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
					t.Fatal(err)
				}
				link := os.Symlink
				if name == "sidecar hardlink" {
					link = os.Link
				}
				if err := link(outside, filepath.Join(home, "state_5.sqlite-wal")); err != nil {
					t.Fatal(err)
				}
			}
			err := s.deleteArchivedCodex(t.Context(), target)
			if err == nil {
				t.Fatal("unsafe request deleted the fixture")
			}
			if name == "writer locked" && !errors.Is(err, errArchiveOccupied) {
				t.Fatalf("writer lock returned %v", err)
			}
			if _, err := os.Stat(file); err != nil {
				t.Fatalf("unsafe request changed the fixture: %v", err)
			}
		})
	}
}

func TestArchiveDeleteCodexSharedLoadedThreadRefused(t *testing.T) {
	home := startFakeCodexDaemon(t, func(method string, _ json.RawMessage) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		if method != "thread/loaded/list" {
			t.Errorf("unexpected daemon request %q", method)
		}
		return map[string]any{"data": []string{archiveDeleteCodexID}}, nil
	})
	s := &Server{home: home}
	target, file := codexDeleteFixture(t, home, "archived_sessions", "")
	err := s.deleteArchivedCodex(t.Context(), target)
	if !errors.Is(err, errArchiveOccupied) {
		t.Fatalf("shared loaded thread returned %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveDeleteCodexRemovesOnlyTargetHistory(t *testing.T) {
	s := lifecycleFixture(t)
	target, file := codexDeleteFixture(t, s.codexHome(), "archived_sessions", "")
	codexDeleteStateFixture(t, s.codexHome(), file, true)
	historyPath := filepath.Join(s.codexHome(), "thread_history_1.sqlite")
	db, err := sql.Open("sqlite", historyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE thread_turns(thread_id TEXT);
		INSERT INTO thread_turns VALUES(?),('other')`, target.Session); err != nil {
		t.Fatal(err)
	}
	if err := s.deleteArchivedCodex(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := db.QueryRow("SELECT COUNT(*) FROM thread_turns WHERE thread_id='other'").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("unrelated history count: %d %v", rows, err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM thread_turns WHERE thread_id=?", target.Session).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("target history count: %d %v", rows, err)
	}
}

func TestArchiveDeleteCodexRespectsForkReferences(t *testing.T) {
	s := lifecycleFixture(t)
	target, file := codexDeleteFixture(t, s.codexHome(), "archived_sessions", "")
	other := filepath.Join(s.codexHome(), "archived_sessions", "rollout-2026-12-02T00-00-00-38d7f3d4-6dda-405f-9712-31eaed874f34.jsonl")
	payload := `{"type":"session_meta","payload":{"history_base":{"thread_id":"` + target.Session + `"}}}` + "\n"
	if err := os.WriteFile(other, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.deleteArchivedCodex(t.Context(), target); err == nil {
		t.Fatal("deleted a rollout another thread references")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("referenced fixture changed: %v", err)
	}
}

func TestArchiveDeleteCodexCollieAutoArchive(t *testing.T) {
	s := lifecycleFixture(t)
	target, file := codexDeleteFixture(t, s.codexHome(), "sessions/2026/12/02", "")
	target.NativeAt = time.Time{}
	target.ArchivedAt, target.StoppedAt = time.Now(), time.Now()
	target.AutoReason = "stopped"
	codexDeleteStateFixture(t, s.codexHome(), file, false)
	if err := s.deleteArchivedCodex(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("auto-archived rollout still exists: %v", err)
	}
}
