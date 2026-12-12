package data

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// An agent or team belongs to the kata daemon it was started on, named by that daemon's instance uid (Client.instanceUID). agents.json
// and teams.json are per host, so every Pane on the host reads the entries of every daemon; a kata write for an entry goes only to
// its own daemon. An entry that is not the current daemon's is left alone, and what it owes is held (model.PendingRemoval) until
// the Pane is connected to its daemon again (reconcileAgentsOnSwitch). An entry or a daemon with no uid counts as the current
// daemon's: the behaviour before the tag.

// pinned is ctx naming the connection the Gateway holds now, unless ctx names one already. A write asked with it is not sent
// once a switch has installed another daemon, so what is read about the daemon (its uid) and what is then written to it agree.
func (g *Gateway) pinned(ctx context.Context) context.Context {
	if _, asked := ctx.Value(connectionKey{}).(int); asked {
		return ctx
	}
	g.mu.Lock()
	connection := g.connection
	g.mu.Unlock()
	return withConnection(ctx, connection)
}

// daemonOf names the daemon workspace reaches: its instance uid, which compares, and its catalog name, which displays. Both are
// empty for a Gateway with no daemon to ask and for a daemon that cannot be reached; the uid alone is empty for one that does not
// answer the instance read, which is remembered for instanceRetryAfter. An empty uid is unknown: the entries tagged with a daemon
// are then held (model.OtherDaemon). The only error is a refusal of a ctx that names a connection the Gateway has left, which a write
// must not go on from.
func (g *Gateway) daemonOf(ctx context.Context, workspace string) (uid, name string, err error) {
	if g.locate == nil {
		return "", "", nil
	}
	c, err := g.client(ctx, workspace)
	if err != nil {
		if notSent(err) {
			return "", "", err
		}
		return "", "", nil
	}
	return c.instanceUID(ctx, g.now()), c.name, nil
}

// CurrentDaemon is the daemon the Gateway reaches for workspace, as daemonOf names it, for the commands that run without a Pane.
func (g *Gateway) CurrentDaemon(ctx context.Context, workspace string) (uid, name string) {
	uid, name, _ = g.daemonOf(ctx, workspace)
	return uid, name
}

// currentDaemonUID is the uid of the daemon the Gateway holds now, for the writes that carry no connection. "" is unknown.
func (g *Gateway) currentDaemonUID(ctx context.Context) string {
	uid, _, _ := g.daemonOf(g.pinned(ctx), g.workspace)
	return uid
}

func pendingOf(e model.AgentEntry) model.PendingRemoval {
	return model.PendingRemoval{DaemonUID: e.DaemonUID, DaemonName: e.DaemonName, ProjectID: e.ProjectID, IssueUID: e.IssueUID, Block: e.Block, Address: e.Address}
}

func sameRemoval(a, b model.PendingRemoval) bool {
	return a.DaemonUID == b.DaemonUID && a.Block == b.Block && a.IssueUID == b.IssueUID
}

func sameHandOff(a, b model.PendingHandOff) bool {
	return a.DaemonUID == b.DaemonUID && a.Block == b.Block && a.IssueUID == b.IssueUID
}

// holdRemovals keeps the record removals in agents.json for the daemons they belong to, once per (daemon, block, Issue). It fails when
// agents.json cannot be written: the removal is then not kept, and the caller says so.
func (g *Gateway) holdRemovals(held []model.PendingRemoval) (err error) {
	if len(held) == 0 {
		return nil
	}
	file, err := g.agentsFile()
	if err != nil {
		return err
	}
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		for _, p := range held {
			if !slices.ContainsFunc(d.Pending, func(q model.PendingRemoval) bool { return sameRemoval(p, q) }) {
				d.Pending = append(d.Pending, p)
			}
		}
	})
	return err
}

// holdHandOff keeps the hand-off of a stopped agent of another daemon in agents.json for that daemon.
func (g *Gateway) holdHandOff(h model.PendingHandOff) error {
	file, err := g.agentsFile()
	if err != nil {
		return err
	}
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		if !slices.ContainsFunc(d.HandOffs, func(q model.PendingHandOff) bool { return sameHandOff(h, q) }) {
			d.HandOffs = append(d.HandOffs, h)
		}
	})
	return err
}

