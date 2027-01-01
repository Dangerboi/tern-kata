//go:build !windows

package worker

import (
	"os/exec"
	"syscall"
	"testing"
)

// A suspended process still runs, and an ended one does not.
func TestAProcessRunsUntilItHasEnded(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	defer func() { _ = cmd.Process.Kill() }()
	started, _ := ProcessStarted(pid)
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if again, running := ProcessStarted(pid); !running || again != started {
		t.Errorf("suspended: %d %v, started %d", again, running, started)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if _, running := ProcessStarted(pid); running {
		t.Error("an ended process runs")
	}
}
