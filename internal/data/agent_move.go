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

// AgentPidSuffix names, beside the prompt file, the runs of the agent's line that may still live, one line each: the pid, the
// time that process started and the block. Pid 0 is a run whose process is not known: it lives until Tern says its block
// exited or is gone. An entry with no line stands for one in the entry's block, when the agent was run before (AgentRunSuffix
// is there) or this run is in another block.
const AgentPidSuffix = ".pid"

// agentMoveTimeout bounds what a run of an agent's line asks of Tern, and then what it tells the daemon, before the program starts.
const agentMoveTimeout = 3 * time.Second

// ErrCoordinatorStays is MoveAgent's word that the agent is a Team's coordinator, which keeps its block.
var ErrCoordinatorStays = errors.New("a Team's coordinator does not move")

// MoveAgent is `tern-kata agent` starting, in block, the program of the agent whose prompt file is prompt. It records this
// process as one that runs the agent (the Unix wrapper execs the program, elsewhere it waits for it). An entry of another block
// follows when no run of the line lives; else it stays and runsIn is the block the agent runs in. A block has one entry, as
// after a start: another agent's goes, with its files and record, when no run of its line lives, else the entry stays and
// heldBy names its Issue. A Team's coordinator is not moved (ErrCoordinatorStays, runsIn its block): its children write to the
// address it started with. workspace is where the daemon is reached from.
// err says what of the move did not reach where it should; the program starts all the same.
func (g *Gateway) MoveAgent(ctx context.Context, workspace, prompt, block string) (runsIn, heldBy string, err error) {
	if _, err := os.Stat(prompt); err != nil {
		return "", "", nil //nolint:nilerr // the agent's files are gone: there is nothing to follow
	}
	state := filepath.Dir(filepath.Dir(prompt))
	claim, err := g.claimAgent(ctx, state, prompt, block)
	if claim.from != "" || len(claim.gone) > 0 {
		err = errors.Join(err, g.followAgent(ctx, workspace, state, claim))
	}
	return claim.runsIn, claim.heldBy, err
}

// agentClaim is what claimAgent did: entry is the agent's as it is now, from the block it left ("" when it did not move) with
// the address it had there, and gone the entries of agents that no longer run in the block it is in. runsIn and heldBy are
// MoveAgent's.
type agentClaim struct {
	entry          model.AgentEntry
	from, address  string
	gone           []model.AgentEntry
	runsIn, heldBy string
}

// claimAgent is MoveAgent's one step: of two runs at once, the lock on the pid file lets the second see the first. Whatever
// it finds, this run is then on file.
func (g *Gateway) claimAgent(ctx context.Context, state, prompt, block string) (claim agentClaim, err error) {
	record, err := os.OpenFile(prompt+AgentPidSuffix, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return claim, err
	}
	defer record.Close()
	if err := filelock.Wait(record, agentMoveTimeout); err != nil {
		return claim, err
	}
	defer filelock.Unlock(record)
	recorded, err := io.ReadAll(record)
	if err != nil {
		return claim, err
	}
	defer func() { err = errors.Join(err, recordRun(record, recorded, block)) }()
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	agentsFile := filepath.Join(state, AgentsFile)
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return claim, err
	}
	// No entry: the first run can start before the Pane has written it.
	i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.PromptFile == prompt })
	if i < 0 {
		return claim, nil
	}
	ours := entries[i]
	from := ours.Block
	var runsIn string
	recorded, runsIn = g.liveRuns(ctx, prompt, recorded, from, block)
	if from != block {
		teams, err := ReadTeams(filepath.Join(state, TeamsFile))
		if err != nil {
			return claim, err
		}
		if slices.ContainsFunc(teams, func(t model.Team) bool { return t.CoordinatorBlock == from && t.ParentUID == ours.IssueUID }) {
			claim.runsIn = from
			return claim, ErrCoordinatorStays
		}
		if claim.runsIn = runsIn; runsIn != "" {
			return claim, nil
		}
	}
	var others []model.AgentEntry
	for _, other := range entries {
		if other.Block != block || other.PromptFile == prompt {
			continue
		}
		var theirs []byte
		if other.PromptFile != "" {
			theirs, _ = os.ReadFile(other.PromptFile + AgentPidSuffix)
		}
		if _, claim.runsIn = g.liveRuns(ctx, other.PromptFile, theirs, block, block); claim.runsIn != "" {
			claim.heldBy = cmp.Or(other.IssueRef, "another Issue")
			return claim, nil
		}
		others = append(others, other)
	}
	if from == block && others == nil {
		return claim, nil
	}
	_, err = UpdateAgents(agentsFile, func(list []model.AgentEntry) []model.AgentEntry {
		claim = agentClaim{}
		j := slices.IndexFunc(list, func(e model.AgentEntry) bool { return e.PromptFile == prompt && e.Block == from })
		if j < 0 {
			return list // stopped or retired meanwhile
		}
		here := func(e model.AgentEntry) bool { return e.Block == block && e.PromptFile != prompt }
		// Another agent came to the block since it was looked at.
		if k := slices.IndexFunc(list, func(e model.AgentEntry) bool {
			return here(e) && !slices.ContainsFunc(others, func(o model.AgentEntry) bool { return o.PromptFile == e.PromptFile })
		}); k >= 0 {
			claim.runsIn, claim.heldBy = block, cmp.Or(list[k].IssueRef, "another Issue")
			return list
		}
		if e := &list[j]; from != block {
			claim.from, claim.address = from, e.Address
			moveEntry(e, block)
		}
		claim.entry = list[j]
		return slices.DeleteFunc(list, func(e model.AgentEntry) bool {
			if here(e) {
				claim.gone = append(claim.gone, e)
			}
			return here(e)
		})
	})
	if err != nil {
		return agentClaim{}, err
	}
	return claim, nil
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

