package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTaskArchiveActionPersistsBeforeMoveBackWithoutReads(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
	to := from.AddDate(0, 0, 1)

	path := "tasks/review.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# Review task\n")
	changeTask(t, sp, from.Add(time.Hour), TaskUpdate{Path: path, Action: "start"})
	closed := changeTask(t, sp, from.Add(2*time.Hour), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
	})

	// Closing keeps the task immediately visible before archiving.
	before := sp.completedTasks(from, to)
	if len(before) != 1 || before[0].Path != path {
		t.Fatalf("before archive = %+v, want [%s]", before, path)
	}

	// Archive through the Hub API, then move the file back with ZERO reads in between.
	res := call(http.MethodPost, "/api/super/task", TaskUpdate{
		Path: path, Action: "archive", Version: closed.Version,
	})
	if res.Code != http.StatusOK {
		t.Fatalf("archive status = %d body = %s", res.Code, res.Body)
	}
	var archived TaskFollowup
	if err := json.Unmarshal(res.Body.Bytes(), &archived); err != nil {
		t.Fatalf("decode archive response: %v", err)
	}
	if archived.ArchivedAt.IsZero() || !archived.ArchivingAt.IsZero() {
		t.Fatalf("archive response timestamps = archived:%v archiving:%v", archived.ArchivedAt, archived.ArchivingAt)
	}
	archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
	if _, err := os.Stat(archiveDisk); err != nil {
		t.Fatalf("archive file missing after hub archive: %v", err)
	}
	if _, err := os.Stat(openDisk); !os.IsNotExist(err) {
		t.Fatalf("open file still exists after hub archive: err=%v", err)
	}

	// Move back immediately without any completed/delivery/tick reads first.
	if err := os.Rename(archiveDisk, openDisk); err != nil {
		t.Fatal(err)
	}
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("moved-back archived task resurrected in completedTasks: %+v", got)
	}
	sp.mu.Lock()
	if key := sp.taskDeliveryKeyLocked(path); key != "" {
		sp.mu.Unlock()
		t.Fatalf("moved-back archived task still resolved delivery key %q", key)
	}
	sp.mu.Unlock()
	if closedFiles, err := sp.recentClosedTasks(from.Add(3 * time.Hour)); err != nil || len(closedFiles) != 0 {
		t.Fatalf("moved-back archived task appeared in recentClosedTasks: files=%+v err=%v", closedFiles, err)
	}

	// Reload from SQLite and confirm exclusion persists across restart.
	reloaded := restoreTasks(t, sp.db)
	if persisted := reloaded.TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() {
		t.Fatalf("persisted archive state = %+v", persisted)
	}
	sp.mu.Lock()
	sp.st.TaskFollowups = reloaded.TaskFollowups
	sp.mu.Unlock()
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("after reload moved-back task resurrected: %+v", got)
	}
}

