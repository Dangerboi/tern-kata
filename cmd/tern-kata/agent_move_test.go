package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

func TestTheWrapperSaysWhereTheAgentRunsAndLeavesAForkAlone(t *testing.T) {
	state := t.TempDir()
	prompt := filepath.Join(state, data.AgentPromptsFolder, "prompt-1.md")
	putFile(t, prompt, "task")
	started, _ := worker.ProcessStarted(os.Getpid())
	record := fmt.Sprintf("%d %d 31\n", os.Getpid(), started)
	putFile(t, prompt+data.AgentPidSuffix, record)
	agents := filepath.Join(state, data.AgentsFile)
	const entries = `{"agents":[{"block":"31","prompt_file":"%s"}]}`
	putFile(t, agents, fmt.Sprintf(entries, filepath.ToSlash(prompt)))
	prompt = filepath.ToSlash(prompt)
	for name, c := range map[string]struct {
		plan  LaunchPlan
		block string
		says  bool
	}{
		"the old run is there": {LaunchPlan{Operands: []string{os.Args[0]}}, "44", true},
		"a fork":               {LaunchPlan{Operands: []string{os.Args[0]}, AgentForkedFrom: "31"}, "44", false},
		"no block":             {LaunchPlan{Operands: []string{os.Args[0]}}, "", false},
		"no such program":      {LaunchPlan{Operands: []string{filepath.Join(state, "none")}}, "44", false},
	} {
		var out strings.Builder
		moveAgentHere(c.plan, prompt, c.block, os.Environ(), data.NewGateway(data.LocateWithKata), &out)
		want := ""
		if c.says {
			want = "tern-kata: this agent already runs in block 31; this copy gets no messages.\n"
		}
		if out.String() != want {
			t.Errorf("%s: said %q", name, out.String())
		}
		if left, err := data.ReadAgents(agents); err != nil || left[0].Block != "31" {
			t.Errorf("%s: %+v, %v", name, left, err)
		}
	}
}

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheWrapperNamesTheIssueWhoseAgentStillHoldsTheShell(t *testing.T) {
	state := t.TempDir()
	prompt := func(name string) string { return filepath.ToSlash(filepath.Join(state, data.AgentPromptsFolder, name)) }
	ours, other := prompt("prompt-1.md"), prompt("prompt-2.md")
	putFile(t, ours, "task")
	started, _ := worker.ProcessStarted(os.Getpid())
	putFile(t, other+data.AgentPidSuffix, fmt.Sprintf("%d %d 44\n", os.Getpid(), started))
	putFile(t, filepath.Join(state, data.AgentsFile), fmt.Sprintf(`{"agents":[{"block":"44","prompt_file":"%s"},{"block":"44","issue_ref":"demo#other","prompt_file":"%s"}]}`, ours, other))
	var out strings.Builder
	moveAgentHere(LaunchPlan{Operands: []string{os.Args[0]}}, ours, "44", os.Environ(), data.NewGateway(data.LocateWithKata), &out)
	if want := "tern-kata: the agent on demo#other still runs in block 44; this copy gets no messages.\n"; out.String() != want {
		t.Errorf("said %q", out.String())
	}
}

// The daemon is the one the program's environment names, and one that cannot be told costs one line.
func TestTheWrapperTellsTheAgentsDaemonAndSaysWhenItCannot(t *testing.T) {
	isolateConfig(t)
	t.Setenv("KATA_SERVER", "http://shell.invalid")
	state := t.TempDir()
	prompt := filepath.ToSlash(filepath.Join(state, data.AgentPromptsFolder, "prompt-1.md"))
	putFile(t, prompt, "task")
	putFile(t, prompt+data.AgentPidSuffix, "999999999 1 31\n")
	putFile(t, filepath.Join(state, data.AgentsFile), fmt.Sprintf(`{"agents":[{"block":"31","issue_uid":"u","project_id":1,"prompt_file":"%s"}]}`, prompt))
	var asked []string
	gateway := data.NewGateway(func(context.Context, string) (data.Target, error) {
		asked = append(asked, os.Getenv("KATA_SERVER"))
		return data.Target{}, errors.New("no daemon")
	})
	// An entry that names its daemon: a daemon that does not answer has no uid to compare.
	for _, tag := range []string{"", `,"daemon_uid":"d"`} {
		putFile(t, prompt+data.AgentPidSuffix, "999999999 1 31\n")
		putFile(t, filepath.Join(state, data.AgentsFile), fmt.Sprintf(`{"agents":[{"block":"31","issue_uid":"u","project_id":1,"prompt_file":"%s"%s}]}`, prompt, tag))
		var out strings.Builder
		moveAgentHere(LaunchPlan{Operands: []string{os.Args[0]}}, prompt, "44", []string{"KATA_SERVER=http://agent.invalid"}, gateway, &out)
		if len(asked) == 0 || slices.ContainsFunc(asked, func(s string) bool { return s != "http://agent.invalid" }) {
			t.Errorf("asked %q", asked)
		}
		if !strings.HasPrefix(out.String(), "tern-kata: this agent may miss messages: its record was not published: ") || strings.Count(out.String(), "\n") != 1 {
			t.Errorf("tag %q: said %q", tag, out.String())
		}
	}
	if got := os.Getenv("KATA_SERVER"); got != "http://shell.invalid" {
		t.Errorf("the environment stayed %q", got)
	}
}

// A second copy of a coordinator is told that it stays where it was started.
func TestTheWrapperSaysThatACoordinatorDoesNotMove(t *testing.T) {
	state := t.TempDir()
	prompt := filepath.ToSlash(filepath.Join(state, data.AgentPromptsFolder, "prompt-1.md"))
	putFile(t, prompt, "task")
	putFile(t, filepath.Join(state, data.AgentsFile), fmt.Sprintf(`{"agents":[{"block":"31","issue_uid":"u","prompt_file":"%s"}]}`, prompt))
	putFile(t, filepath.Join(state, data.TeamsFile), `{"teams":[{"parent_uid":"u","coordinator_block":"31"}]}`)
	var out strings.Builder
	moveAgentHere(LaunchPlan{Operands: []string{os.Args[0]}}, prompt, "44", os.Environ(), data.NewGateway(data.LocateWithKata), &out)
	if want := "tern-kata: a Team's coordinator does not move from block 31; this copy gets no messages.\n"; out.String() != want {
		t.Errorf("said %q", out.String())
	}
}
