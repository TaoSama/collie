package collie

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func (t *TaskFollowup) archiveStarted() bool {
	return t != nil && (!t.ArchivedAt.IsZero() || !t.ArchivingAt.IsZero())
}

func (sp *Super) taskArchiveRecordedLocked(task *TaskFollowup) bool {
	if task == nil {
		return false
	}
	if task.archiveStarted() {
		return true
	}
	_, pending := sp.pendingTaskArchive[task.Path]
	return pending
}

func (sp *Super) recordPendingTaskArchiveLocked(path string, at time.Time) {
	if path == "" {
		return
	}
	if sp.pendingTaskArchive == nil {
		sp.pendingTaskArchive = map[string]time.Time{}
	}
	if prev, ok := sp.pendingTaskArchive[path]; !ok || prev.IsZero() {
		sp.pendingTaskArchive[path] = at
	}
}

func (sp *Super) flushPendingTaskArchives() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if err := sp.flushPendingTaskArchivesLocked(); err != nil {
		log.Printf("persist archived task state: %v", err)
	}
}

func (sp *Super) flushPendingTaskArchivesLocked() error {
	if len(sp.pendingTaskArchive) == 0 {
		return nil
	}
	paths := make([]string, 0, len(sp.pendingTaskArchive))
	for path := range sp.pendingTaskArchive {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return sp.markTasksArchivedLocked(paths, time.Now())
}

// archiveTaskLocked archives a closed task in three recoverable stages:
// persist ArchivingAt, move the Markdown file into tasks/done/, then persist
// ArchivedAt and clear ArchivingAt.
func (sp *Super) archiveTaskLocked(current *TaskFollowup, update TaskUpdate, now time.Time) (*TaskFollowup, error) {
	if current.ClosedAt.IsZero() {
		return nil, taskInvalid("close the task before archiving")
	}
	if update.Version != 0 && current.Version != update.Version {
		return nil, errTaskConflict
	}
	if !current.ArchivedAt.IsZero() {
		view := sp.taskViewLocked(current, now)
		return &view, nil
	}
	_, pending := sp.pendingTaskArchive[current.Path]
	dir := sp.memDir()
	openDisk := filepath.Join(dir, current.Path)
	archiveDisk := filepath.Join(dir, taskArchivePath(current.Path))
	openInfo, openErr := os.Lstat(openDisk)
	archiveInfo, archiveErr := os.Lstat(archiveDisk)
	openMissing := errors.Is(openErr, fs.ErrNotExist)
	archiveMissing := errors.Is(archiveErr, fs.ErrNotExist)
	if openErr != nil && !openMissing {
		return nil, openErr
	}
	if archiveErr != nil && !archiveMissing {
		return nil, archiveErr
	}
	openRegular := openErr == nil && openInfo.Mode().IsRegular()
	archiveRegular := archiveErr == nil && archiveInfo.Mode().IsRegular()

	switch {
	case pending:
		// File was already moved earlier and only final ArchivedAt persistence failed.
	case openMissing && archiveRegular:
		// File is already in tasks/done/; finish persisting ArchivedAt.
	case openRegular && archiveMissing:
		stagedHere := false
		if current.ArchivingAt.IsZero() {
			staged := *current
			staged.ArchivingAt = now
			staged.Version++
			if err := sp.saveTaskLocked(&staged, nil, nil, nil); err != nil {
				return nil, err
			}
			current = sp.st.TaskFollowups[current.Path]
			stagedHere = true
		}
		if err := os.MkdirAll(filepath.Dir(archiveDisk), 0o700); err != nil {
			if stagedHere {
				sp.rollbackTaskArchivingLocked(current)
			}
			return nil, err
		}
		if err := os.Rename(openDisk, archiveDisk); err != nil {
			if stagedHere {
				sp.rollbackTaskArchivingLocked(current)
			}
			return nil, err
		}
	case openMissing && archiveMissing:
		return nil, taskInvalid("task file not found")
	case !openMissing && !archiveMissing:
		return nil, fmt.Errorf("%w: archive file already exists", errTaskConflict)
	default:
		return nil, taskInvalid("task file must be a regular file")
	}

	archivedAt := now
	if pendingAt, ok := sp.pendingTaskArchive[current.Path]; ok && !pendingAt.IsZero() {
		archivedAt = pendingAt
	}
	done := *current
	done.ArchivedAt = archivedAt
	done.ArchivingAt = time.Time{}
	done.Version++
	if err := sp.saveTaskLocked(&done, nil, nil, nil); err != nil {
		sp.recordPendingTaskArchiveLocked(current.Path, archivedAt)
		return nil, err
	}
	delete(sp.pendingTaskArchive, current.Path)
	view := sp.taskViewLocked(&done, now)
	return &view, nil
}

func (sp *Super) rollbackTaskArchivingLocked(current *TaskFollowup) {
	if current == nil || current.ArchivingAt.IsZero() || !current.ArchivedAt.IsZero() {
		return
	}
	reverted := *current
	reverted.ArchivingAt = time.Time{}
	reverted.Version++
	if err := sp.saveTaskLocked(&reverted, nil, nil, nil); err != nil {
		log.Printf("rollback archiving task state %s: %v", current.Path, err)
	}
}

func (sp *Super) saveTaskLocked(task *TaskFollowup, trigger *Trigger, thread *Thread, decision *Entry) error {
	data, err := json.Marshal(task)
	if err != nil {
		return err
	}
	tx, err := sp.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO task_followups(path,data) VALUES(?,?)
		ON CONFLICT(path) DO UPDATE SET data=excluded.data`, task.Path, string(data)); err != nil {
		return err
	}
	if err := sp.persistTriggerLocked(tx, trigger, thread); err != nil {
		return err
	}
	if decision != nil {
		if err := writeStateSeq(tx, sp.st.Seq); err != nil {
			return err
		}
		if err := writeEntry(tx, decision); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if sp.st.TaskFollowups == nil {
		sp.st.TaskFollowups = map[string]*TaskFollowup{}
	}
	sp.st.TaskFollowups[task.Path] = task
	if sp.s != nil {
		sp.s.tasksVersion.Add(1)
	}
	if trigger != nil {
		sp.publishTriggerLocked(trigger, thread)
	} else {
		sp.notifySubscribersLocked()
	}
	return nil
}

func (sp *Super) markTasksArchived(paths []string, now time.Time) error {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.markTasksArchivedLocked(paths, now)
}

func (sp *Super) markTasksArchivedLocked(paths []string, now time.Time) error {
	if sp.st == nil || sp.st.TaskFollowups == nil || len(paths) == 0 {
		return nil
	}
	updated := make([]*TaskFollowup, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if _, dup := seen[path]; dup {
			continue
		}
		seen[path] = struct{}{}
		current := sp.st.TaskFollowups[path]
		if current == nil || current.ClosedAt.IsZero() || !current.ArchivedAt.IsZero() {
			delete(sp.pendingTaskArchive, path)
			continue
		}
		archivedAt := now
		if pendingAt, ok := sp.pendingTaskArchive[path]; ok && !pendingAt.IsZero() {
			archivedAt = pendingAt
		}
		next := *current
		next.ArchivedAt = archivedAt
		next.ArchivingAt = time.Time{}
		updated = append(updated, &next)
	}
	if len(updated) == 0 {
		return nil
	}
	if sp.db != nil {
		tx, err := sp.db.Begin()
		if err != nil {
			for _, task := range updated {
				sp.recordPendingTaskArchiveLocked(task.Path, task.ArchivedAt)
			}
			return err
		}
		defer tx.Rollback()
		for _, task := range updated {
			data, err := json.Marshal(task)
			if err != nil {
				for _, u := range updated {
					sp.recordPendingTaskArchiveLocked(u.Path, u.ArchivedAt)
				}
				return err
			}
			if _, err := tx.Exec(`INSERT INTO task_followups(path,data) VALUES(?,?)
				ON CONFLICT(path) DO UPDATE SET data=excluded.data`, task.Path, string(data)); err != nil {
				for _, u := range updated {
					sp.recordPendingTaskArchiveLocked(u.Path, u.ArchivedAt)
				}
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			for _, task := range updated {
				sp.recordPendingTaskArchiveLocked(task.Path, task.ArchivedAt)
			}
			return err
		}
	}
	for _, task := range updated {
		sp.st.TaskFollowups[task.Path] = task
		delete(sp.pendingTaskArchive, task.Path)
	}
	return nil
}

// syncArchivedTasksLocked persists ArchivedAt for any pending archive retries
// and any closed task whose Markdown file is exclusively in tasks/done/ on disk.
func (sp *Super) syncArchivedTasksLocked(now time.Time) {
	if sp.st == nil || len(sp.st.TaskFollowups) == 0 {
		return
	}
	var paths []string
	for path := range sp.pendingTaskArchive {
		paths = append(paths, path)
	}
	dir := sp.memDir()
	for _, task := range sp.st.TaskFollowups {
		if task.ClosedAt.IsZero() || !task.ArchivedAt.IsZero() {
			continue
		}
		if taskArchivedOnDisk(dir, task.Path) {
			paths = append(paths, task.Path)
		}
	}
	if len(paths) > 0 {
		slices.Sort(paths)
		if err := sp.markTasksArchivedLocked(paths, now); err != nil {
			log.Printf("persist archived task state: %v", err)
		}
	}
}

// markArchivedFromDir persists ArchivedAt using directory listings already
// collected by callers such as tasksDigest, avoiding redundant filesystem stat calls.
func (sp *Super) markArchivedFromDir(openNames, doneNames map[string]struct{}, now time.Time) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil || len(sp.st.TaskFollowups) == 0 || (len(doneNames) == 0 && len(sp.pendingTaskArchive) == 0) {
		return
	}
	var paths []string
	for path := range sp.pendingTaskArchive {
		paths = append(paths, path)
	}
	for _, task := range sp.st.TaskFollowups {
		if task.ClosedAt.IsZero() || !task.ArchivedAt.IsZero() {
			continue
		}
		base := filepath.Base(task.Path)
		if _, inDone := doneNames[base]; !inDone {
			continue
		}
		if _, inOpen := openNames[base]; inOpen {
			continue
		}
		paths = append(paths, task.Path)
	}
	if len(paths) > 0 {
		slices.Sort(paths)
		if err := sp.markTasksArchivedLocked(paths, now); err != nil {
			log.Printf("persist archived task state: %v", err)
		}
	}
}
