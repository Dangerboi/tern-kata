package data

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"go.kenn.io/kit/consolewindow"
)

// Tern's agent list covers agent blocks and shells running omp: a Claude Code, pi or Codex line typed into a shell is in no
// window's relay, and a process with no window hears none. The session daemon knows the state of every running pane and says it
// with `tern events --filter status_changed`, which starts with a line for each, so one that is asked anew holds the state as it
// is now, after a restart or a missed change alike. It says working, waiting and idle only; whether a program exited is what
// `tern ls` says of its block. programstates.luau does this for a window; this file does it for a process that hears no window.

// statesWait bounds the ask of one window. It ends sooner, once every running block of an agent in that window has its line, or
// once nothing more was printed for statesQuiet: Tern prints the line of every pane it knows at once.
const (
	statesWait  = 2 * time.Second
	statesQuiet = time.Second
)

var statesArgs = []string{"events", "--filter", "status_changed"}

// tailStates is what `tern events` prints until it has said each of the wanted blocks. A variable so that tests answer for Tern.
var tailStates = execTailStates

// daemonWord is what the daemon says of a pane. bare is an idle with no outcome, which Tern also says of a pane whose program
// has reported nothing.
type daemonWord struct {
	state model.AgentStateWord
	bare  bool
}

// statusLine is the pane and word of a line of `tern events`, ok only for a status_changed line.
func statusLine(line []byte) (block string, word daemonWord, ok bool) {
	var event struct {
		Event   string               `json:"event"`
		Pane    uint64               `json:"pane"`
		State   model.AgentStateWord `json:"state"`
		Outcome string               `json:"outcome"`
	}
	if json.Unmarshal(line, &event) != nil || event.Event != "status_changed" {
		return "", daemonWord{}, false
	}
	return strconv.FormatUint(event.Pane, 10), daemonWord{state: event.State, bare: event.State == model.AgentIdle && event.Outcome == ""}, true
}

