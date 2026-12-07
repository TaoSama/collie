package collie

import (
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

	// Simulate crash right after Stage 1 persisted ArchivingAt, before os.Rename ran.
	sp.mu.Lock()
	staged := *sp.st.TaskFollowups[path]
	staged.ArchivingAt = now.Add(2 * time.Minute)
	staged.Version = closed.Version + 1
	if err := sp.saveTaskLocked(&staged, nil, nil, nil); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	sp.mu.Unlock()

	// Retrying archive finishes moving the file and persists ArchivedAt.
	res := call(http.MethodPost, "/api/super/task", TaskUpdate{Path: path, Action: "archive"})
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
	if persisted := restoreTasks(t, sp.db).TaskFollowups[path]; persisted == nil || persisted.ArchivedAt.IsZero() || !persisted.ArchivingAt.IsZero() {
		t.Fatalf("persisted task after retry = %+v", persisted)
	}
}
