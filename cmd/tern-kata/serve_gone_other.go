//go:build !linux

package main

// runningImageGone is false off Linux: only Linux names the running file (/proc/self/exe), so elsewhere a replacement
// before the watch starts is not seen.
func runningImageGone() bool { return false }
