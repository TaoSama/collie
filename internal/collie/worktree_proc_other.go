//go:build !linux && !darwin

package collie

import "errors"

// findProcessesInDir fails closed on platforms where active-process CWD
// inspection is not implemented.
func findProcessesInDir(string) ([]int, error) {
	return nil, errors.New("active process check is not supported on this platform")
}
