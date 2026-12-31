package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

// answerStates makes `tern events` print lines, or fail with err, for one test, and counts the asks.
func answerStates(t *testing.T, lines string, err error) *int {
	t.Helper()
	asked := 0
	old := tailStates
	t.Cleanup(func() { tailStates = old })
	tailStates = func(_ context.Context, args []string) ([]byte, error) {
		if !slices.Equal(args, statesArgs) {
			t.Fatalf("asked tern %q", args)
		}
		asked++
		return []byte(lines), err
	}
	return &asked
}

// stateOf is block=state for every agent ReadAllAgents returns.
func stateOf(t *testing.T, g *Gateway) string {
	t.Helper()
	all, err := g.ReadAllAgents()
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, a := range all {
		words = append(words, a.Block+"="+string(a.State))
	}
	return strings.Join(words, " ")
}

func TestAgentStatesWithNoRelayComeFromTheDaemonForTheProgramsNoWindowCovers(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){
		"ls --json": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":5,"exited":1},{"id":1,"exited":null}]}]}],"parked":[]}`),
	})
	putAgents(t, filepath.Join(dirs.State, AgentsFile),
		model.AgentEntry{Block: "1", Program: program.Claude},
		model.AgentEntry{Block: "2", Program: program.Pi},
		model.AgentEntry{Block: "3", Program: program.Codex},
		model.AgentEntry{Block: "4", Program: program.Claude},
		model.AgentEntry{Block: "5", Program: program.Codex},
		model.AgentEntry{Block: "6"}, // omp
		model.AgentEntry{Block: "7", Program: program.Other},
	)
	// What a window saw before it closed: 1 has since finished, 4's block sleeps and 5 was killed.
	saved := []model.AgentState{{Block: "1", State: model.AgentWorking}, {Block: "4", State: model.AgentWorking},
		{Block: "5", State: model.AgentWorking}, {Block: "6", State: model.AgentWorking}}
	if r := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: saved})); r.Err != nil {
		t.Fatal(r.Err)
	}
	answerStates(t, `{"event":"status_changed","pane":1,"state":"idle","outcome":"done"}
{"event":"status_changed","pane":2,"state":"working"}
{"event":"status_changed","pane":3,"state":"waiting_input"}
{"event":"status_changed","pane":6,"state":"idle"}
{"event":"status_changed","pane":7,"state":"idle"}
`, nil)
	// 5 exited, so ReadRunningAgents leaves it out; omp and the unknown program keep what a window saved.
	if got, want := stateOf(t, g), "1=idle 2=working 3=waiting_input 4= 5=exited 6=working 7="; got != want {
		t.Fatalf("states %q, want %q", got, want)
	}
	running, err := g.ReadRunningAgents()
	if err != nil || len(running) != 6 {
		t.Fatalf("running %+v, %v", running, err)
	}
}

func TestAgentStatesAskEveryWindow(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){
		"inspect --json": ternOut(`{"clients":[{"kind":"window","window":""},{"kind":"remote","window":"w2"}]}`),
	})
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", Program: program.Claude}, model.AgentEntry{Block: "2", Program: program.Pi})
	old := tailStates
	t.Cleanup(func() { tailStates = old })
	tailStates = func(_ context.Context, args []string) ([]byte, error) {
		if args[len(args)-1] == "w2" {
			return []byte(`{"event":"status_changed","pane":2,"state":"waiting_input"}`), nil
		}
		return []byte(`{"event":"status_changed","pane":1,"state":"working"}`), nil
	}
	if got := stateOf(t, g); got != "1=working 2=waiting_input" {
		t.Fatalf("states %q", got)
	}
}

func TestAgentStatesKeepWhatWasSavedWhenTheDaemonSaysNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, nil)
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", Program: program.Claude})
	if r := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: []model.AgentState{{Block: "1", State: model.AgentWorking}}})); r.Err != nil {
		t.Fatal(r.Err)
	}
	answerStates(t, "", errors.New("no daemon"))
	if got := stateOf(t, g); got != "1=working" {
		t.Fatalf("states %q", got)
	}
}

func TestAgentStatesAskTheDaemonNothingForOmpAlone(t *testing.T) {
	g, dirs := agentGateway(t)
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1"}, model.AgentEntry{Block: "2", Program: program.Other})
	asked := answerStates(t, "", nil)
	stateOf(t, g)
	if *asked != 0 {
		t.Fatalf("asked %d times", *asked)
	}
}

func TestTailingTernStopsOnceItIsQuiet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in tern is a shell script")
	}
	dir := t.TempDir()
	tern := func(script string) {
		if err := os.WriteFile(filepath.Join(dir, "tern"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tern(`echo ' INFO tern: settings loaded'
echo '{"event":"status_changed","pane":4,"state":"working"}'
echo '{"event":"status_changed","pane":5,"state":"idle"}'
exec sleep 30
`)
	start := time.Now()
	out, err := execTailStates(t.Context(), statesArgs)
	want := "{\"event\":\"status_changed\",\"pane\":4,\"state\":\"working\"}\n{\"event\":\"status_changed\",\"pane\":5,\"state\":\"idle\"}\n"
	if err != nil || string(out) != want {
		t.Fatalf("%q, %v", out, err)
	}
	if took := time.Since(start); took >= statesWait {
		t.Fatalf("waited %s for a stream that had gone quiet", took)
	}

	tern("exit 1\n")
	if out, err := execTailStates(t.Context(), statesArgs); err == nil {
		t.Fatalf("a tern that fails said %q", out)
	}
}