// pendingWork is what agents.json holds for one daemon.
type pendingWork struct {
	removals []model.PendingRemoval
	handOffs []model.PendingHandOff
	exits    []model.AgentEntry
	clears   []model.PendingClear
	branches []model.PendingBranch
}

func (w pendingWork) empty() bool {
	return len(w.removals)+len(w.handOffs)+len(w.exits)+len(w.clears)+len(w.branches) == 0
}

// claimPending takes what is held for the daemon with instance uid out of agents.json, under the file's guard, so that only one Pane
// runs each item: what a Pane has taken, another does not see. own says which exits this Pane takes (those of agents it, or a Pane that
// is gone, started); the rest stay.
func (g *Gateway) claimPending(file, uid string, own func(model.AgentEntry) bool) (pendingWork, error) {
	var w pendingWork
	_, err := updateAgentsDoc(file, func(d *agentsDoc) {
		w = pendingWork{}
		d.Pending = slices.DeleteFunc(d.Pending, func(p model.PendingRemoval) bool {
			if p.DaemonUID == uid {
				w.removals = append(w.removals, p)
			}
			return p.DaemonUID == uid
		})
		d.HandOffs = slices.DeleteFunc(d.HandOffs, func(p model.PendingHandOff) bool {
			if p.DaemonUID == uid {
				w.handOffs = append(w.handOffs, p)
			}
			return p.DaemonUID == uid
		})
		d.Exits = slices.DeleteFunc(d.Exits, func(e model.AgentEntry) bool {
			if e.DaemonUID == uid && own(e) {
				w.exits = append(w.exits, e)
				return true
			}
			return false
		})
		d.Clears = slices.DeleteFunc(d.Clears, func(p model.PendingClear) bool {
			if p.DaemonUID == uid {
				w.clears = append(w.clears, p)
			}
			return p.DaemonUID == uid
		})
		d.Branches = slices.DeleteFunc(d.Branches, func(p model.PendingBranch) bool {
			if p.DaemonUID == uid {
				w.branches = append(w.branches, p)
			}
			return p.DaemonUID == uid
		})
	})
	return w, err
}

// putBackPending returns what failed to the lists, once per key.
func (g *Gateway) putBackPending(file string, w pendingWork) error {
	if w.empty() {
		return nil
	}
	_, err := updateAgentsDoc(file, func(d *agentsDoc) {
		for _, p := range w.removals {
			if !slices.ContainsFunc(d.Pending, func(q model.PendingRemoval) bool { return sameRemoval(p, q) }) {
				d.Pending = append(d.Pending, p)
			}
		}
		for _, p := range w.handOffs {
			if !slices.ContainsFunc(d.HandOffs, func(q model.PendingHandOff) bool { return sameHandOff(p, q) }) {
				d.HandOffs = append(d.HandOffs, p)
			}
		}
		for _, p := range w.clears {
			if !slices.ContainsFunc(d.Clears, func(q model.PendingClear) bool { return q.DaemonUID == p.DaemonUID && q.IssueUID == p.IssueUID }) {
				d.Clears = append(d.Clears, p)
			}
		}
		for _, p := range w.branches {
			if !slices.ContainsFunc(d.Branches, func(q model.PendingBranch) bool { return q.DaemonUID == p.DaemonUID && q.IssueUID == p.IssueUID }) {
				d.Branches = append(d.Branches, p)
			}
		}
	})
	return err
}

// holdAgentClears keeps the clears a quitting Pane could not send for the daemons they belong to.
func (g *Gateway) holdAgentClears(_ context.Context, cmd model.HoldAgentClears) model.Msg {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentClearsHeld{Err: err}
	}
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		for _, p := range cmd.Clears {
			if i := slices.IndexFunc(d.Clears, func(q model.PendingClear) bool { return q.DaemonUID == p.DaemonUID && q.IssueUID == p.IssueUID }); i >= 0 {
				d.Clears[i] = p
			} else {
				d.Clears = append(d.Clears, p)
			}
		}
	})
	return model.AgentClearsHeld{Err: err}
}

