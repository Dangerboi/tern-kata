//go:build !windows

package worker

import (
	"errors"
	"os"
	"syscall"
)

// openSecretFile opens a secret file for reading and returns the handle with its Stat. The open does not block on a
// FIFO and, unless followLinks, fails on a leaf link, so what is judged and read is the one file opened: nothing
// swapped in after a separate check can change it. A non-regular file is refused.
func openSecretFile(path string, followLinks bool) (*os.File, os.FileInfo, error) {
	flags := os.O_RDONLY | syscall.O_NONBLOCK
	if !followLinks {
		flags |= syscall.O_NOFOLLOW
	}
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		// ELOOP: a leaf link under O_NOFOLLOW. ENXIO/EOPNOTSUPP: a socket or other special file.
		if (!followLinks && errors.Is(err, syscall.ELOOP)) || errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.EOPNOTSUPP) {
			return nil, nil, errNotRegular
		}
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, errNotRegular
	}
	return f, info, nil
}
