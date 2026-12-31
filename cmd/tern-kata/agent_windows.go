//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

func execAgent(plan LaunchPlan, environ []string) error {
	if _, err := exec.LookPath(plan.Operands[0]); err == nil {
		plan.found()
	}
	return subcommandError{runChild(plan.Operands[0], plan.Operands[1:], launchEnv(plan, environ))}
}

// runChild runs name with stdio attached and exits with its status; it returns only when the child could not be run.
func runChild(name string, args, env []string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Keep the parent alive on Ctrl+C/Break so it still exits with the child's status.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err == nil {
		os.Exit(0)
	}
	return err
}

// endAs ends this process with the exit status of state's.
func endAs(state *os.ProcessState) { os.Exit(state.ExitCode()) }
