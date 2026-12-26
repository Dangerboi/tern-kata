package worker

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// daemonGone is whether no omp daemon holds dir. omp's daemon keeps a write lock on an open file description of
// daemon.lock for its whole life, which this asks about without taking it. A folder without the file never had one.
func daemonGone(dir string) (bool, error) {
	f, err := os.Open(filepath.Join(dir, "daemon.lock"))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	lock := unix.Flock_t{Type: unix.F_RDLCK, Whence: io.SeekStart}
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, &lock); err != nil {
		return false, err
	}
	return lock.Type == unix.F_UNLCK, nil
}
