//go:build !linux

package collie

import "errors"

func renameNoReplace(src, dst string) error {
	return errors.ErrUnsupported
}
