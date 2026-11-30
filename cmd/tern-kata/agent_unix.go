//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func execAgent(plan LaunchPlan, environ []string) error {
	path, err := exec.LookPath(plan.Operands[0])
	if err != nil {
		return subcommandError{err}
	}
	if err := syscall.Exec(path, plan.Operands, launchEnv(plan, environ)); err != nil { //nolint:gosec // G702: running the command the person named is what `tern-kata agent` is for
		return subcommandError{err}
	}
	return nil
}
