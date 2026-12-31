//go:build !windows

package codexagent

import "syscall"

// ownGroup keeps a command out of the terminal's process group, so that the terminal's signals do not reach it.
func ownGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
