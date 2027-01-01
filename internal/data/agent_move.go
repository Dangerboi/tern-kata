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
// exited or is gone, and always for a run in that same block. An entry with no line stands for one in the entry's block, when the
// agent was run before (AgentRunSuffix is there) or this run is in another block.
const AgentPidSuffix = ".pid"

// agentMoveTimeout bounds what a run of an agent's line asks of Tern, and then what it tells the daemon, before the program starts.
const agentMoveTimeout = 3 * time.Second

// agentReturnWait is how long a copy of an agent's line that Tern may have started again leaves the agent to the shell it is in, whose
// own copy may be about to start. agentReturnPoll is how often it looks for that copy, agentReturnAsk how often it asks Tern.
var (
	agentReturnWait = 10 * time.Second
	agentReturnPoll = 250 * time.Millisecond
	agentReturnAsk  = time.Second
)

// errRunsLocked is claimAgent's word that another run kept the pid file locked, so that nothing was looked at.
var errRunsLocked = errors.New("the agent's runs are locked")

// ErrCoordinatorStays is MoveAgent's word that the agent is a Team's coordinator, which keeps its block.
var ErrCoordinatorStays = errors.New("a Team's coordinator does not move")

// MoveAgent is `tern-kata agent` starting, in block, the program of the agent whose prompt file is prompt. It records this
// process as one that runs the agent (the Unix wrapper execs the program, elsewhere it waits for it). An entry of another block
// follows when no run of the line lives; else it stays and runsIn is the block the agent runs in. After a restart Tern starts the
// line again in each block that had it, in any order: a copy in another block than the entry's first lets that one start
// (awaitReturn). A block has one entry, as
// after a start: another agent's goes, with its files and record, when no run of its line lives, else the entry stays and
// heldBy names its Issue. A Team's coordinator is not moved (ErrCoordinatorStays, runsIn its block): its children write to the
// address it started with. workspace is where the daemon is reached from.
// err says what of the move did not reach where it should; the program starts all the same.
// waiting, unless nil, is told the block the agent may start again in, before the wait for it.
func (g *Gateway) MoveAgent(ctx context.Context, workspace, prompt, block string, waiting func(shell string)) (runsIn, heldBy string, err error) {
	if _, err := os.Stat(prompt); err != nil {
		return "", "", nil //nolint:nilerr // the agent's files are gone: there is nothing to follow
	}
	state := filepath.Dir(filepath.Dir(prompt))
	claim, err := g.claimAgent(ctx, state, prompt, block, claimUnlessReturning, "")
	if claim.returning != "" {
		if waiting != nil {
			waiting(claim.returning)
		}
		claim, err = g.awaitReturn(ctx, state, prompt, block, claim.returning)
	}
	if claim.from != "" || len(claim.gone) > 0 {
		err = errors.Join(err, g.followAgent(ctx, workspace, state, claim))
	}
	return claim.runsIn, claim.heldBy, err
}

// awaitReturn claims the agent for a copy in block once it is known whether the agent starts again in shell, where its entry is.
// It stays there when Tern has it asleep there, or when it starts there in time. The pid file is not locked meanwhile. A shell
// Tern does not list may be in a window that is not back yet.
func (g *Gateway) awaitReturn(ctx context.Context, state, prompt, block, shell string) (agentClaim, error) {
	var ask time.Time
	for deadline := time.Now().Add(agentReturnWait); time.Now().Before(deadline); {
		var listed blockListing
		if !time.Now().Before(ask) {
			asked, cancel := context.WithTimeout(ctx, min(agentMoveTimeout, time.Until(deadline)))
			listed, _, _ = g.blockListing(asked, true)
			cancel()
			ask = time.Now().Add(agentReturnAsk)
		}
		if _, err := os.Stat(prompt); err != nil {
			return agentClaim{}, nil //nolint:nilerr // stopped meanwhile: there is nothing to claim
		}
		how := claimUnlessReturning
		switch {
		case listed.asleep[shell]:
			how = claimNot
		case listed.exited[shell]:
			how = claimNow
		default:
			select {
			case <-ctx.Done():
				return agentClaim{}, ctx.Err()
			case <-time.After(agentReturnPoll):
			}
			if _, err := os.Stat(prompt); err != nil {
				return agentClaim{}, nil //nolint:nilerr // stopped meanwhile: there is nothing to claim
			}
		}
		claim, err := g.claimAgent(ctx, state, prompt, block, how, shell)
		switch {
		case errors.Is(err, errRunsLocked):
		case claim.returning == "":
			return claim, err
		case claim.returning != shell:
			shell, ask = claim.returning, time.Time{}
		}
	}
	return g.claimAgent(ctx, state, prompt, block, claimNow, "")
}

