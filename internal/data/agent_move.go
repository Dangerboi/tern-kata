package data

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// AgentPidSuffix names, beside the prompt file, the processes that run the agent's line and may still live, one line each: the
// pid, the time that process started and the block.
const AgentPidSuffix = ".pid"

// agentMoveTimeout bounds what a run of an agent's line asks of Tern, and then what it tells the daemon, before the program starts.
const agentMoveTimeout = 3 * time.Second

// MoveAgent is `tern-kata agent` starting, in block, the program of the agent whose prompt file is prompt. It records this
// process as one that runs the agent (the Unix wrapper execs the program, elsewhere it waits for it). An entry of another block
// follows when no recorded process lives, or, with none recorded, when Tern lists that block as exited or not at all; else the
// entry stays and runsIn is the block the agent runs in. A block has one entry, as after a start: another agent's goes when that
// agent is gone by the same rule, as when its block closes, else the entry stays and heldBy names its Issue. A Team's
// coordinator is not moved: its children write to the address it started with. workspace is where the daemon is reached from.
// err says what of the move did not reach where it should; the program starts all the same.
func (g *Gateway) MoveAgent(ctx context.Context, workspace, prompt, block string) (runsIn, heldBy string, err error) {
	if _, err := os.Stat(prompt); err != nil {
		return "", "", nil //nolint:nilerr // the agent's files are gone: there is nothing to follow
	}
	state := filepath.Dir(filepath.Dir(prompt))
	claim, err := g.claimAgent(ctx, state, prompt, block)
	if claim.from != "" || len(claim.gone) > 0 {
		err = errors.Join(err, g.followAgent(ctx, workspace, state, claim))
	} else {
		claim.locks.release()
	}
	return claim.runsIn, claim.heldBy, err
}

// agentClaim is what claimAgent did: entry is the agent's as it is now, from the block it left ("" when it did not move) with
// the address it had there, and gone the entries of agents gone from the block it is in, their worktree locks held. runsIn and
// heldBy are MoveAgent's.
type agentClaim struct {
	entry          model.AgentEntry
	from, address  string
	gone           []model.AgentEntry
	locks          leavingLocks
	runsIn, heldBy string
}

// claimAgent is MoveAgent's one step: of two runs at once, the lock on the pid file lets the second see the first.
func (g *Gateway) claimAgent(ctx context.Context, state, prompt, block string) (agentClaim, error) {
	var none agentClaim
	record, err := os.OpenFile(prompt+AgentPidSuffix, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return none, err
	}
	defer record.Close()
	if err := filelock.Wait(record, agentMoveTimeout); err != nil {
		return none, err
	}
	defer filelock.Unlock(record)
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	recorded, err := io.ReadAll(record)
	if err != nil {
		return none, err
	}
	agentsFile := filepath.Join(state, AgentsFile)
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return none, err
	}
	var claim agentClaim
	// No entry: the first run can start before the Pane has written it.
	if i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.PromptFile == prompt }); i >= 0 {
		ours := entries[i]
		from := ours.Block
		if from != block {
			teams, err := ReadTeams(filepath.Join(state, TeamsFile))
			if err != nil {
				return none, err
			}
			if slices.ContainsFunc(teams, func(t model.Team) bool { return t.CoordinatorBlock == from && t.ParentUID == ours.IssueUID }) {
				return none, nil
			}
			claim.runsIn = g.agentRunsIn(ctx, recorded, from)
		}
		var others []model.AgentEntry
		for _, other := range entries {
			if claim.runsIn != "" || other.Block != block || other.PromptFile == prompt {
				continue
			}
			var theirs []byte
			if other.PromptFile != "" {
				theirs, _ = os.ReadFile(other.PromptFile + AgentPidSuffix)
			}
			if claim.runsIn = g.agentRunsIn(ctx, theirs, block); claim.runsIn != "" {
				claim.heldBy = cmp.Or(other.IssueRef, "another Issue")
			}
			others = append(others, other)
		}
		if claim.runsIn == "" && (from != block || others != nil) {
			claim.locks = g.lockLeaving(ctx, others)
			if _, err := g.dropEntries(ctx, agentsFile, entries, func(list []model.AgentEntry) (kept, dropped []model.AgentEntry) {
				claim.from, claim.address, claim.runsIn, claim.heldBy = "", "", "", ""
				j := slices.IndexFunc(list, func(e model.AgentEntry) bool { return e.PromptFile == prompt && e.Block == from })
				if j < 0 {
					return list, nil // stopped or retired meanwhile
				}
				gone := func(e model.AgentEntry) bool {
					return slices.ContainsFunc(others, func(o model.AgentEntry) bool { return o.PromptFile == e.PromptFile })
				}
				// Another agent came to the block since it was looked at.
				if k := slices.IndexFunc(list, func(e model.AgentEntry) bool { return e.Block == block && e.PromptFile != prompt && !gone(e) }); k >= 0 {
					claim.runsIn, claim.heldBy = block, cmp.Or(list[k].IssueRef, "another Issue")
					return list, nil
				}
				if e := &list[j]; from != block {
					claim.from, claim.address = from, e.Address
					moveEntry(e, block)
				}
				claim.entry = list[j]
				for _, e := range list {
					if e.Block == block && e.PromptFile != prompt {
						dropped = append(dropped, e)
					} else {
						kept = append(kept, e)
					}
				}
				return kept, dropped
			}, &claim.gone); err != nil {
				claim.locks.release()
				return none, err
			}
		}
	}
	return claim, recordRun(record, recorded, block)
}

