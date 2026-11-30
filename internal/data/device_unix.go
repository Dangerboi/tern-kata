//go:build !windows

package data

import (
	"os"
	"syscall"
)

// dirDevice is the device (st_dev) the folder at path is on. A FUSE mountpoint such as ovnfs's is on the mount's own device while the
// mount is up and on its parent's again once it is down.
func dirDevice(path string) (uint64, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true //nolint:unconvert // the type is int32 on some systems
}