// liveRuns is the lines of recorded whose run may still live, and the block of the first, for the agent whose entry is in
// block from; here is the block of the run that asks. A suspended process lives; a pid that now belongs to a process started at
// another time was reused. A run whose process is not known lives while Tern lists its block and not as exited, and while
// Tern cannot say.
func (g *Gateway) liveRuns(ctx context.Context, prompt string, recorded []byte, from, here string) (lines []byte, runsIn string) {
	var pid int
	var started uint64
	var in string
	if _, err := fmt.Sscan(string(recorded), &pid, &started, &in); err != nil {
		// An earlier run, by a tern-kata that kept no process, wrote its note; the first run has none yet.
		recorded = nil
		if _, ran := os.Stat(prompt + AgentRunSuffix); from != here || ran == nil {
			recorded = fmt.Appendf(nil, "0 0 %s\n", from)
		}
	}
	for line := range bytes.Lines(recorded) {
		if _, err := fmt.Sscan(string(line), &pid, &started, &in); err != nil {
			continue
		}
		lives := in == here
		switch {
		case pid != 0:
			now, running := worker.ProcessStarted(pid)
			lives = running && (started == 0 || now == 0 || now == started)
		case !lives:
			listed, _, err := g.blockListing(ctx, true)
			lives = err != nil || len(listed.live) == 0 || listed.live[in] && !listed.exited[in]
		}
		if lives {
			lines, runsIn = append(lines, line...), cmp.Or(runsIn, in)
		}
	}
	return lines, runsIn
}

// recordRun writes lines, the runs that may still live, and this process.
func recordRun(record *os.File, lines []byte, block string) error {
	pid := os.Getpid()
	started, _ := worker.ProcessStarted(pid)
	if err := record.Truncate(0); err != nil {
		return err
	}
	_, err := record.WriteAt(fmt.Appendf(lines, "%d %d %s\n", pid, started, block), 0)
	return err
}

