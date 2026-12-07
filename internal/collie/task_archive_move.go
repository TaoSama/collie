package collie

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"syscall"
)

// moveFileNoReplace atomically moves src to dst without overwriting an existing
// dst and without deleting a concurrently replaced src. On Linux same-FS moves
// use one atomic RENAME_NOREPLACE syscall. On cross-FS or non-Linux platforms,
// src is first atomically taken over into a private staging path on the source
// volume, copied to a staging file on the destination volume, published
// exclusively to dst, and only the privately owned staging path is removed.
func moveFileNoReplace(src, dst string) error {
	err := renameNoReplace(src, dst)
	if err == nil || errors.Is(err, errTaskConflict) {
		return err
	}
	if !isMoveFallbackErr(err) {
		return err
	}
	return moveFileNoReplaceStaged(src, dst)
}

func isMoveFallbackErr(err error) bool {
	return errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, errors.ErrUnsupported)
}

func moveFileNoReplaceStaged(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%w: archive file already exists", errTaskConflict)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	stagedSrc, err := takeOverSourceFile(src)
	if err != nil {
		return err
	}

	// Fast same-FS publish on platforms without RENAME_NOREPLACE.
	if err := os.Link(stagedSrc, dst); err == nil {
		if rmErr := os.Remove(stagedSrc); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			log.Printf("cleanup staged archive source %s: %v", stagedSrc, rmErr)
		}
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		restoreStagedSource(stagedSrc, src)
		return fmt.Errorf("%w: archive file already exists", errTaskConflict)
	} else if !isMoveFallbackErr(err) {
		restoreStagedSource(stagedSrc, src)
		return err
	}

	// Cross-FS publish: copy into a temp file on the destination volume, then
	// publish exclusively so readers never observe a partial file and an
	// existing destination is never overwritten.
	if err := copyAndPublishExclusive(stagedSrc, dst); err != nil {
		restoreStagedSource(stagedSrc, src)
		return err
	}
	if rmErr := os.Remove(stagedSrc); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
		log.Printf("cleanup staged archive source %s: %v", stagedSrc, rmErr)
	}
	return nil
}

// takeOverSourceFile atomically claims src into a privately owned dotfile on
// the same filesystem so concurrent replacements at src are never deleted.
func takeOverSourceFile(src string) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(src), "."+filepath.Base(src)+".archiving-*")
	if err != nil {
		return "", err
	}
	staged := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	if err := os.Rename(src, staged); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	return staged, nil
}

// restoreStagedSource returns stagedSrc to src without overwriting any newer
// file that a concurrent writer may have placed at src.
func restoreStagedSource(stagedSrc, src string) {
	if err := renameNoReplace(stagedSrc, src); err == nil {
		return
	} else if errors.Is(err, errTaskConflict) {
		log.Printf("keep concurrent replacement at %s; staged copy left at %s", src, stagedSrc)
		return
	}
	if err := os.Link(stagedSrc, src); err == nil {
		_ = os.Remove(stagedSrc)
		return
	} else if errors.Is(err, fs.ErrExist) {
		log.Printf("keep concurrent replacement at %s; staged copy left at %s", src, stagedSrc)
		return
	}
	log.Printf("restore staged archive source %s -> %s failed", stagedSrc, src)
}

func copyAndPublishExclusive(stagedSrc, dst string) error {
	dstTmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".staging-*")
	if err != nil {
		return err
	}
	dstTmpPath := dstTmp.Name()
	cleanupTmp := func() { _ = os.Remove(dstTmpPath) }

	if err := dstTmp.Chmod(0o600); err != nil {
		_ = dstTmp.Close()
		cleanupTmp()
		return err
	}
	if err := copyFileContents(stagedSrc, dstTmp); err != nil {
		_ = dstTmp.Close()
		cleanupTmp()
		return err
	}
	if err := dstTmp.Sync(); err != nil {
		_ = dstTmp.Close()
		cleanupTmp()
		return err
	}
	if err := dstTmp.Close(); err != nil {
		cleanupTmp()
		return err
	}

	if err := publishFileExclusive(dstTmpPath, dst); err == nil {
		return nil
	} else if !isMoveFallbackErr(err) {
		cleanupTmp()
		return err
	}
	cleanupTmp()

	// Final fallback for destination filesystems that support neither
	// RENAME_NOREPLACE nor hard links: create dst directly with O_EXCL.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: archive file already exists", errTaskConflict)
		}
		return err
	}
	copyErr := copyFileContents(stagedSrc, out)
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func publishFileExclusive(dstTmpPath, dst string) error {
	err := renameNoReplace(dstTmpPath, dst)
	if err == nil || errors.Is(err, errTaskConflict) {
		return err
	}
	if !isMoveFallbackErr(err) {
		return err
	}
	if err := os.Link(dstTmpPath, dst); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: archive file already exists", errTaskConflict)
		}
		return err
	}
	if rmErr := os.Remove(dstTmpPath); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
		log.Printf("cleanup staged archive destination %s: %v", dstTmpPath, rmErr)
	}
	return nil
}

func copyFileContents(srcPath string, dst *os.File) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(dst, in)
	return err
}

// finishInterruptedArchiveLink cleans up an interrupted same-FS hard-link move
// when openDisk and archiveDisk are both regular files pointing to the exact
// same inode (os.SameFile). Independently created competing files have distinct
// inodes and are left untouched.
func finishInterruptedArchiveLink(memDir, path string) bool {
	openDisk := filepath.Join(memDir, path)
	archiveDisk := filepath.Join(memDir, taskArchivePath(path))
	openInfo, openErr := os.Lstat(openDisk)
	if openErr != nil || !openInfo.Mode().IsRegular() {
		return false
	}
	archiveInfo, archiveErr := os.Lstat(archiveDisk)
	if archiveErr != nil || !archiveInfo.Mode().IsRegular() {
		return false
	}
	if !os.SameFile(openInfo, archiveInfo) {
		return false
	}
	if err := os.Remove(openDisk); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("finish interrupted archive link %s: %v", path, err)
		return false
	}
	return true
}
