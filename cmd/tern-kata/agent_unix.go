//go:build !windows

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func execAgent(plan LaunchPlan, environ []string) error {
	path, err := exec.LookPath(plan.Operands[0])
	if err != nil {
		return subcommandError{err}
	}
	if err := syscall.Exec(path, plan.Operands, launchEnv(plan, environ)); err != nil {
		return subcommandError{err}
	}
	return nil
}

// endAs ends this process as state's ended: with its exit status, or by the signal that ended it.
func endAs(state *os.ProcessState) {
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		os.Exit(state.ExitCode())
	}
	signal.Reset(status.Signal())
	_ = syscall.Kill(os.Getpid(), status.Signal())
	// A signal that does not end this process still ends the run, with the status a shell would give it.
	time.Sleep(time.Second)
	os.Exit(128 + int(status.Signal()))
}