func TestTaskArchiveStageFailureAndMoveBackRecovery(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
	to := from.AddDate(0, 0, 1)

	path := "tasks/staged-fail.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# Staged failure\n")
	changeTask(t, sp, from.Add(time.Hour), TaskUpdate{Path: path, Action: "start"})
	changeTask(t, sp, from.Add(2*time.Hour), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
	})

	// Stage 1 DB failure: reject all updates -> archive errors without moving the file.
	if _, err := sp.db.Exec(`CREATE TRIGGER deny_all_task_updates BEFORE UPDATE ON task_followups
		BEGIN SELECT RAISE(ABORT, 'stage1 denied'); END`); err != nil {
		t.Fatal(err)
	}
	res := call(http.MethodPost, "/api/super/task", TaskUpdate{Path: path, Action: "archive"})
	if res.Code == http.StatusOK {
		t.Fatalf("stage 1 failure unexpectedly succeeded: %s", res.Body)
	}
	if _, err := os.Stat(openDisk); err != nil {
		t.Fatalf("open file moved despite stage 1 failure: %v", err)
	}
	if got := sp.completedTasks(from, to); len(got) != 1 || got[0].Path != path {
		t.Fatalf("task disappeared from completedTasks after stage 1 failure: %+v", got)
	}
	if _, err := sp.db.Exec(`DROP TRIGGER deny_all_task_updates`); err != nil {
		t.Fatal(err)
	}

	// Stage 3 DB failure: allow ArchivingAt (stage 1) and move (stage 2), reject ArchivedAt (stage 3).
	if _, err := sp.db.Exec(`CREATE TRIGGER deny_archived_at BEFORE UPDATE ON task_followups
		WHEN NEW.data LIKE '%"archived_at"%'
		BEGIN SELECT RAISE(ABORT, 'stage3 denied'); END`); err != nil {
		t.Fatal(err)
	}
	res = call(http.MethodPost, "/api/super/task", TaskUpdate{Path: path, Action: "archive"})
	if res.Code == http.StatusOK {
		t.Fatalf("stage 3 failure unexpectedly succeeded: %s", res.Body)
	}
	archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
	if _, err := os.Stat(archiveDisk); err != nil {
		t.Fatalf("stage 2 did not move file to archive: %v", err)
	}
	// While still in tasks/done/, completedTasks lists the archive path.
	if got := sp.completedTasks(from, to); len(got) != 1 || got[0].Path != taskArchivePath(path) {
		t.Fatalf("in-done task missing while stage 3 pending: %+v", got)
	}

	// Move back to tasks/ while stage 3 DB write is still failing.
	if err := os.Rename(archiveDisk, openDisk); err != nil {
		t.Fatal(err)
	}
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("moved-back task resurrected while stage 3 failed: %+v", got)
	}

	// Even a fresh restart before DB recovery sees durable ArchivingAt and excludes the moved-back file.
	restarted := &Super{dir: sp.dir, db: sp.db, st: restoreTasks(t, sp.db)}
	if persisted := restarted.st.TaskFollowups[path]; persisted == nil || persisted.ArchivingAt.IsZero() || !persisted.ArchivedAt.IsZero() {
		t.Fatalf("reloaded stage 1 state = %+v, want ArchivingAt set and ArchivedAt zero", persisted)
	}
	if got := restarted.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("after restart before DB recovery, moved-back task resurrected: %+v", got)
	}

	// Drop the trigger: next normal read heals ArchivedAt in SQLite even though tasks/done/ is gone.
	if _, err := sp.db.Exec(`DROP TRIGGER deny_archived_at`); err != nil {
		t.Fatal(err)
	}
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("after DB recovery, moved-back task resurrected: %+v", got)
	}
	if persisted := restoreTasks(t, sp.db).TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() {
		t.Fatalf("recovered SQLite state = %+v, want ArchivedAt set and ArchivingAt cleared", persisted)
	}
}

func TestExternalArchiveDBWriteFailureThenMoveBackRecovery(t *testing.T) {
	sp, _, _ := newPendingTestEnv(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
	to := from.AddDate(0, 0, 1)

	path := "tasks/external-fail.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# External archive fail\n")
	changeTask(t, sp, from.Add(time.Hour), TaskUpdate{Path: path, Action: "start"})
	changeTask(t, sp, from.Add(2*time.Hour), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
	})

	// External move into tasks/done/ followed by SQLite trigger rejecting archive UPDATE.
	archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
	if err := os.MkdirAll(filepath.Dir(archiveDisk), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(openDisk, archiveDisk); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.db.Exec(`CREATE TRIGGER deny_archive_update BEFORE UPDATE ON task_followups
		BEGIN SELECT RAISE(ABORT, 'archive update denied'); END`); err != nil {
		t.Fatal(err)
	}

	sp.mu.Lock()
	writeErr := sp.markTasksArchivedLocked([]string{path}, from.Add(3*time.Hour))
	memArchived := sp.st.TaskFollowups[path].ArchivedAt
	sp.mu.Unlock()
	if writeErr == nil || !memArchived.IsZero() {
		t.Fatalf("expected DB error without setting memory ArchivedAt: err=%v at=%v", writeErr, memArchived)
	}

	// Move the file back to tasks/ BEFORE DB recovers.
	if err := os.Rename(archiveDisk, openDisk); err != nil {
		t.Fatal(err)
	}
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("moved-back task resurrected while DB still rejecting archive update: %+v", got)
	}

	// Restore DB: sync and normal read must persist ArchivedAt even though tasks/done/ no longer exists.
	if _, err := sp.db.Exec(`DROP TRIGGER deny_archive_update`); err != nil {
		t.Fatal(err)
	}
	sp.mu.Lock()
	sp.syncArchivedTasksLocked(from.Add(4 * time.Hour))
	sp.mu.Unlock()

	if persisted := restoreTasks(t, sp.db).TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() {
		t.Fatalf("ArchivedAt not persisted after DB recovery when file moved back: %+v", persisted)
	}
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("after DB recovery and move-back, task resurrected: %+v", got)
	}
}

