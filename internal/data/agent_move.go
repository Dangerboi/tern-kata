package data

import (
	"bytes"
	"cmp"
	"context"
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

// AgentPidSuffix names, beside the prompt file, the process that runs the agent: its pid and the time that process started.
const AgentPidSuffix = ".pid"

// agentMoveTimeout bounds what a run of an agent's line asks of other runs, Tern and the daemon before the program starts.
const agentMoveTimeout = 3 * time.Second

// MoveAgent is `tern-kata agent` starting, in block, the program of the agent whose prompt file is prompt. It records this
// process as the agent's (the Unix wrapper execs the program, elsewhere it waits for it). An entry of another block follows
// when the process recorded there is gone, or, with none recorded, when Tern lists that block as exited or not at all; else
// nothing is written and runsIn is that block. A block has one entry, as after a start: another agent's goes when that agent
// is gone by the same rule, else nothing is written and heldBy names its Issue. workspace is where the daemon is reached from.
func (g *Gateway) MoveAgent(ctx context.Context, workspace, prompt, block string) (runsIn, heldBy string, err error) {
	ctx, cancel := context.WithTimeout(ctx, agentMoveTimeout)
	defer cancel()
	if _, err := os.Stat(prompt); err != nil {
		return "", "", nil // the agent's files are gone: there is nothing to follow
	}
	state := filepath.Dir(filepath.Dir(prompt))
	claim, err := g.claimAgent(ctx, filepath.Join(state, AgentsFile), prompt, block)
	if claim.from != "" || len(claim.replaced) > 0 {
		g.followAgent(ctx, workspace, state, claim)
	}
	return claim.runsIn, claim.heldBy, err
}

// agentClaim is what claimAgent did: entry is the agent's as it is now, from the block it left ("" when it did not move) and
// replaced the entries of agents gone from the block it is in. runsIn and heldBy are MoveAgent's.
type agentClaim struct {
	entry          model.AgentEntry
	from           string
	replaced       []model.AgentEntry
	runsIn, heldBy string
}

// claimAgent is MoveAgent's one step: of two runs at once, the lock on the pid file lets the second see the first.
func (g *Gateway) claimAgent(ctx context.Context, agentsFile, prompt, block string) (agentClaim, error) {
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
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return none, err
	}
	var claim agentClaim
	// No entry: the first run can start before the Pane has written it.
	if i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.PromptFile == prompt }); i >= 0 {
		from := entries[i].Block
		if from != block && !g.agentGone(ctx, record, from) {
			return agentClaim{runsIn: from}, nil
		}
		var replaced []string
		for _, other := range entries {
			if other.Block != block || other.PromptFile == prompt {
				continue
			}
			if !g.holderGone(ctx, other) {
				return agentClaim{heldBy: cmp.Or(other.IssueRef, "another Issue")}, nil
			}
			replaced = append(replaced, other.PromptFile)
		}
		if from != block || replaced != nil {
			if _, err := UpdateAgents(agentsFile, func(list []model.AgentEntry) []model.AgentEntry {
				claim = agentClaim{}
				j := slices.IndexFunc(list, func(e model.AgentEntry) bool { return e.PromptFile == prompt && e.Block == from })
				if j < 0 {
					return list // stopped or retired meanwhile
				}
				if e := &list[j]; from != block {
					if e.Address != "" {
						e.Address = strings.TrimSuffix(e.Address, "-"+from) + "-" + block
					}
					// The shell is the person's: no automatic close may reach it.
					if e.Background {
						e.Background, e.Placement = false, model.AgentTab
					}
					e.Block, e.Open, e.Moved, e.MissingSince, e.AddressUsedBy = block, false, true, nil, ""
					claim.from = from
				}
				claim.entry = list[j]
				return slices.DeleteFunc(list, func(e model.AgentEntry) bool {
					drop := e.Block == block && slices.Contains(replaced, e.PromptFile)
					if drop {
						claim.replaced = append(claim.replaced, e)
					}
					return drop
				})
			}); err != nil {
				return none, err
			}
			if claim.entry.Block == "" {
				return none, nil
			}
		}
	}
	pid := os.Getpid()
	started, _ := worker.ProcessStarted(pid)
	if err := record.Truncate(0); err != nil {
		return claim, err
	}
	_, err = record.WriteAt(fmt.Appendf(nil, "%d %d\n", pid, started), 0)
	return claim, err
}

// holderGone is agentGone for the agent of e, by the process recorded beside its prompt file.
func (g *Gateway) holderGone(ctx context.Context, e model.AgentEntry) bool {
	var recorded []byte
	if e.PromptFile != "" {
		recorded, _ = os.ReadFile(e.PromptFile + AgentPidSuffix)
	}
	return g.agentGone(ctx, bytes.NewReader(recorded), e.Block)
}

// agentGone says the agent last run in block no longer runs. A suspended process runs; a pid that now belongs to a process
// started at another time was reused. A Tern that cannot say means it may still run.
func (g *Gateway) agentGone(ctx context.Context, record io.Reader, block string) bool {
	var pid int
	var started uint64
	if _, err := fmt.Fscan(record, &pid, &started); err == nil {
		now, running := worker.ProcessStarted(pid)
		return !running || started != 0 && now != 0 && now != started
	}
	// Run last by a tern-kata that recorded no process.
	listed, _, err := g.blockListing(ctx, true)
	return err == nil && len(listed.live) > 0 && (!listed.live[block] || listed.exited[block])
}

// followAgent points what else names the moved agent's old block at its new one: the Crunch run it leads or works for, the
// Team that started it, and its Agent record, by which other hosts reach it. The records of the agents it replaced go. Each
// is best effort: a Pane publishes a record again when it starts, and no failure may keep the program from starting.
func (g *Gateway) followAgent(ctx context.Context, workspace, state string, claim agentClaim) {
	e, from := claim.entry, claim.from
	if from != "" {
		g.followBlock(state, from, e)
	}
	daemon, _ := g.CurrentDaemon(ctx, workspace)
	dirs, _ := g.workerDirs()
	here := agentDirs{config: dirs.Config, state: state}
	host, err := g.hostOf(here)
	if err != nil {
		return
	}
	drop := func(of model.AgentEntry, block string) {
		_ = g.withDaemon(ctx, workspace, func(c *Client) error {
			return c.removeHostRecord(ctx, of.ProjectID, of.IssueUID, host.ID, block)
		})
	}
	// A record of this Issue under the new block is written over by the agent's own.
	for _, other := range claim.replaced {
		if other.ProjectID != 0 && other.IssueUID != e.IssueUID && !other.OnOtherDaemon(daemon) {
			drop(other, other.Block)
		}
	}
	if e.ProjectID == 0 || e.IssueUID == "" || e.OnOtherDaemon(daemon) {
		return
	}
	if _, err := g.publishAgent(ctx, workspace, here, filepath.Join(state, AgentsFile), e); err == nil && from != "" {
		drop(e, from)
	}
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
