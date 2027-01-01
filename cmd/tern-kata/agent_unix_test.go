//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// `tern-kata agent` run in another shell takes the agent there before it becomes the program, which keeps its pid.
func TestTheWrapperTakesTheAgentToTheShellItRunsIn(t *testing.T) {
	if prompt := os.Getenv("TERN_KATA_TEST_MOVE"); prompt != "" {
		plan := LaunchPlan{Subcommand: "agent", Operands: []string{"sh", "-c", "echo $$ $KATA_INBOX_USER", "@" + prompt}, AgentAddressPrefix: "dana/omp"}
		if err := runPlan(plan, nil); err != nil {
			fmt.Println(err)
		}
		os.Exit(1)
	}
	state := t.TempDir()
	prompt := filepath.Join(state, data.AgentPromptsFolder, "prompt-1.md")
	putFile(t, prompt, "task")
	putFile(t, prompt+data.AgentPidSuffix, "999999999 1 31\n")
	putFile(t, filepath.Join(state, data.AgentsFile), `{"agents":[{"block":"31","address":"dana/omp-31","prompt_file":"`+prompt+`"}]}`)
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheWrapperTakesTheAgentToTheShellItRunsIn$")
	cmd.Env = append(os.Environ(), "TERN_KATA_TEST_MOVE="+prompt, "TERN_PANE=44")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	entries, err := data.ReadAgents(filepath.Join(state, data.AgentsFile))
	if err != nil || len(entries) != 1 || entries[0].Block != "44" || entries[0].Address != "dana/omp-44" {
		t.Fatalf("entries %+v, %v", entries, err)
	}
	pid, address, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	recorded, err := os.ReadFile(prompt + data.AgentPidSuffix)
	if err != nil || !strings.HasPrefix(string(recorded), pid+" ") || !strings.HasSuffix(string(recorded), " 44\n") || address != entries[0].Address {
		t.Errorf("program %q, recorded %q, %v", out, recorded, err)
	}
}
