package collie

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTaskArchiveCrossFSConcurrentSourceReplacementPreservesNewFile(t *testing.T) {
	t.Run("staged-takeover-preserves-replacement", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "tasks", "replace.md")
		dst := filepath.Join(dir, "tasks", "done", "replace.md")
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		const oldBody = "# source\n"
		const newBody = "# latest edit\n"
		if err := os.WriteFile(src, []byte(oldBody), 0o600); err != nil {
			t.Fatal(err)
		}

		// Take over src atomically, simulate concurrent replacement of src before
		// cross-FS publish completes, then verify only the owned staging file is removed.
		staged, err := takeOverSourceFile(src)
		if err != nil {
			t.Fatal(err)
		}
		tmpNew := filepath.Join(filepath.Dir(src), ".new-edit.tmp")
		if err := os.WriteFile(tmpNew, []byte(newBody), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmpNew, src); err != nil {
			t.Fatal(err)
		}
		if err := copyAndPublishExclusive(staged, dst); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(staged); err != nil {
			t.Fatal(err)
		}

		gotSrc, err := os.ReadFile(src)
		if err != nil || string(gotSrc) != newBody {
			t.Fatalf("concurrent replacement lost: body=%q err=%v", string(gotSrc), err)
		}
		gotDst, err := os.ReadFile(dst)
		if err != nil || string(gotDst) != oldBody {
			t.Fatalf("archived destination = %q err=%v, want %q", string(gotDst), err, oldBody)
		}
		if _, err := os.Stat(staged); !os.IsNotExist(err) {
			t.Fatalf("staging file leaked: err=%v", err)
		}
	})

	t.Run("staged-conflict-restores-source-without-overwriting-destination", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "tasks", "conflict.md")
		dst := filepath.Join(dir, "tasks", "done", "conflict.md")
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		const srcBody = "# source\n"
		const competingBody = "# competing writer\n"
		if err := os.WriteFile(src, []byte(srcBody), 0o600); err != nil {
			t.Fatal(err)
		}
		staged, err := takeOverSourceFile(src)
		if err != nil {
			t.Fatal(err)
		}
		// Competing writer creates destination before publish.
		if err := os.WriteFile(dst, []byte(competingBody), 0o600); err != nil {
			t.Fatal(err)
		}
		err = copyAndPublishExclusive(staged, dst)
		if !errors.Is(err, errTaskConflict) {
			t.Fatalf("publish err = %v, want %v", err, errTaskConflict)
		}
		restoreStagedSource(staged, src)

		gotDst, err := os.ReadFile(dst)
		if err != nil || string(gotDst) != competingBody {
			t.Fatalf("destination overwritten: %q err=%v", string(gotDst), err)
		}
		gotSrc, err := os.ReadFile(src)
		if err != nil || string(gotSrc) != srcBody {
			t.Fatalf("source not restored: %q err=%v", string(gotSrc), err)
		}
	})

	t.Run("real-exdev-http-archive-preserves-concurrent-source-replacement", func(t *testing.T) {
		if _, err := os.Stat("/dev/shm"); err != nil {
			t.Skip("/dev/shm unavailable")
		}
		sp, _, call := newPendingTestEnv(t)
		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

		// Put tasks/done on /dev/shm so Link returns EXDEV when /dev/shm is a separate mount.
		shmDone, err := os.MkdirTemp("/dev/shm", "collie-archive-exdev-*")
		if err != nil {
			t.Skipf("cannot create tmpfs dir: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(shmDone) })

		tasksDir := filepath.Join(sp.memDir(), "tasks")
		if err := os.MkdirAll(tasksDir, 0o700); err != nil {
			t.Fatal(err)
		}
		doneLink := filepath.Join(tasksDir, "done")
		_ = os.RemoveAll(doneLink)
		if err := os.Symlink(shmDone, doneLink); err != nil {
			t.Fatal(err)
		}

		path := "tasks/cross-vol.md"
		openDisk := filepath.Join(sp.memDir(), path)
		payload := append([]byte("# source\n"), bytes.Repeat([]byte("a"), 8<<20)...)
		if err := os.WriteFile(openDisk, payload, 0o600); err != nil {
			t.Fatal(err)
		}
		probeDst := filepath.Join(doneLink, ".exdev-probe")
		linkErr := os.Link(openDisk, probeDst)
		_ = os.Remove(probeDst)
		if !errors.Is(linkErr, syscall.EXDEV) {
			t.Skipf("test temp dir and /dev/shm are on the same filesystem (link err=%v)", linkErr)
		}

		changeTask(t, sp, now, TaskUpdate{Path: path, Action: "start"})
		closed := changeTask(t, sp, now.Add(time.Minute), TaskUpdate{
			Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
		})

		const newBody = "# latest edit\n"
		replaced := make(chan error, 1)
		stopWatch := make(chan struct{})
		go func() {
			defer close(replaced)
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				select {
				case <-stopWatch:
					return
				default:
				}
				entries, err := os.ReadDir(shmDone)
				if err == nil && len(entries) > 0 {
					tmp := filepath.Join(tasksDir, ".concurrent-new.tmp")
					if err := os.WriteFile(tmp, []byte(newBody), 0o600); err != nil {
						replaced <- err
						return
					}
					replaced <- os.Rename(tmp, openDisk)
					return
				}
				time.Sleep(time.Millisecond)
			}
		}()

		res := call(http.MethodPost, "/api/super/task", TaskUpdate{
			Path: path, Action: "archive", Version: closed.Version,
		})
		close(stopWatch)
		if err := <-replaced; err != nil {
			t.Fatalf("concurrent replacement failed: %v", err)
		}
		if res.Code != http.StatusOK {
			t.Fatalf("cross-FS archive = %d %s", res.Code, res.Body)
		}
		gotDst, err := os.ReadFile(filepath.Join(doneLink, "cross-vol.md"))
		if err != nil || !bytes.HasPrefix(gotDst, []byte("# source\n")) || len(gotDst) != len(payload) {
			t.Fatalf("archived cross-FS body len=%d err=%v, want %d", len(gotDst), err, len(payload))
		}
		gotSrc, err := os.ReadFile(openDisk)
		if err != nil || string(gotSrc) != newBody {
			t.Fatalf("concurrent replacement at src lost: body=%q err=%v", string(gotSrc), err)
		}
		for _, dir := range []string{tasksDir, shmDone} {
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.Contains(e.Name(), ".archiving-") || strings.Contains(e.Name(), ".staging-") {
					t.Fatalf("leaked staging file %s in %s", e.Name(), dir)
				}
			}
		}
	})
}

