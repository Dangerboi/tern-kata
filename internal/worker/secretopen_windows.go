//go:build windows

package worker

import (
	"os"
	"syscall"
)

// openSecretFile opens a secret file for reading and returns the handle with its Stat. Windows has no FIFO in the
// filesystem namespace, so an open cannot block. Unless followLinks, the open uses FILE_FLAG_OPEN_REPARSE_POINT so a
// link is opened itself, not its target, and the Stat check below refuses it: one open, no race.
func openSecretFile(path string, followLinks bool) (*os.File, os.FileInfo, error) {
	flags := os.O_RDONLY
	if !followLinks {
		flags |= syscall.FILE_FLAG_OPEN_REPARSE_POINT
	}
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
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