// followAgent points what else names the moved agent's old block at its new one: the Crunch run it leads or works for, the
// Team that started it, and its Agent record, by which other hosts reach it. The record is published first, within its own time
// limit; then the old record and what the replaced agents leave are removed, their worktrees left for the Agent card. What
// could not be written or told, or kept for later, is returned.
func (g *Gateway) followAgent(ctx context.Context, workspace, state string, claim agentClaim) error {
	e := claim.entry
	var err error
	if claim.from != "" {
		if ferr := g.followBlock(state, claim.from, e); ferr != nil {
			err = fmt.Errorf("the Crunch run or Team was not updated: %w", ferr)
		}
		if e.ProjectID != 0 && e.IssueUID != "" {
			err = errors.Join(err, g.publishMoved(ctx, workspace, state, e))
		}
	}
	var records []model.AgentEntry
	if claim.from != "" {
		old := e
		old.Block, old.Address = claim.from, claim.address
		records = append(records, old)
	}
	var addresses []model.AgentEntry
	for _, other := range claim.gone {
		removePrompt(other.PromptFile)
		// A replaced agent of the same Issue had the key the moved agent's record has now: only another address is left of it.
		switch {
		case other.IssueUID != e.IssueUID:
			records = append(records, other)
		case other.Address != "" && other.Address != e.Address:
			addresses = append(addresses, other)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	return errors.Join(err, g.removeAgentRecordsOf(ctx, records), g.clearAddresses(ctx, workspace, addresses))
}

// clearAddresses clears what is left at the address of each entry, its record aside. One of a daemon that cannot be told is
// held as a removal of no block, which clears the address alone.
func (g *Gateway) clearAddresses(ctx context.Context, workspace string, entries []model.AgentEntry) error {
	var held []model.PendingRemoval
	var errs []error
	for _, e := range entries {
		daemon, _, err := g.daemonOf(ctx, workspace)
		if e.DaemonUID != "" && (err != nil || e.OnOtherDaemon(daemon)) {
			p := pendingOf(e)
			p.Block = ""
			held = append(held, p)
			continue
		}
		if err == nil {
			err = g.withDaemon(ctx, workspace, func(c *Client) error {
				return c.ClearAgentAddress(ctx, model.ClearAgentAddress{ProjectID: e.ProjectID, UID: e.IssueUID, Actor: model.AgentAddressActor(e.Address), Address: e.Address})
			})
		}
		errs = append(errs, err)
	}
	return errors.Join(append(errs, g.holdRemovals(held))...)
}

// publishMoved publishes the record of the agent of e in the block it moved to.
func (g *Gateway) publishMoved(ctx context.Context, workspace, state string, e model.AgentEntry) error {
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	daemon, _, err := g.daemonOf(ctx, workspace)
	switch {
	case err != nil:
	case e.OnOtherDaemon(daemon):
		err = errors.New("its kata daemon could not be reached")
	default:
		dirs, _ := g.workerDirs()
		_, err = g.publishAgent(ctx, workspace, agentDirs{config: dirs.Config, state: state}, filepath.Join(state, AgentsFile), e)
	}
	if err != nil {
		return fmt.Errorf("its record was not published: %w", err)
	}
	return nil
}

// followBlock moves what the Crunch runs and the Teams keep by block from the block from to e's.
func (g *Gateway) followBlock(state, from string, e model.AgentEntry) error {
	crunch := updateCrunchDoc(CrunchFile(state), func(d *crunchDoc) error {
		changed := false
		for i := range d.Runs {
			r := &d.Runs[i]
			if r.LeadBlock == from {
				if r.LeadTeammate != "" {
					r.PastTeammates = append(r.PastTeammates, r.LeadTeammate)
				}
				r.LeadBlock, r.LeadAddress, r.LeadTeammate, changed = e.Block, e.Address, e.Teammate+"-"+e.Block, true
				// It was gone only until it ran again here.
				if r.State == model.CrunchPaused && r.Pause == model.CrunchPauseLeadGone {
					r.LeadWait = nil
					_ = runAgain(r, g.now().UTC().Truncate(time.Second))
				}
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
	if errors.Is(crunch, errCrunchUnchanged) {
		crunch = nil
	}
	isChild := func(c model.TeamChild) bool { return c.Block == from && c.UID == e.IssueUID }
	teamsFile := filepath.Join(state, TeamsFile)
	teams, err := ReadTeams(teamsFile)
	if err == nil && slices.ContainsFunc(teams, func(t model.Team) bool { return slices.ContainsFunc(t.Children, isChild) }) {
		_, _, err = g.updateTeams(teamsFile, func(list []model.Team) []model.Team {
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
	return errors.Join(crunch, err)
}