func TestTaskArchiveRetryAfterInterruptedStage1(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	path := "tasks/interrupted.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# Interrupted archive\n")
	changeTask(t, sp, now, TaskUpdate{Path: path, Action: "start"})
	closed := changeTask(t, sp, now.Add(time.Minute), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
	})

	// Simulate crash right after Stage 1 persisted ArchivingAt, before move ran.
	sp.mu.Lock()
	staged := *sp.st.TaskFollowups[path]
	staged.ArchivingAt = now.Add(2 * time.Minute)
	if err := sp.saveTaskLocked(&staged, nil, nil, nil); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	sp.mu.Unlock()

	// Retrying archive with the closed version finishes moving the file and persists ArchivedAt.
	res := call(http.MethodPost, "/api/super/task", TaskUpdate{Path: path, Action: "archive", Version: closed.Version})
	if res.Code != http.StatusOK {
		t.Fatalf("retry archive = %d %s", res.Code, res.Body)
	}
	archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
	if _, err := os.Stat(archiveDisk); err != nil {
		t.Fatalf("archive file missing after retry: %v", err)
	}
	if _, err := os.Stat(openDisk); !os.IsNotExist(err) {
		t.Fatalf("open file still present after retry: err=%v", err)
	}
	if persisted := restoreTasks(t, sp.db).TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() || persisted.Version != closed.Version {
		t.Fatalf("persisted task after retry = %+v", persisted)
	}
}

func TestTaskArchiveDoesNotOverwriteConcurrentDestination(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	path := "tasks/concurrent.md"
	const openBody = "# Task\n"
	const existingArchiveBody = "# Existing archive from another writer\n"
	openDisk := writeTaskProjectFixture(t, sp, path, openBody)
	changeTask(t, sp, now, TaskUpdate{Path: path, Action: "start"})
	closed := changeTask(t, sp, now.Add(time.Minute), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone,
	})

	// Hold the sole SQLite connection so archive passes initial Lstat and blocks at Stage 1 DB write.
	ctx := context.Background()
	conn, err := sp.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	baseWaits := sp.db.Stats().WaitCount
	doneCh := make(chan int, 1)
	go func() {
		res := call(http.MethodPost, "/api/super/task", TaskUpdate{Path: path, Action: "archive", Version: closed.Version})
		doneCh <- res.Code
	}()

	deadline := time.Now().Add(3 * time.Second)
	for sp.db.Stats().WaitCount == baseWaits {
		if time.Now().After(deadline) {
			_, _ = conn.ExecContext(ctx, `ROLLBACK`)
			t.Fatal("archive request did not block waiting for SQLite connection")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Concurrent external writer creates the destination file before Stage 1 commits.
	archiveDisk := writeTaskProjectFixture(t, sp, taskArchivePath(path), existingArchiveBody)
	if _, err := conn.ExecContext(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	if code := <-doneCh; code != http.StatusConflict {
		t.Fatalf("archive status = %d, want %d", code, http.StatusConflict)
	}
	gotArchive, err := os.ReadFile(archiveDisk)
	if err != nil || string(gotArchive) != existingArchiveBody {
		t.Fatalf("destination overwritten: body=%q err=%v", string(gotArchive), err)
	}
	gotOpen, err := os.ReadFile(openDisk)
	if err != nil || string(gotOpen) != openBody {
		t.Fatalf("source damaged: body=%q err=%v", string(gotOpen), err)
	}
	if persisted := restoreTasks(t, sp.db).TaskFollowups[path]; persisted == nil || !persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() || persisted.Version != closed.Version {
		t.Fatalf("persisted state after conflict = %+v, want unarchived version %d", persisted, closed.Version)
	}
}

func TestExternalArchiveObservedWriteFailurePersistsAcrossRestart(t *testing.T) {
	sp, _, _ := newPendingTestEnv(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
	to := from.AddDate(0, 0, 1)

	path := "tasks/ext-restart.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# External restart\n")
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
	if _, err := sp.db.Exec(`CREATE TRIGGER deny_ext_archive BEFORE UPDATE ON task_followups
		BEGIN SELECT RAISE(ABORT, 'ext archive denied'); END`); err != nil {
		t.Fatal(err)
	}

	// Real completedTasks observes the archived file while SQLite rejects UPDATE.
	if got := sp.completedTasks(from, to); len(got) != 1 || got[0].Path != taskArchivePath(path) {
		t.Fatalf("observed archived task = %+v", got)
	}
	if err := os.Rename(archiveDisk, openDisk); err != nil {
		t.Fatal(err)
	}
	if got := sp.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("same-process moved-back task resurrected: %+v", got)
	}

	// Drop trigger and start a brand-new Super without letting old sp sync again.
	if _, err := sp.db.Exec(`DROP TRIGGER deny_ext_archive`); err != nil {
		t.Fatal(err)
	}
	restarted, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.db.Close()

	if got := restarted.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("new Super resurrected moved-back task: %+v", got)
	}
	if persisted := restoreTasks(t, restarted.db).TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() {
		t.Fatalf("new Super did not persist ArchivedAt: %+v", persisted)
	}
	if _, err := os.Stat(restarted.pendingTaskArchivesPath()); !os.IsNotExist(err) {
		t.Fatalf("pending archive journal not cleaned up: err=%v", err)
	}
}

