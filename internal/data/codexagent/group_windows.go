package codexagent

import "syscall"

// ownGroup keeps a command out of the console's process group, so that Ctrl+C does not reach it.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