// holdBranch keeps the work.branch of an Issue an agent's start could not record, for the agent's daemon.
func (g *Gateway) holdBranch(b model.PendingBranch) error {
	file, err := g.agentsFile()
	if err != nil {
		return err
	}
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		if i := slices.IndexFunc(d.Branches, func(q model.PendingBranch) bool { return q.DaemonUID == b.DaemonUID && q.IssueUID == b.IssueUID }); i >= 0 {
			d.Branches[i] = b
		} else {
			d.Branches = append(d.Branches, b)
		}
	})
	return err
}

// holdExits keeps the entries of agents that went for the daemons they were started on: their exit requests are due when the Pane is
// on it again, also after a restart.
func (g *Gateway) holdExits(exits []model.AgentEntry) error {
	if len(exits) == 0 {
		return nil
	}
	file, err := g.agentsFile()
	if err != nil {
		return err
	}
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		for _, e := range exits {
			if !slices.ContainsFunc(d.Exits, func(q model.AgentEntry) bool { return q.DaemonUID == e.DaemonUID && q.Block == e.Block }) {
				d.Exits = append(d.Exits, e)
			}
		}
	})
	return err
}

// runPending runs what the daemon with instance uid is owed, each item taken out of agents.json first (claimPending) so another Pane
// does not run it too, and put back when it fails: for each removal, what is left at the agent's Agent address and then the record;
// for each hand-off, the Issue read and, when it is open and no agent started on it since the stop runs there, handed to a person;
// each held clear of a raised request, and each work.branch. The exits held for it are returned for the Pane to raise. An item the
// daemon answers is gone (a 404) is dropped; any other failure puts it back for the next time. paneBlock and live say which Panes'
// exits this one takes: its own, and those of Panes that are no longer live.
func (g *Gateway) runPending(ctx context.Context, workspace, uid, paneBlock string) (exited []model.AgentEntry, err error) {
	if uid == "" {
		return nil, nil
	}
	file, err := g.agentsFile()
	if err != nil {
		return nil, err
	}
	live, _, liveErr := g.liveBlocks(ctx, false)
	own := func(e model.AgentEntry) bool {
		return paneBlock != "" && e.PaneBlock == paneBlock || liveErr == nil && !live[e.PaneBlock]
	}
	w, err := g.claimPending(file, uid, own)
	if err != nil || w.empty() {
		return nil, err
	}
	var errs []error
	var failed pendingWork
	if len(w.removals) > 0 {
		hostID, err := g.thisHostID()
		if err != nil {
			errs = append(errs, err)
			failed.removals = w.removals
		} else {
			for _, p := range w.removals {
				err := g.withDaemon(ctx, workspace, func(c *Client) error {
					if p.Address != "" {
						if err := c.ClearAgentAddress(ctx, model.ClearAgentAddress{ProjectID: p.ProjectID, UID: p.IssueUID, Actor: model.AgentAddressActor(p.Address), Address: p.Address}); err != nil {
							return err
						}
					}
					return c.removeHostRecord(ctx, p.ProjectID, p.IssueUID, hostID, p.Block)
				})
				if err != nil {
					errs = append(errs, err)
					failed.removals = append(failed.removals, p)
				}
			}
		}
	}
	for _, h := range w.handOffs {
		if err := g.withDaemon(ctx, workspace, func(c *Client) error { return g.releaseHandOff(ctx, c, file, h) }); err != nil {
			errs = append(errs, err)
			failed.handOffs = append(failed.handOffs, h)
		}
	}
	for _, p := range w.clears {
		err := g.withDaemon(ctx, workspace, func(c *Client) error {
			return c.ClearAgentAttention(ctx, model.ClearAgentAttention{ProjectID: p.ProjectID, UID: p.IssueUID, Actor: p.Actor, From: p.From, Address: p.Address, Messages: p.Messages})
		})
		if err != nil && client.StatusCode(err) != http.StatusNotFound {
			errs = append(errs, err)
			failed.clears = append(failed.clears, p)
		}
	}
	for _, p := range w.branches {
		err := g.withDaemon(ctx, workspace, func(c *Client) error {
			return c.patchRecords(ctx, p.ProjectID, p.IssueUID, p.Actor, map[string]any{model.WorkBranchKey: p.Branch})
		})
		if err != nil && client.StatusCode(err) != http.StatusNotFound {
			errs = append(errs, err)
			failed.branches = append(failed.branches, p)
		}
	}
	errs = append(errs, g.putBackPending(file, failed))
	return w.exits, errors.Join(errs...)
}

