//go:build windows

package worker

import (
	"bufio"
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
	case "echo":
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			fmt.Println(in.Text())
		}
		os.Exit(0)
	}
	_, _ = windows.WaitForSingleObject(windows.CurrentProcess(), windows.INFINITE) // until killed
}

// lead starts an ordinary child and one that breaks away, which takes over stdin and stdout, and reports their pids.
func lead() error {
	ordinary := roleCommand("wait", windows.CREATE_NO_WINDOW)
	if err := ordinary.Start(); err != nil {
		return err
	}
	away := roleCommand("echo", windows.CREATE_NO_WINDOW|windows.CREATE_BREAKAWAY_FROM_JOB)
	away.Stdin, away.Stdout = os.Stdin, os.Stdout
	if err := away.Start(); err != nil {
		return err
	}
	_, err := fmt.Println(ordinary.Process.Pid, away.Process.Pid)
	return err
}

func roleCommand(role string, flags uint32) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), jobRoleEnv+"="+role)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
	return cmd
}

func TestAProcessThatBreaksAwayOutlivesItsRunsJob(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), jobRoleEnv+"=leader")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe() // closing it also ends the child that broke away
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	isolate(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	l, err := adopt(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { signalGroup(l, true) })

	out := bufio.NewReader(stdout)
	var ordinaryPID, awayPID uint32
	if _, err := fmt.Fscanln(out, &ordinaryPID, &awayPID); err != nil {
		t.Fatalf("the run did not start its children: %v", err)
	}
	// Both children are alive here, so neither pid can have been reused.
	open := func(pid uint32) windows.Handle {
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = windows.CloseHandle(h) })
		return h
	}
	ordinary, away := open(ordinaryPID), open(awayPID)
	t.Cleanup(func() { _ = windows.TerminateProcess(away, terminatedExitCode) })
	ended := func(h windows.Handle) {
		t.Helper()
		if event, err := windows.WaitForSingleObject(h, 30_000); event != windows.WAIT_OBJECT_0 {
			t.Fatalf("the process did not end: wait = %d, %v", event, err)
		}
	}

	signalGroup(l, true)
	ended(ordinary)

	// An answer after the job was terminated shows the child that broke away is running.
	if _, err := fmt.Fprintln(stdin, "alive"); err != nil {
		t.Fatalf("the child that broke away is gone: %v", err)
	}
	if line, err := out.ReadString('\n'); err != nil || line != "alive\n" {
		t.Fatalf("the child that broke away answered %q, %v", line, err)
	}
	if err := windows.TerminateProcess(away, terminatedExitCode); err != nil {
		t.Fatal(err)
	}
	ended(away)
}
