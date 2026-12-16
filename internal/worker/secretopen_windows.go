//go:build windows

package worker

import "os"

// openSecretFile opens a secret file for reading and returns the handle with its Stat. Windows has no FIFO in the
// filesystem namespace, so a plain open cannot block. Unless followLinks, a link is refused by an Lstat before the
// open; a link swapped in between those two calls is a race Windows cannot close here (no O_NOFOLLOW).
func openSecretFile(path string, followLinks bool) (*os.File, os.FileInfo, error) {
	if !followLinks {
		li, err := os.Lstat(path)
		if err != nil {
			return nil, nil, err
		}
		if !li.Mode().IsRegular() {
			return nil, nil, errNotRegular
		}
	}
	f, err := os.Open(path)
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
