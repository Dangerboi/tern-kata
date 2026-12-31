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
	plan.found()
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
	// Only these end a Go program as they would any other. It answers the rest a child can die of (abort, quit, a fault) with a
	// dump of its own goroutines and status 2, or not at all.
	switch status.Signal() {
	case syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGKILL:
		signal.Reset(status.Signal())
		_ = syscall.Kill(os.Getpid(), status.Signal())
		// The signal is delivered to another thread: give it the time to end the process.
		time.Sleep(time.Second)
	}
	os.Exit(128 + int(status.Signal()))
}