// moveEntry has the entry follow its agent to block.
func moveEntry(e *model.AgentEntry, block string) {
	if e.Address != "" {
		e.Address = strings.TrimSuffix(e.Address, "-"+e.Block) + "-" + block
	}
	// The shell is the person's: no automatic close may reach it.
	if e.Background {
		e.Background, e.Placement = false, model.AgentTab
	}
	e.MovedFrom = cmp.Or(e.MovedFrom, e.Block)
	if e.MovedFrom == block {
		e.MovedFrom = ""
	}
	e.Block, e.Open, e.MissingSince, e.AddressUsedBy = block, false, nil, ""
}

// livingRuns is the lines of recorded whose process still runs, a suspended one included, and the block of the first. A pid
// that now belongs to a process started at another time was reused. any says recorded names a process at all.
func livingRuns(recorded []byte) (lines []byte, block string, any bool) {
	for line := range bytes.Lines(recorded) {
		var pid int
		var started uint64
		var in string
		if _, err := fmt.Sscan(string(line), &pid, &started, &in); err != nil {
			continue
		}
		any = true
		if now, running := worker.ProcessStarted(pid); running && (started == 0 || now == 0 || now == started) {
			lines, block = append(lines, line...), cmp.Or(block, in)
		}
	}
	return lines, block, any
}

// agentRunsIn is the block in which the agent of recorded runs, whose entry is in block, and "" when it is gone. With no run
// recorded, by a tern-kata that kept none, Tern answers for the block; a Tern that cannot say means the agent may still run.
func (g *Gateway) agentRunsIn(ctx context.Context, recorded []byte, block string) string {
	if _, in, any := livingRuns(recorded); any {
		return in
	}
	listed, _, err := g.blockListing(ctx, true)
	if err == nil && len(listed.live) > 0 && (!listed.live[block] || listed.exited[block]) {
		return ""
	}
	return block
}

// recordRun adds this process to the living runs of recorded, and drops the others.
func recordRun(record *os.File, recorded []byte, block string) error {
	lines, _, _ := livingRuns(recorded)
	pid := os.Getpid()
	started, _ := worker.ProcessStarted(pid)
	if err := record.Truncate(0); err != nil {
		return err
	}
	_, err := record.WriteAt(fmt.Appendf(lines, "%d %d %s\n", pid, started, block), 0)
	return err
}

// followAgent points what else names the moved agent's old block at its new one: the Crunch run it leads or works for, the
// Team that started it, and its Agent record, by which other hosts reach it. The agents it replaced are retired as agents
// whose blocks closed. The daemon has its own time limit; only a failure to tell it, or to keep what it must be told later,
// is returned.
func (g *Gateway) followAgent(ctx context.Context, workspace, state string, claim agentClaim) error {
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	e := claim.entry
	if claim.from != "" {
		g.followBlock(state, claim.from, e)
	}
	// Before the record of the moved agent is published: a replaced agent of its Issue had the same key.
	err := g.retireAgents(ctx, claim.gone, claim.locks)
	if claim.from == "" {
		return err
	}
	old := e
	old.Block, old.Address = claim.from, claim.address
	err = errors.Join(err, g.removeAgentRecordsOf(ctx, []model.AgentEntry{old}))
	if e.ProjectID == 0 || e.IssueUID == "" {
		return err
	}
	daemon, _, derr := g.daemonOf(ctx, workspace)
	if derr == nil && !e.OnOtherDaemon(daemon) {
		dirs, _ := g.workerDirs()
		_, derr = g.publishAgent(ctx, workspace, agentDirs{config: dirs.Config, state: state}, filepath.Join(state, AgentsFile), e)
	}
	if derr != nil {
		err = errors.Join(err, fmt.Errorf("its record was not published: %w", derr))
	}
	return err
}

// followBlock moves what the Crunch runs and the Teams keep by block from the block from to e's.
func (g *Gateway) followBlock(state, from string, e model.AgentEntry) {
	_ = updateCrunchDoc(CrunchFile(state), func(d *crunchDoc) error {
		changed := false
		for i := range d.Runs {
			r := &d.Runs[i]
			if r.LeadBlock == from {
				if r.LeadTeammate != "" {
					r.PastTeammates = append(r.PastTeammates, r.LeadTeammate)
				}
				r.LeadBlock, r.LeadAddress, r.LeadTeammate, changed = e.Block, e.Address, e.Teammate+"-"+e.Block, true
			}
			for j := range r.Issues {
				t := &r.Issues[j]
				if t.LeadBlock == from {
					t.LeadBlock, changed = e.Block, true
				}
				if t.Block == from {
					t.Block, changed = e.Block, true
					crunchNameAgent(t, e)
				}
			}
		}
		if !changed {
			return errCrunchUnchanged
		}
		return nil
	})
	isChild := func(c model.TeamChild) bool { return c.Block == from && c.UID == e.IssueUID }
	teamsFile := filepath.Join(state, TeamsFile)
	if teams, err := ReadTeams(teamsFile); err == nil && slices.ContainsFunc(teams, func(t model.Team) bool { return slices.ContainsFunc(t.Children, isChild) }) {
		_, _, _ = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
			for i := range list {
				for j := range list[i].Children {
					if isChild(list[i].Children[j]) {
						list[i].Children[j].Block = e.Block
					}
				}
			}
			return list
		})
	}
}
