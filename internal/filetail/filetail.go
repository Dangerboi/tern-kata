// Package filetail reads the end of a file, such as the session file an agent program appends to.
package filetail

import (
	"io"
	"os"
)

// Read is the last max bytes of the file at path, the whole of a shorter one.
func Read(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > max {
		if _, err := f.Seek(-max, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(f)
}
