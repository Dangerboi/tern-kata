//go:build !linux

package main

// runningImageGone is false where the OS does not name the running file; a replacement before the watch starts is not seen.
func runningImageGone() bool { return false }
