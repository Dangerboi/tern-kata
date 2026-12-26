//go:build !linux && !windows

package worker

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Dangerboi/tern-kata/internal/filelock"
)

// daemonGone is whether no omp daemon holds dir. omp's daemon holds a flock on daemon.lock for its whole life, which
// this takes for a moment to find out. A folder without the file never had one.
func daemonGone(dir string) (bool, error) {
	f, err := os.Open(filepath.Join(dir, "daemon.lock"))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	switch err := filelock.TryLock(f); {
	case errors.Is(err, filelock.ErrLocked):
		return false, nil
	case err != nil:
		return false, err
	}
	filelock.Unlock(f)
	return true, nil
}
