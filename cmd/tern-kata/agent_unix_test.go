//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/data"
)

// A Codex that died of a signal is reported as such, also of one a Go program cannot die of itself.
func TestTheWrapperEndsAsItsChildEnded(t *testing.T) {
	if signal := os.Getenv("TERN_KATA_TEST_END_AS"); signal != "" {
		cmd := exec.Command("sh", "-c", "kill -"+signal+" $$")
		_ = cmd.Run()
		endAs(cmd.ProcessState)
	}
	for _, c := range []struct {
		signal   string
		exit     int
		signaled syscall.Signal
	}{{"ABRT", 134, 0}, {"QUIT", 131, 0}, {"SEGV", 139, 0}, {"TERM", -1, syscall.SIGTERM}} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTheWrapperEndsAsItsChildEnded$")
		cmd.Env = append(os.Environ(), "TERN_KATA_TEST_END_AS="+c.signal)
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) {
			t.Fatalf("%s: %v", c.signal, err)
		}
		status := exit.Sys().(syscall.WaitStatus)
		if exit.ExitCode() != c.exit || c.signaled != 0 && status.Signal() != c.signaled {
			t.Errorf("%s: %v", c.signal, exit)
		}
	}
}

// A Claude Code agent's shell starts another one: that one must not write its state over its starter's.
func TestANestedAgentDoesNotInheritItsStartersClaudeState(t *testing.T) {
	environ := []string{data.ClaudeStateEnv + "=/parent", "KATA_CLAUDE_LIVE_INBOX=off", "TERN_PANE=7"}
	got := agentEnv(environ, LaunchPlan{AgentAddressPrefix: "dana/claude"}, false)
	for _, name := range []string{data.ClaudeStateEnv, "KATA_CLAUDE_LIVE_INBOX"} {
		if value := envValue(got, name, false); value != "" {
			t.Errorf("%s=%s was inherited", name, value)
		}
	}
}
