//go:build windows

package worker

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

const jobRoleEnv = "TERN_KATA_TEST_JOB_ROLE"

// The test binary plays the processes of a run: it takes the role before TestMain, so a killed one leaves nothing behind.
func init() {
	switch os.Getenv(jobRoleEnv) {
	case "":
		return
	case "leader":
		if err := lead(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	_, _ = windows.WaitForSingleObject(windows.CurrentProcess(), windows.INFINITE) // until killed
}

// lead starts an ordinary child and one that asks to break away, and reports their pids, 0 for one that was refused.
func lead() error {
	ordinary := roleCommand("wait", windows.CREATE_NO_WINDOW)
	if err := ordinary.Start(); err != nil {
		return err
	}
	awayPID := 0
	away := roleCommand("wait", windows.CREATE_NO_WINDOW|windows.CREATE_BREAKAWAY_FROM_JOB)
	switch err := away.Start(); {
	case err == nil:
		awayPID = away.Process.Pid
	case !errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return err
	}
	_, err := fmt.Println(ordinary.Process.Pid, awayPID)
	return err
}

func roleCommand(role string, flags uint32) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), jobRoleEnv+"="+role)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
	return cmd
}

// omp starts its daemon asking to break away and falls back to starting it inside the job: a run's job must refuse, or
// the daemon outlives the run with the run's environment.
func TestAChildThatAsksToBreakAwayIsRefusedOrEndsWithItsRunsJob(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), jobRoleEnv+"=leader")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	isolate(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	l, err := adopt(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { signalGroup(l, true) })

	var ordinaryPID, awayPID uint32
	if _, err := fmt.Fscanln(bufio.NewReader(stdout), &ordinaryPID, &awayPID); err != nil {
		t.Fatalf("the run did not start its children: %v", err)
	}
	// The children that started are alive here, so their pids cannot have been reused.
	open := func(pid uint32) windows.Handle {
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = windows.TerminateProcess(h, terminatedExitCode) // one the job did not end
			_ = windows.CloseHandle(h)
		})
		return h
	}
	children := []windows.Handle{open(ordinaryPID)}
	if awayPID != 0 {
		children = append(children, open(awayPID))
	}

	signalGroup(l, true)
	for _, child := range children {
		if event, err := windows.WaitForSingleObject(child, 30_000); event != windows.WAIT_OBJECT_0 {
			t.Fatalf("a child of the run did not end with its job: wait = %d, %v", event, err)
		}
	}
}

func TestAProcessRunsUntilItHasEnded(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "pause")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if started, running := ProcessStarted(cmd.Process.Pid); !running || started == 0 {
		t.Errorf("running: %d %v", started, running)
	}
	_ = stdin.Close()
	_ = cmd.Wait()
	if _, running := ProcessStarted(cmd.Process.Pid); running {
		t.Error("an ended process runs")
	}
}