// releaseHandOff hands the Issue of a stopped agent to a person, as a stop on its own daemon does: only an Issue that is open, with the
// labels swapped when it holds ready-for-agent. It is dropped (nil) when it is stale: an agent started on the Issue since the stop (agents.json
// holds an entry that began after StoppedAt) or one whose Agent record is on the Issue (the stopped agent's own is not counted) works on it
// again. An Issue kata no longer has needs nothing; one that cannot be read is an error.
func (g *Gateway) releaseHandOff(ctx context.Context, c *Client, file string, h model.PendingHandOff) error {
	if entries, err := ReadAgents(file); err == nil && slices.ContainsFunc(entries, func(e model.AgentEntry) bool {
		return e.IssueUID == h.IssueUID && e.Block != h.Block && e.StartedAt.After(h.StoppedAt)
	}) {
		return nil
	}
	shown, err := c.showIssue(ctx, h.ProjectID, h.IssueUID)
	if client.StatusCode(err) == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return daemonError(err)
	}
	if shown.Issue.Status != "open" {
		return nil
	}
	records, _, err := c.readIssueRecords(ctx, h.ProjectID, h.IssueUID)
	if err != nil {
		return err
	}
	hostID, _ := g.thisHostID()
	for key := range records {
		if host, block, ok := model.ParseAgentRecordKey(key); ok && !(host == hostID && block == h.Block) {
			return nil
		}
	}
	return c.HandOffAgent(ctx, model.HandOffAgent{ProjectID: h.ProjectID, UID: h.IssueUID, Actor: h.Actor, Message: model.AgentStopHandOffMessage,
		SwapLabels: slices.Contains(shown.Issue.Labels, "ready-for-agent")})
}

// reconcileAgentsOnSwitch is what the Pane owes the daemon it has just connected to: what is held for it runs, and the records of the
// agents started on it are published (those whose block Tern still lists; when Tern cannot be asked nothing is published). The ctx
// names the connection of the switch, so a later switch refuses what is left.
func (g *Gateway) reconcileAgentsOnSwitch(ctx context.Context, cmd model.ReconcileAgents) model.Msg {
	uid, _, err := g.daemonOf(ctx, cmd.Workspace)
	if err != nil {
		return model.AgentsReconciled{Err: err}
	}
	if uid == "" {
		return model.AgentsReconciled{}
	}
	exited, perr := g.runPending(ctx, cmd.Workspace, uid, cmd.PaneBlock)
	errs := []error{perr}
	dirs, derr := g.workerDirs()
	file, ferr := g.agentsFile()
	if derr != nil || dirs.State == "" || ferr != nil {
		return model.AgentsReconciled{Exited: exited, Err: errors.Join(append(errs, derr, ferr)...)}
	}
	live, _, lerr := g.liveBlocks(ctx, true)
	if lerr != nil {
		return model.AgentsReconciled{Exited: exited, Err: errors.Join(append(errs, lerr)...)}
	}
	errs = append(errs, g.syncAgentRecords(ctx, cmd.Workspace, agentDirs{config: dirs.Config, state: dirs.State}, file, uid, live))
	return model.AgentsReconciled{Exited: exited, Err: errors.Join(errs...)}
}

// ReadPendingWrites is what agents.json holds for daemons the Pane was not on when it was due, for `tern-kata agents`.
func (g *Gateway) ReadPendingWrites() ([]model.PendingRemoval, []model.PendingHandOff, error) {
	file, err := g.agentsFile()
	if err != nil {
		return nil, nil, err
	}
	return ReadPending(file)
}
