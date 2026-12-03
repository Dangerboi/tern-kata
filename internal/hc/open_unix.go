//go:build !windows

package hc

import (
	"os"
	"syscall"
)

// openResult opens path without following a symlink and without blocking on a FIFO swapped in after the Lstat.
func openResult(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