func TestTaskArchiveRecoversInterruptedHardLinkAndRejectsCompetingFile(t *testing.T) {
	t.Run("restart-auto-recovers-same-inode-link", func(t *testing.T) {
		sp, _, _ := newPendingTestEnv(t)
		tz := time.FixedZone("UTC+8", 8*3600)
		from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
		to := from.AddDate(0, 0, 1)

		path := "tasks/interrupted-link.md"
		openDisk := writeTaskProjectFixture(t, sp, path, "# Interrupted link\n")
		changeTask(t, sp, from.Add(time.Hour), TaskUpdate{Path: path, Action: "start"})
		closed := changeTask(t, sp, from.Add(2*time.Hour), TaskUpdate{
			Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
		})

		// Persist Stage 1 ArchivingAt, then create hard link without removing src.
		sp.mu.Lock()
		staged := *sp.st.TaskFollowups[path]
		staged.ArchivingAt = from.Add(2*time.Hour + time.Minute)
		if err := sp.saveTaskLocked(&staged, nil, nil, nil); err != nil {
			sp.mu.Unlock()
			t.Fatal(err)
		}
		sp.mu.Unlock()

		archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
		if err := os.MkdirAll(filepath.Dir(archiveDisk), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(openDisk, archiveDisk); err != nil {
			t.Fatal(err)
		}

		// Close old DB and boot a new Super: startup finishes link cleanup and persists ArchivedAt.
		if err := sp.db.Close(); err != nil {
			t.Fatal(err)
		}
		restarted, err := newSuper(sp.s, sp.dir)
		if err != nil {
			t.Fatal(err)
		}
		defer restarted.db.Close()

		if _, err := os.Stat(openDisk); !os.IsNotExist(err) {
			t.Fatalf("redundant source link still present after restart: err=%v", err)
		}
		if got := restarted.completedTasks(from, to); len(got) != 1 || got[0].Path != taskArchivePath(path) {
			t.Fatalf("completedTasks after restart = %+v, want [%s]", got, taskArchivePath(path))
		}
		persisted := restoreTasks(t, restarted.db).TaskFollowups[path]
		if persisted == nil || persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() || persisted.Version != closed.Version {
			t.Fatalf("persisted state = %+v", persisted)
		}

		// Two consecutive archive replays with closed.Version both succeed idempotently.
		for i := range 2 {
			replayed, err := restarted.updateTaskAt(TaskUpdate{
				Path: path, Action: "archive", Version: closed.Version,
			}, from.Add(3*time.Hour))
			if err != nil || replayed.ArchivedAt.IsZero() {
				t.Fatalf("replay #%d = %+v err=%v", i+1, replayed, err)
			}
		}
	})

	t.Run("direct-retry-completes-same-inode-link-before-sync", func(t *testing.T) {
		sp, _, call := newPendingTestEnv(t)
		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

		path := "tasks/direct-link.md"
		openDisk := writeTaskProjectFixture(t, sp, path, "# Direct link retry\n")
		changeTask(t, sp, now, TaskUpdate{Path: path, Action: "start"})
		closed := changeTask(t, sp, now.Add(time.Minute), TaskUpdate{
			Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
		})

		sp.mu.Lock()
		staged := *sp.st.TaskFollowups[path]
		staged.ArchivingAt = now.Add(2 * time.Minute)
		if err := sp.saveTaskLocked(&staged, nil, nil, nil); err != nil {
			sp.mu.Unlock()
			t.Fatal(err)
		}
		sp.mu.Unlock()

		archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
		if err := os.MkdirAll(filepath.Dir(archiveDisk), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(openDisk, archiveDisk); err != nil {
			t.Fatal(err)
		}

		res := call(http.MethodPost, "/api/super/task", TaskUpdate{
			Path: path, Action: "archive", Version: closed.Version,
		})
		if res.Code != http.StatusOK {
			t.Fatalf("direct retry status = %d %s", res.Code, res.Body)
		}
		if _, err := os.Stat(openDisk); !os.IsNotExist(err) {
			t.Fatalf("open link still present after retry: err=%v", err)
		}
	})

	t.Run("competing-distinct-inode-still-returns-409", func(t *testing.T) {
		sp, _, call := newPendingTestEnv(t)
		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

		path := "tasks/competing-inode.md"
		const srcBody = "# Source\n"
		const dstBody = "# Independent destination\n"
		openDisk := writeTaskProjectFixture(t, sp, path, srcBody)
		archiveDisk := writeTaskProjectFixture(t, sp, taskArchivePath(path), dstBody)
		changeTask(t, sp, now, TaskUpdate{Path: path, Action: "start"})
		closed := changeTask(t, sp, now.Add(time.Minute), TaskUpdate{
			Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
		})

		sp.mu.Lock()
		staged := *sp.st.TaskFollowups[path]
		staged.ArchivingAt = now.Add(2 * time.Minute)
		if err := sp.saveTaskLocked(&staged, nil, nil, nil); err != nil {
			sp.mu.Unlock()
			t.Fatal(err)
		}
		sp.syncArchivedTasksLocked(now.Add(3 * time.Minute))
		sp.mu.Unlock()

		res := call(http.MethodPost, "/api/super/task", TaskUpdate{
			Path: path, Action: "archive", Version: closed.Version,
		})
		if res.Code != http.StatusConflict {
			t.Fatalf("competing distinct inode status = %d, want 409 (%s)", res.Code, res.Body)
		}
		if b, err := os.ReadFile(openDisk); err != nil || string(b) != srcBody {
			t.Fatalf("source damaged: %q err=%v", string(b), err)
		}
		if b, err := os.ReadFile(archiveDisk); err != nil || string(b) != dstBody {
			t.Fatalf("destination damaged: %q err=%v", string(b), err)
		}
	})
}

func TestExternalArchiveDualWriteFailureReportsErrorAndRetriesJournal(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
	to := from.AddDate(0, 0, 1)

	path := "tasks/dual-fail.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# Dual write failure\n")
	changeTask(t, sp, from.Add(time.Hour), TaskUpdate{Path: path, Action: "start"})
	changeTask(t, sp, from.Add(2*time.Hour), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
	})

	archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
	if err := os.MkdirAll(filepath.Dir(archiveDisk), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(openDisk, archiveDisk); err != nil {
		t.Fatal(err)
	}

	// Block BOTH SQLite archived_at updates AND the retry journal path (occupied by a directory).
	if _, err := sp.db.Exec(`CREATE TRIGGER deny_dual_archive BEFORE UPDATE ON task_followups
		WHEN NEW.data LIKE '%"archived_at"%'
		BEGIN SELECT RAISE(ABORT, 'sqlite archive denied'); END`); err != nil {
		t.Fatal(err)
	}
	journalPath := sp.pendingTaskArchivesPath()
	if err := os.Mkdir(journalPath, 0o700); err != nil {
		t.Fatal(err)
	}

	params := url.Values{"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}}
	res := call(http.MethodGet, "/api/super/tasks/completed?"+params.Encode(), nil)
	if res.Code < 500 {
		t.Fatalf("dual-write failure silently returned %d: %s", res.Code, res.Body)
	}
	if _, _, _, err := sp.taskDeliverySnapshot(taskArchivePath(path)); !errors.Is(err, errTaskArchivePersist) {
		t.Fatalf("taskDeliverySnapshot err = %v, want %v", err, errTaskArchivePersist)
	}
	if _, err := sp.recentClosedTasks(from.Add(3 * time.Hour)); !errors.Is(err, errTaskArchivePersist) {
		t.Fatalf("recentClosedTasks err = %v, want %v", err, errTaskArchivePersist)
	}

	// Move file back to tasks/ while SQLite is still rejecting writes, then unblock ONLY the journal path.
	if err := os.Rename(archiveDisk, openDisk); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(journalPath); err != nil {
		t.Fatal(err)
	}

	// Next read retries saving the dirty journal even though path is already in memory and moved back.
	res = call(http.MethodGet, "/api/super/tasks/completed?"+params.Encode(), nil)
	var body struct{ Tasks []completedTask }
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &body) != nil || len(body.Tasks) != 0 {
		t.Fatalf("after journal recovery = %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(journalPath); err != nil {
		t.Fatalf("retried journal file not persisted on disk: %v", err)
	}

	// Now unblock SQLite and restart into a brand-new Super without letting old sp sync again.
	if _, err := sp.db.Exec(`DROP TRIGGER deny_dual_archive`); err != nil {
		t.Fatal(err)
	}
	if err := sp.db.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.db.Close()

	if got := restarted.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("restarted Super resurrected moved-back task: %+v", got)
	}
	if persisted := restoreTasks(t, restarted.db).TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() {
		t.Fatalf("restarted SQLite state missing ArchivedAt: %+v", persisted)
	}
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("journal file not cleaned up after SQLite recovery: err=%v", err)
	}
}
