package collie

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

const pendingTaskArchivesFile = "pending-task-archives.json"

type pendingArchiveStore struct {
	loaded bool
	items  map[string]time.Time
}

func (t *TaskFollowup) archiveStarted() bool {
	return t != nil && (!t.ArchivedAt.IsZero() || !t.ArchivingAt.IsZero())
}

func (sp *Super) pendingTaskArchivesPath() string {
	if sp.dir == "" {
		return ""
	}
	return filepath.Join(sp.dir, pendingTaskArchivesFile)
}

func (sp *Super) ensurePendingTaskArchivesLoadedLocked() {
	if sp.pendingTaskArchive.loaded {
		return
	}
	sp.pendingTaskArchive.loaded = true
	path := sp.pendingTaskArchivesPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("load pending task archives: %v", err)
		return
	}
	var loaded map[string]time.Time
	if err := json.Unmarshal(b, &loaded); err != nil {
		log.Printf("parse pending task archives: %v", err)
		return
	}
	if len(loaded) == 0 {
		return
	}
	if sp.pendingTaskArchive.items == nil {
		sp.pendingTaskArchive.items = make(map[string]time.Time, len(loaded))
	}
	for taskPath, at := range loaded {
		if taskPath == "" || at.IsZero() {
			continue
		}
		if prev, ok := sp.pendingTaskArchive.items[taskPath]; !ok || prev.IsZero() {
			sp.pendingTaskArchive.items[taskPath] = at
		}
	}
}

func (sp *Super) savePendingTaskArchivesLocked() {
	path := sp.pendingTaskArchivesPath()
	if path == "" {
		return
	}
	if len(sp.pendingTaskArchive.items) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("remove pending task archives: %v", err)
		}
		return
	}
	b, err := json.Marshal(sp.pendingTaskArchive.items)
	if err == nil {
		err = replaceArchiveFile(path, b, 0o600)
	}
	if err != nil {
		log.Printf("save pending task archives: %v", err)
	}
}

func (sp *Super) hasPendingTaskArchivesLocked() bool {
	sp.ensurePendingTaskArchivesLoadedLocked()
	return len(sp.pendingTaskArchive.items) > 0
}

func (sp *Super) taskArchiveRecordedLocked(task *TaskFollowup) bool {
	if task == nil {
		return false
	}
	if task.archiveStarted() {
		return true
	}
	sp.ensurePendingTaskArchivesLoadedLocked()
	_, pending := sp.pendingTaskArchive.items[task.Path]
	return pending
}

func (sp *Super) recordPendingTaskArchiveLocked(path string, at time.Time) {
	if path == "" {
		return
	}
	sp.ensurePendingTaskArchivesLoadedLocked()
	if sp.pendingTaskArchive.items == nil {
		sp.pendingTaskArchive.items = map[string]time.Time{}
	}
	if prev, ok := sp.pendingTaskArchive.items[path]; !ok || prev.IsZero() {
		sp.pendingTaskArchive.items[path] = at
		sp.savePendingTaskArchivesLocked()
	}
}

func (sp *Super) clearPendingTaskArchiveLocked(paths ...string) {
	sp.ensurePendingTaskArchivesLoadedLocked()
	changed := false
	for _, path := range paths {
		if _, ok := sp.pendingTaskArchive.items[path]; ok {
			delete(sp.pendingTaskArchive.items, path)
			changed = true
		}
	}
	if changed {
		sp.savePendingTaskArchivesLocked()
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
	sp.ensurePendingTaskArchivesLoadedLocked()
	if len(sp.pendingTaskArchive.items) == 0 {
		return nil
	}
	paths := make([]string, 0, len(sp.pendingTaskArchive.items))
	for path := range sp.pendingTaskArchive.items {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return sp.markTasksArchivedLocked(paths, time.Now())
}

// moveFileNoReplace atomically moves src to dst without overwriting an existing dst.
func moveFileNoReplace(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		if err := os.Remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = os.Remove(dst)
			return err
		}
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: archive file already exists", errTaskConflict)
	} else if !errors.Is(err, syscall.EXDEV) && !errors.Is(err, syscall.EPERM) &&
		!errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: archive file already exists", errTaskConflict)
		}
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(dst)
		return errors.Join(copyErr, closeErr)
	}
	if err := os.Remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// archiveTaskLocked archives a closed task in three recoverable stages:
// persist ArchivingAt, atomically move the Markdown file into tasks/done/
// without overwriting an existing destination, then persist ArchivedAt and
// clear ArchivingAt. Version stays pinned to the closed version so retrying
// the original archive request remains idempotent across failures and restarts.
func (sp *Super) archiveTaskLocked(current *TaskFollowup, update TaskUpdate, now time.Time) (*TaskFollowup, error) {
	if current.ClosedAt.IsZero() {
		return nil, taskInvalid("close the task before archiving")
	}
	if update.Version != 0 && current.Version != update.Version {
		return nil, errTaskConflict
	}
	sp.ensurePendingTaskArchivesLoadedLocked()
	if !current.ArchivedAt.IsZero() {
		sp.clearPendingTaskArchiveLocked(current.Path)
		view := sp.taskViewLocked(current, now)
		return &view, nil
	}
	pendingAt, pending := sp.pendingTaskArchive.items[current.Path]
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
		if err := moveFileNoReplace(openDisk, archiveDisk); err != nil {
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
	if pending && !pendingAt.IsZero() {
		archivedAt = pendingAt
	}
	done := *current
	done.ArchivedAt = archivedAt
	done.ArchivingAt = time.Time{}
	if err := sp.saveTaskLocked(&done, nil, nil, nil); err != nil {
		sp.recordPendingTaskArchiveLocked(current.Path, archivedAt)
		return nil, err
	}
	sp.clearPendingTaskArchiveLocked(current.Path)
	view := sp.taskViewLocked(&done, now)
	return &view, nil
}

func (sp *Super) rollbackTaskArchivingLocked(current *TaskFollowup) {
	if current == nil || current.ArchivingAt.IsZero() || !current.ArchivedAt.IsZero() {
		return
	}
	reverted := *current
	reverted.ArchivingAt = time.Time{}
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
	sp.ensurePendingTaskArchivesLoadedLocked()
	updated := make([]*TaskFollowup, 0, len(paths))
	var obsolete []string
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if _, dup := seen[path]; dup {
			continue
		}
		seen[path] = struct{}{}
		current := sp.st.TaskFollowups[path]
		if current == nil || current.ClosedAt.IsZero() || !current.ArchivedAt.IsZero() {
			obsolete = append(obsolete, path)
			continue
		}
		archivedAt := now
		if pendingAt, ok := sp.pendingTaskArchive.items[path]; ok && !pendingAt.IsZero() {
			archivedAt = pendingAt
		}
		next := *current
		next.ArchivedAt = archivedAt
		next.ArchivingAt = time.Time{}
		updated = append(updated, &next)
	}
	if len(obsolete) > 0 {
		sp.clearPendingTaskArchiveLocked(obsolete...)
	}
	if len(updated) == 0 {
		return nil
	}
	recordFailed := func() {
		for _, task := range updated {
			sp.recordPendingTaskArchiveLocked(task.Path, task.ArchivedAt)
		}
	}
	if sp.db != nil {
		tx, err := sp.db.Begin()
		if err != nil {
			recordFailed()
			return err
		}
		defer tx.Rollback()
		for _, task := range updated {
			data, err := json.Marshal(task)
			if err != nil {
				recordFailed()
				return err
			}
			if _, err := tx.Exec(`INSERT INTO task_followups(path,data) VALUES(?,?)
				ON CONFLICT(path) DO UPDATE SET data=excluded.data`, task.Path, string(data)); err != nil {
				recordFailed()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			recordFailed()
			return err
		}
	}
	cleared := make([]string, 0, len(updated))
	for _, task := range updated {
		sp.st.TaskFollowups[task.Path] = task
		cleared = append(cleared, task.Path)
	}
	sp.clearPendingTaskArchiveLocked(cleared...)
	return nil
}

// syncArchivedTasksLocked persists ArchivedAt for any pending archive retries
// and any closed task whose Markdown file is exclusively in tasks/done/ on disk.
func (sp *Super) syncArchivedTasksLocked(now time.Time) {
	if sp.st == nil || len(sp.st.TaskFollowups) == 0 {
		return
	}
	sp.ensurePendingTaskArchivesLoadedLocked()
	var paths []string
	for path := range sp.pendingTaskArchive.items {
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
	if sp.st == nil || len(sp.st.TaskFollowups) == 0 || (len(doneNames) == 0 && !sp.hasPendingTaskArchivesLocked()) {
		return
	}
	var paths []string
	for path := range sp.pendingTaskArchive.items {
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
