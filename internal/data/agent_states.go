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
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"go.kenn.io/kit/consolewindow"
)

// Tern's agent list, and so the relay a window sends, covers agent blocks and shells running omp: it has no Claude Code, pi or
// Codex agent. The session daemon knows the state of every pane and says it with `tern events --filter status_changed`, which
// starts with a line for every running pane, so one that is asked anew holds the state as it is now, after a restart or a
// missed change alike. programstates.luau does this for a window; this file does it for a process that hears no window.

const (
	// statesWait bounds the whole ask, and statesQuiet ends it: the daemon writes the running panes' lines at once and says
	// nothing about having written the last.
	statesWait  = 2 * time.Second
	statesQuiet = 200 * time.Millisecond
)

var statesArgs = []string{"events", "--filter", "status_changed"}

// tailStates is what `tern events` prints at once. A variable so that tests answer for Tern.
var tailStates = execTailStates

// statusLine is the pane and state of a line of `tern events`, ok only for a status_changed line.
func statusLine(line []byte) (block string, state model.AgentStateWord, ok bool) {
	var event struct {
		Event string               `json:"event"`
		Pane  uint64               `json:"pane"`
		State model.AgentStateWord `json:"state"`
	}
	if json.Unmarshal(line, &event) != nil || event.Event != "status_changed" {
		return "", "", false
	}
	return strconv.FormatUint(event.Pane, 10), event.State, true
}

// execTailStates runs `tern args`, which does not end by itself, and returns what it printed until it was quiet.
func execTailStates(ctx context.Context, args []string) ([]byte, error) {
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
	var out bytes.Buffer
	var quiet *time.Timer
	for scanner := bufio.NewScanner(stdout); scanner.Scan(); {
		line := scanner.Bytes()
		if _, _, ok := statusLine(line); !ok {
			continue
		}
		if quiet == nil {
			quiet = time.AfterFunc(statesQuiet, cancel)
		} else {
			quiet.Reset(statesQuiet)
		}
		out.Write(line)
		out.WriteByte('\n')
	}
	err = cmd.Wait() // killed here when it was still listening
	if quiet != nil {
		quiet.Stop()
		return out.Bytes(), nil
	}
	return nil, cmp.Or(err, errors.New("tern events said no pane's state"))
}

// daemonStated reports whether an agent's state comes from the daemon here, because no window relays it. An omp agent is in
// Tern's list, and a program tern-kata does not know may report nothing, which the daemon calls idle.
func daemonStated(e model.AgentEntry) bool {
	switch e.Runs() {
	case program.Claude, program.Pi, program.Codex:
		return true
	}
	return false
}

// daemonStates is the state of every running pane, in every open window: Tern shows one window's sessions to each ask, as it
// does `tern ls` (windowListings). A window that does not answer fails the whole ask.
func (g *Gateway) daemonStates(ctx context.Context) (map[string]model.AgentStateWord, error) {
	keys, err := g.ternWindowKeys(ctx)
	if err != nil {
		return nil, err
	}
	asks := [][]string{statesArgs}
	if keys != nil {
		asks = asks[:0]
		for _, key := range keys {
			asks = append(asks, append(slices.Clone(statesArgs), "--window", key))
		}
	}
	now := map[string]model.AgentStateWord{}
	for _, args := range asks {
		out, err := tailStates(ctx, args)
		if err != nil {
			return nil, err
		}
		for line := range bytes.Lines(out) {
			if block, state, ok := statusLine(line); ok {
				now[block] = state
			}
		}
	}
	return now, nil
}

// agentStates is each agent's state for a process that hears no relay: what the latest relay saved beside the agents file,
// and over it, for the agents no relay covers, what the daemon says now. A Tern that does not answer leaves the saved ones.
func (g *Gateway) agentStates(ctx context.Context, agentsFile string, entries []model.AgentEntry) ([]model.AgentState, error) {
	states, err := readAgentStates(filepath.Join(filepath.Dir(agentsFile), AgentStatesFile))
	if err != nil || !slices.ContainsFunc(entries, daemonStated) {
		return states, err
	}
	now, err := g.daemonStates(ctx)
	if err != nil {
		return states, nil //nolint:nilerr // a Tern that does not answer is no error here
	}
	var exited map[string]bool
	listed := false
	for _, e := range entries {
		if !daemonStated(e) {
			continue
		}
		i := slices.IndexFunc(states, func(s model.AgentState) bool { return s.Block == e.Block })
		state, running := now[e.Block]
		if !running {
			// The daemon says nothing of a program that exited; `tern ls` names a block kept open after one.
			if i >= 0 && states[i].State == model.AgentExited {
				continue
			}
			if !listed {
				listing, _, err := g.blockListing(ctx, false)
				if err == nil {
					exited = listing.exited
				}
				listed = true
			}
			if exited[e.Block] {
				state, running = model.AgentExited, true
			}
		}
		switch {
		case running && i < 0:
			states = append(states, model.AgentState{Block: e.Block, State: state})
		case running:
			states[i].State = state
		case i >= 0:
			states = slices.Delete(states, i, i+1)
		}
	}
	return states, nil
}