// claimHow is what claimAgent does for a copy whose agent no run is known to have, but which may start again in its own block.
type claimHow int

const (
	claimUnlessReturning claimHow = iota // nothing, and say so
	claimNow                             // take the agent
	claimNot                             // leave the agent there
)

// agentClaim is what claimAgent did: entry is the agent's as it is now, from the block it left ("" when it did not move) with
// the address it had there, and gone the entries of agents that no longer run in the block it is in. runsIn and heldBy are
// MoveAgent's. returning is the block the agent may start again in: then nothing was done, and this run is not on file.
type agentClaim struct {
	entry          model.AgentEntry
	from, address  string
	gone           []model.AgentEntry
	runsIn, heldBy string
	returning      string
}

// claimAgent is MoveAgent's one step: of two runs at once, the lock on the pid file lets the second see the first. Whatever
// it finds, this run is then on file, unless the agent may be returning elsewhere. how holds for an agent in shell, "" for any:
// one that went elsewhere since may be returning there.
func (g *Gateway) claimAgent(ctx context.Context, state, prompt, block string, how claimHow, shell string) (claim agentClaim, err error) {
	record, err := os.OpenFile(prompt+AgentPidSuffix, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return claim, err
	}
	defer record.Close()
	if err := filelock.Wait(record, agentMoveTimeout); err != nil {
		return claim, fmt.Errorf("%w: %w", errRunsLocked, err)
	}
	defer filelock.Unlock(record)
	recorded, err := io.ReadAll(record)
	if err != nil {
		return claim, err
	}
	defer func() {
		if claim.returning == "" {
			err = errors.Join(err, recordRun(record, recorded, block))
		}
	}()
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
	ranHere := ours.MovedFrom == block || ranIn(recorded, block)
	recorded, runsIn = g.liveRuns(ctx, prompt, recorded, from, block, true)
	if from != block {
		teams, err := ReadTeams(filepath.Join(state, TeamsFile))
		if err != nil {
			return claim, err
		}
		if slices.ContainsFunc(teams, func(t model.Team) bool { return t.CoordinatorBlock == from && t.ParentUID == ours.IssueUID }) {
			claim.runsIn = from
			return claim, ErrCoordinatorStays
		}
		if runsIn == "" && ranHere {
			if shell != "" && shell != from {
				how = claimUnlessReturning
			}
			switch how {
			case claimUnlessReturning:
				claim.returning = from
				return claim, nil
			case claimNot:
				runsIn = from
			}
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
		if _, claim.runsIn = g.liveRuns(ctx, other.PromptFile, theirs, block, block, false); claim.runsIn != "" {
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
// block from; here is the block of the run that asks, own says it is a run of that agent. A suspended process lives; a pid that
// now belongs to a process started at another time was reused. A run whose process is not known lives in the block here, while
// Tern lists its block and not as exited, and while Tern cannot say.
func (g *Gateway) liveRuns(ctx context.Context, prompt string, recorded []byte, from, here string, own bool) (lines []byte, runsIn string) {
	var pid int
	var started uint64
	var in string
	if _, err := fmt.Sscan(string(recorded), &pid, &started, &in); err != nil {
		// An earlier run, by a tern-kata that kept no process, wrote its note; an agent's own first run has none yet.
		recorded = nil
		if _, ran := os.Stat(prompt + AgentRunSuffix); !own || from != here || ran == nil {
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

// ranIn says whether one of the recorded runs was in block.
func ranIn(recorded []byte, block string) bool {
	for line := range bytes.Lines(recorded) {
		if fields := bytes.Fields(line); len(fields) == 3 && string(fields[2]) == block {
			return true
		}
	}
	return false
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
// limit; then the old record and what the replaced agents leave are removed, with what their addresses hold, except for an agent
// of the same Issue, whose unread message stays there. Worktrees are left for the Agent card. What could not be written or
// removed is returned.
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
	for _, other := range claim.gone {
		removePrompt(other.PromptFile)
		// One of the same Issue had the key the moved agent's record has now.
		if other.IssueUID != e.IssueUID {
			records = append(records, other)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	return errors.Join(err, g.removeAgentRecordsOf(ctx, records))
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
				r.LeadRunsAgain()
				tellAnew(r, g.now().UTC().Truncate(time.Second))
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
