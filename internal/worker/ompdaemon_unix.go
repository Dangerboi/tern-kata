//go:build !windows

package worker

import (
	"errors"
	"io"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// daemonLockHeld asks, without taking it, whether a process holds the lock omp's daemon keeps on path for its whole
// life, from omp 19.0.1 on: on Linux 19.0.0 locked an abstract socket instead, and reads as gone here. A missing file was
// never locked.
func daemonLockHeld(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0) // a FIFO an agent left there must not block the worker
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	defer f.Close()
	lock := unix.Flock_t{Type: unix.F_RDLCK, Whence: io.SeekStart}
	if err := unix.FcntlFlock(f.Fd(), daemonLockQuery, &lock); err != nil {
		return true, &fs.PathError{Op: "query lock", Path: path, Err: err}
	}
	return lock.Type != unix.F_UNLCK, nil
}