// execTailStates runs `tern args`, which does not end by itself, and returns the lines it printed until it had one for each of
// the wanted blocks, or for statesWait. It fails when Tern said no pane's state.
func execTailStates(ctx context.Context, args, wanted []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, statesWait)
	defer cancel()
	name := "tern"
	if _, err := exec.LookPath(name); err != nil {
		name = cmp.Or(os.Getenv("TERN_EXE"), name)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	consolewindow.Hide(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	for _, block := range wanted {
		missing[block] = true
	}
	var out bytes.Buffer
	var quiet *time.Timer
	for scanner := bufio.NewScanner(stdout); len(missing) > 0 && scanner.Scan(); {
		if quiet == nil {
			quiet = time.AfterFunc(statesQuiet, cancel)
			defer quiet.Stop()
		} else {
			quiet.Reset(statesQuiet)
		}
		block, _, ok := statusLine(scanner.Bytes())
		if !ok {
			continue
		}
		delete(missing, block)
		out.Write(scanner.Bytes())
		out.WriteByte('\n')
	}
	if len(missing) == 0 {
		cancel()
	}
	err = cmd.Wait() // killed here when it was still listening
	if out.Len() > 0 {
		return out.Bytes(), nil
	}
	return nil, cmp.Or(err, errors.New("tern events said no pane's state"))
}

// startedSince says `tern-kata agent` ran the line of the prompt file again after the states at saved were written.
func startedSince(prompt, saved string) bool {
	run, runErr := os.Stat(prompt + AgentRunSuffix)
	states, err := os.Stat(saved)
	return runErr == nil && err == nil && run.ModTime().After(states.ModTime())
}

// daemonStated reports whether an agent's state comes from the daemon here, because no window may relay it. An omp agent is in
// Tern's list, and a program tern-kata does not know may report nothing, which the daemon calls idle.
func daemonStated(e model.AgentEntry) bool {
	switch e.Runs() {
	case program.Claude, program.Pi, program.Codex:
		return true
	}
	return false
}

// daemonStates is the daemon's word of the running blocks of those entries, asking the windows that hold one at the same time:
// every tern command is said to work on one window's sessions (windowListings), though Tern 1.0.7 prints every window's panes to
// each `tern events`. failed says a window gave no answer.
func daemonStates(ctx context.Context, listings []windowListing, entries []model.AgentEntry) (said map[string]daemonWord, failed bool) {
	// With other windows open, the first listing repeats one of theirs, which names its window.
	if len(listings) > 1 {
		listings = listings[1:]
	}
	said = map[string]daemonWord{}
	var mu sync.Mutex
	var asks sync.WaitGroup
	for _, l := range listings {
		var wanted []string
		for _, e := range entries {
			holds := slices.Contains(l.parked, e.Block) ||
				slices.ContainsFunc(l.sessions, func(s ternSession) bool { return slices.Contains(s.blocks, e.Block) })
			if daemonStated(e) && holds && !slices.Contains(l.exited, e.Block) && !slices.Contains(l.asleep, e.Block) {
				wanted = append(wanted, e.Block)
			}
		}
		if wanted == nil {
			continue
		}
		args := statesArgs
		if !l.own {
			args = append(slices.Clone(statesArgs), "--window", l.window)
		}
		asks.Go(func() {
			out, err := tailStates(ctx, args, wanted)
			mu.Lock()
			defer mu.Unlock()
			failed = failed || err != nil
			for line := range bytes.Lines(out) {
				if block, word, ok := statusLine(line); ok {
					said[block] = word
				}
			}
		})
	}
	asks.Wait()
	return said, failed
}

// agentStates is each agent's state for a process that hears no relay: what the latest relay saved beside the agents file,
// and over it, for the agents no relay may cover, what Tern says now: exited from `tern ls`, else the daemon's word. A bare
// idle counts only for an agent that had a state before. A Tern that does not answer leaves the saved ones.
func (g *Gateway) agentStates(ctx context.Context, agentsFile string, entries []model.AgentEntry) ([]model.AgentState, error) {
	states, err := readAgentStates(filepath.Join(filepath.Dir(agentsFile), AgentStatesFile))
	if err != nil || !slices.ContainsFunc(entries, daemonStated) {
		return states, err
	}
	listings, err := g.windowListings(ctx)
	if err != nil {
		return states, nil //nolint:nilerr // the saved states stand while Tern cannot list its windows
	}
	said, failed := daemonStates(ctx, listings, entries)
	held, exited, asleep, typed := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, l := range listings {
		for _, b := range l.typed {
			typed[b] = true
		}
		for _, b := range l.parked {
			held[b] = true
		}
		for _, s := range l.sessions {
			for _, b := range s.blocks {
				held[b] = true
			}
		}
		for _, b := range l.exited {
			exited[b] = true
		}
		for _, b := range l.asleep {
			asleep[b] = true
		}
	}
	for _, e := range entries {
		if !daemonStated(e) {
			continue
		}
		i := slices.IndexFunc(states, func(s model.AgentState) bool { return s.Block == e.Block })
		var saved model.AgentStateWord
		if i >= 0 {
			saved = states[i].State
		}
		word, heard := said[e.Block]
		var state model.AgentStateWord
		switch {
		case exited[e.Block]:
			state = model.AgentExited
		case saved == model.AgentExited && typed[e.Block] && !startedSince(e.PromptFile, filepath.Join(filepath.Dir(agentsFile), AgentStatesFile)):
			// The window saw its line end in a shell that stays; the daemon still says its last word.
			continue
		case heard && (!word.bare || saved != ""):
			state = word.state
		case heard:
			continue
		case held[e.Block] && (saved == model.AgentExited || asleep[e.Block]):
			// It was run again, or sleeps: neither exit nor state is left over.
		case !held[e.Block] && saved != model.AgentExited && !failed:
			// Its block is gone.
		default:
			continue
		}
		switch {
		case state == "":
			if i >= 0 {
				states = slices.Delete(states, i, i+1)
			}
		case i < 0:
			states = append(states, model.AgentState{Block: e.Block, State: state})
		default:
			states[i].State = state
		}
	}
	return states, nil
}
