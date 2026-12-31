package data

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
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
	tailStates = func(_ context.Context, args, _ []string) ([]byte, error) {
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
		"ls --json": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":5,"exited":1},{"id":1},{"id":2},{"id":3},{"id":6},{"id":7}]}],
			"parked":[{"id":4,"hibernated":true}]}]}`),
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

func TestAgentStatesAskEveryWindowAtTheSameTime(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){
		"inspect --json": ternOut(`{"clients":[{"kind":"window","window":""},{"kind":"remote","window":"w2"}]}`),
		"ls --json":      ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":1}]}]}]}`),
		"ls --window ":   ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":1}]}]}]}`),
		"ls --window w2": ternOut(`{"sessions":[{"id":3,"tabs":[{"id":4,"blocks":[{"id":2}]}]}]}`),
	})
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", Program: program.Claude}, model.AgentEntry{Block: "2", Program: program.Pi})
	old := tailStates
	t.Cleanup(func() { tailStates = old })
	// Neither window answers until both are being asked.
	var both sync.WaitGroup
	both.Add(2)
	met := make(chan struct{})
	go func() { both.Wait(); close(met) }()
	tailStates = func(ctx context.Context, args, wanted []string) ([]byte, error) {
		both.Done()
		select {
		case <-met:
		case <-time.After(5 * time.Second):
			return nil, errors.New("asked alone")
		}
		if args[len(args)-1] == "w2" && slices.Equal(wanted, []string{"2"}) {
			return []byte(`{"event":"status_changed","pane":2,"state":"waiting_input"}`), nil
		}
		if args[len(args)-1] == "" && slices.Equal(wanted, []string{"1"}) {
			return []byte(`{"event":"status_changed","pane":1,"state":"working"}`), nil
		}
		return nil, fmt.Errorf("asked %q for %q", args, wanted)
	}
	if got := stateOf(t, g); got != "1=working 2=waiting_input" {
		t.Fatalf("states %q", got)
	}
}

func TestAnAgentRunAgainInItsBlockIsNotTakenForGone(t *testing.T) {
	for name, c := range map[string]struct {
		lines string
		err   error
		want  string
	}{
		"the daemon prints nothing of it":  {`{"event":"status_changed","pane":9,"state":"working"}`, nil, "1="},
		"its new program has not reported": {`{"event":"status_changed","pane":1,"state":"idle"}`, nil, "1=idle"},
		"the daemon does not answer":       {"", errors.New("no daemon"), "1="},
	} {
		t.Run(name, func(t *testing.T) {
			g, dirs := agentGateway(t)
			ternScript(g, map[string]func() ([]byte, error){"ls --json": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":1,"exited":null}]}]}]}`)})
			putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", Program: program.Claude})
			if r := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: []model.AgentState{{Block: "1", State: model.AgentExited}}})); r.Err != nil {
				t.Fatal(r.Err)
			}
			answerStates(t, c.lines, c.err)
			if got := stateOf(t, g); got != c.want {
				t.Fatalf("states %q, want %q", got, c.want)
			}
			if running, err := g.ReadRunningAgents(); err != nil || len(running) != 1 {
				t.Fatalf("running %+v, %v", running, err)
			}
		})
	}
}

func TestAnIdleNoProgramReportedIsNoState(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){"ls --json": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":1},{"id":2}]}]}]}`)})
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", Program: program.Claude}, model.AgentEntry{Block: "2", Program: program.Claude})
	answerStates(t, `{"event":"status_changed","pane":1,"state":"idle"}
{"event":"status_changed","pane":2,"state":"idle","outcome":"done"}
`, nil)
	if got := stateOf(t, g); got != "1= 2=idle" {
		t.Fatalf("states %q", got)
	}
}

func TestAgentStatesKeepWhatWasSavedWhenTheDaemonSaysNothing(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){"ls --json": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":1}]}]}]}`)})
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

// An agent typed into a shell that was killed has no exit in `tern ls`, and the daemon goes on saying its last word.
func TestAShellTypedAgentAWindowSawEndStaysEndedUntilItsLineRunsAgain(t *testing.T) {
	g, dirs := agentGateway(t)
	ternScript(g, map[string]func() ([]byte, error){"ls --json": ternOut(`{"sessions":[{"id":1,"tabs":[{"id":2,"blocks":[{"id":1}]}]}]}`)})
	prompt := filepath.Join(t.TempDir(), "prompt-a.md")
	putAgents(t, filepath.Join(dirs.State, AgentsFile), model.AgentEntry{Block: "1", Program: program.Claude, PromptFile: prompt})
	if err := os.WriteFile(prompt+AgentRunSuffix, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(prompt+AgentRunSuffix, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if r := as[model.AgentStatesSaved](t, run(t, g, model.SaveAgentStates{States: []model.AgentState{{Block: "1", State: model.AgentEnded}}})); r.Err != nil {
		t.Fatal(r.Err)
	}
	answerStates(t, `{"event":"status_changed","pane":1,"state":"working"}`+"\n", nil)
	if got := stateOf(t, g); got != "1=ended" {
		t.Fatalf("states %q", got)
	}
	if err := os.Chtimes(prompt+AgentRunSuffix, time.Time{}, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, g); got != "1=working" {
		t.Fatalf("states %q after its line ran again", got)
	}
	// Its block closed since: nothing is left to run it again in.
	ternScript(g, map[string]func() ([]byte, error){"ls --json": ternOut(`{"sessions":[]}`)})
	if err := os.Chtimes(prompt+AgentRunSuffix, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	answerStates(t, "", nil)
	if got := stateOf(t, g); got != "1=" {
		t.Fatalf("states %q with its block gone", got)
	}
}

// The daemon prints nothing for a pane it does not know, so the ask ends once it has said all it has.
func TestTailingTernStopsOnceItSaidAllItKnows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for tern")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tern"), []byte("#!/bin/sh\necho '{\"event\":\"status_changed\",\"pane\":4,\"state\":\"working\"}'\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	start := time.Now()
	out, err := execTailStates(t.Context(), statesArgs, []string{"4", "5"})
	if err != nil || !strings.Contains(string(out), `"pane":4`) {
		t.Fatalf("%q, %v", out, err)
	}
	if took := time.Since(start); took >= statesWait {
		t.Fatalf("waited %s for a pane Tern does not know", took)
	}
}

func TestTailingTernReadsUntilEveryWantedBlockHasItsLine(t *testing.T) {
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

	// A pause between two lines does not end the snapshot.
	tern(`echo ' INFO tern: settings loaded'
echo '{"event":"status_changed","pane":4,"state":"working"}'
sleep 0.5
echo '{"event":"status_changed","pane":5,"state":"idle"}'
exec sleep 30
`)
	start := time.Now()
	out, err := execTailStates(t.Context(), statesArgs, []string{"4", "5"})
	want := "{\"event\":\"status_changed\",\"pane\":4,\"state\":\"working\"}\n{\"event\":\"status_changed\",\"pane\":5,\"state\":\"idle\"}\n"
	if err != nil || string(out) != want {
		t.Fatalf("%q, %v", out, err)
	}
	if took := time.Since(start); took >= statesWait {
		t.Fatalf("waited %s with every block said", took)
	}

	tern("exit 1\n")
	if out, err := execTailStates(t.Context(), statesArgs, []string{"4"}); err == nil {
		t.Fatalf("a tern that fails said %q", out)
	}
}
