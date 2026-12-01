package collie

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

const codexDeleteTimeout = 20 * time.Second

type codexArchiveFiles struct {
	bytes          int64
	paths          []codexArchiveRollout
	indexed        bool
	nativeArchived bool
	indexedPath    string
}

type codexArchiveRollout struct {
	path string
	info fs.FileInfo
}

func (s *Server) archivedCodexSize(ctx context.Context, target sessionLifecycle) (int64, error) {
	files, err := s.codexArchivedFiles(ctx, target)
	return files.bytes, err
}

func (s *Server) deleteArchivedCodex(ctx context.Context, target sessionLifecycle) error {
	ctx, cancel := context.WithTimeout(ctx, codexDeleteTimeout)
	defer cancel()
	id := target.Session
	if !validCodexDeleteID(id) || (target.ArchivedAt.IsZero() && target.NativeAt.IsZero()) {
		return errArchiveIdentity
	}
	if sock := s.codexDaemonSock(); sock != "" {
		c, err := dialCodex(ctx, sock)
		if err != nil {
			return err
		}
		defer c.close()
		loaded, err := c.loaded()
		if err != nil {
			return err
		}
		if loaded[id] {
			return errArchiveOccupied
		}
	}
	root, err := os.OpenRoot(s.codexHome())
	if err != nil {
		return err
	}
	defer root.Close()
	release, err := acquireCodexArchiveWriter(root, id)
	if err != nil {
		return err
	}
	defer release()

	// Native delete may cascade into spawned threads. Hold the same writer
	// lock as Codex while confirming eligibility and deleting this ID only.
	files, err := s.codexArchivedFiles(ctx, target)
	if err != nil {
		return err
	}
	if s.codexScheduledIDs()[id] {
		return errArchiveOccupied
	}
	if err := checkCodexArchiveReferences(ctx, root, id, files.paths); err != nil {
		return err
	}
	if err := s.deleteCodexArchiveIndex(ctx, root, id, files, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, target := range files.paths {
			info, err := root.Lstat(target.path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || !os.SameFile(info, target.info) ||
				info.Size() != target.info.Size() || !info.ModTime().Equal(target.info.ModTime()) {
				return errArchiveOccupied
			}
		}
		for _, target := range files.paths {
			if err := root.Remove(target.path); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	remaining, err := s.codexArchivedFiles(ctx, target)
	if err != nil {
		return err
	}
	if len(remaining.paths) != 0 || remaining.indexed {
		return errors.New("Codex 仍保留会话记录")
	}
	return nil
}

func validCodexDeleteID(id string) bool {
	if len(id) != len("00000000-0000-0000-0000-000000000000") {
		return false
	}
	parsed, err := uuid.Parse(id)
	return err == nil && strings.EqualFold(parsed.String(), id)
}

func (s *Server) codexArchivedFiles(ctx context.Context, target sessionLifecycle) (codexArchiveFiles, error) {
	var files codexArchiveFiles
	id := target.Session
	if !validCodexDeleteID(id) {
		return files, errArchiveIdentity
	}
	root, err := os.OpenRoot(s.codexHome())
	if err != nil {
		return files, err
	}
	defer root.Close()

	// Collie can automatically archive a stopped CLI thread without
	// moving it into the native archive directory.
	localOnly := target.AutoReason != "" && !target.StoppedAt.IsZero() && !target.ArchivedAt.IsZero() && target.NativeAt.IsZero()
	path := ""
	if dbPath := s.codexStateDB(); dbPath != "" {
		archived, found, err := codexDeleteState(ctx, root, dbPath, id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return files, err
		case !archived && !localOnly:
			return files, errors.New("Codex 会话已取消原生归档，请重新归档后再试")
		default:
			dir := "archived_sessions"
			if !archived {
				dir = "sessions"
			}
			if err := validateCodexArchivePath(root, found, id, dir); err != nil {
				return files, err
			}
			files.indexed, files.nativeArchived, path = true, archived, found
			files.indexedPath = found
		}
	}

	add := func(path string, info fs.FileInfo) error {
		files.bytes += info.Size()
		files.paths = append(files.paths, codexArchiveRollout{path, info})
		return nil
	}
	if err := walkCodexDeleteRollouts(ctx, root, "archived_sessions", id, add); err != nil {
		return files, err
	}
	hasArchivedRollout := len(files.paths) != 0
	err = walkCodexDeleteRollouts(ctx, root, "sessions", id, func(rel string, info fs.FileInfo) error {
		if !files.indexed || files.nativeArchived || hasArchivedRollout {
			return errors.New("Codex 会话已移出归档目录，请重新归档后再试")
		}
		// The native index must point to this exact stopped rollout. Allow
		// its compressed twin if the index still stores the JSONL path.
		absolute, err := filepath.Abs(filepath.Join(root.Name(), rel))
		if err != nil {
			return err
		}
		if strings.TrimSuffix(absolute, codexZstSuffix) != strings.TrimSuffix(filepath.Clean(path), codexZstSuffix) {
			return errArchiveIdentity
		}
		if info.ModTime().UnixMilli() > target.ArchivedAt.UnixMilli() || codexTurnRunning(absolute) {
			return errArchiveOccupied
		}
		return add(rel, info)
	})
	return files, err
}

func codexDeleteState(ctx context.Context, root *os.Root, path, id string) (bool, string, error) {
	if err := checkCodexArchiveDBFiles(root, filepath.Base(path)); err != nil {
		return false, "", err
	}
	db, err := archiveReadDB(path)
	if err != nil {
		return false, "", err
	}
	defer db.Close()
	var archived int
	var rollout string
	err = db.QueryRowContext(ctx, `SELECT archived, rollout_path FROM threads WHERE id = ?`, id).Scan(&archived, &rollout)
	return archived == 1, rollout, err
}

// Check the index path as well as the discovered rollouts because the app
// server uses the stored path when it deletes an indexed thread.
func validateCodexArchivePath(root *os.Root, path, id, dir string) error {
	home, err := filepath.Abs(root.Name())
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || !filepath.IsLocal(rel) || !strings.HasPrefix(rel, dir+string(filepath.Separator)) ||
		!codexDeleteRolloutName(filepath.Base(rel), id) {
		return errors.New("Codex 会话记录路径不在归档目录内")
	}
	if dir == "sessions" {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) != 5 {
			return errArchiveIdentity
		}
		if _, err := time.Parse("2006/01/02", strings.Join(parts[1:4], "/")); err != nil {
			return errArchiveIdentity
		}
	}
	// A stale index can still point to .jsonl after compression. Check both
	// names, and reject symlinks in their directory chain, even when absent.
	for dir := filepath.Dir(rel); dir != "."; dir = filepath.Dir(dir) {
		if err := codexDeleteDirectory(root, dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, p := range []string{rel, strings.TrimSuffix(rel, codexZstSuffix) + codexZstSuffix} {
		if err := regularCodexDeleteFile(root, p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func codexDeleteRolloutName(name, id string) bool {
	parts := archivedRolloutName.FindStringSubmatch(name)
	return len(parts) > 0 && parts[1] == id
}

func walkCodexDeleteRollouts(ctx context.Context, root *os.Root, dir, id string, match func(string, fs.FileInfo) error) error {
	if err := codexDeleteDirectory(root, dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return fs.WalkDir(root.FS(), dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !codexDeleteRolloutName(d.Name(), id) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("Codex 会话记录不是普通文件：%s", path)
		}
		return match(path, info)
	})
}

func codexDeleteDirectory(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("Codex 路径不是普通目录：%s", name)
	}
	return nil
}

func regularCodexDeleteFile(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Codex 路径不是普通文件：%s", name)
	}
	return nil
}
