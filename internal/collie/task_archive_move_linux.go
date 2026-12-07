//go:build linux

package collie

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"
)

// renameNoReplace atomically moves src to dst on the same filesystem without
// overwriting an existing dst. Returns errTaskConflict if dst already exists,
// syscall.EXDEV across filesystems, or errors.ErrUnsupported if the kernel or
// filesystem does not support RENAME_NOREPLACE.
func renameNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EEXIST), errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%w: archive file already exists", errTaskConflict)
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.EOPNOTSUPP):
		return errors.ErrUnsupported
	default:
		return err
	}
}
