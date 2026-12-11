package main

import (
	"os"
	"strings"
	"syscall"
)

// runningImageGone reports whether the file this process runs from has been unlinked, as a rename-over or a removal does, even
// when that happened before serve began watching.
func runningImageGone() bool {
	if info, err := os.Stat("/proc/self/exe"); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink == 0 {
			return true
		}
	}
	target, err := os.Readlink("/proc/self/exe")
	return err == nil && strings.HasSuffix(target, " (deleted)")
}