func TestTaskArchiveRetryAfterFinalWriteAndRestart(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, tz)
	to := from.AddDate(0, 0, 1)

	path := "tasks/stage3-restart.md"
	openDisk := writeTaskProjectFixture(t, sp, path, "# Stage3 restart\n")
	started := changeTask(t, sp, from.Add(time.Hour), TaskUpdate{Path: path, Action: "start"})
	closed := changeTask(t, sp, from.Add(2*time.Hour), TaskUpdate{
		Path: path, Action: "close", Detail: "done", Outcome: taskOutcomeDone, Version: started.Version,
	})

	if _, err := sp.db.Exec(`CREATE TRIGGER deny_final_archived_at BEFORE UPDATE ON task_followups
		WHEN NEW.data LIKE '%"archived_at"%'
		BEGIN SELECT RAISE(ABORT, 'final stage denied'); END`); err != nil {
		t.Fatal(err)
	}
	res := call(http.MethodPost, "/api/super/task", TaskUpdate{Path: path, Action: "archive", Version: closed.Version})
	if res.Code < 500 {
		t.Fatalf("expected 5xx on final stage failure, got %d %s", res.Code, res.Body)
	}
	archiveDisk := filepath.Join(sp.memDir(), taskArchivePath(path))
	if err := os.Rename(archiveDisk, openDisk); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.db.Exec(`DROP TRIGGER deny_final_archived_at`); err != nil {
		t.Fatal(err)
	}

	// Start a brand-new Super: startup automatically converges ArchivingAt -> ArchivedAt.
	restarted, err := newSuper(sp.s, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.db.Close()

	if got := restarted.completedTasks(from, to); len(got) != 0 {
		t.Fatalf("restarted completedTasks resurrected task: %+v", got)
	}
	persisted := restoreTasks(t, restarted.db).TaskFollowups[path]
	if persisted == nil || persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() || persisted.Version != closed.Version {
		t.Fatalf("restarted SQLite state = %+v, want ArchivedAt set, ArchivingAt zero, version %d", persisted, closed.Version)
	}

	// Replaying the original archive request with closed.Version succeeds idempotently without re-moving openDisk.
	replayed, err := restarted.updateTaskAt(TaskUpdate{Path: path, Action: "archive", Version: closed.Version}, from.Add(3*time.Hour))
	if err != nil || replayed.ArchivedAt.IsZero() || replayed.Version != closed.Version {
		t.Fatalf("replayed archive = %+v err=%v", replayed, err)
	}
	if _, err := os.Stat(openDisk); err != nil {
		t.Fatalf("idempotent replay touched moved-back open file: %v", err)
	}
	if _, err := restarted.updateTaskAt(TaskUpdate{Path: path, Action: "archive", Version: started.Version}, from.Add(3*time.Hour)); err == nil {
		t.Fatal("stale pre-close version unexpectedly succeeded")
	}
}
