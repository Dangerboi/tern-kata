//go:build !linux

package main

// runningImageGone is false off Linux: the check is Linux-only (on Windows a running file cannot be unlinked), so a replacement
// before the watch starts is not seen there.
func runningImageGone() bool { return false }
