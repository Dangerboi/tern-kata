package data

import (
	"context"
	"errors"
	"slices"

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
// empty for a Gateway with no daemon to ask, for a daemon that cannot be reached, and (the uid alone) for one that does not answer the
// instance read. The only error is a refusal of a ctx that names a connection the Gateway has left, which a write must not go on from.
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
	return c.instanceUID(ctx), c.name, nil
}

// CurrentDaemon is the daemon the Gateway reaches for workspace, as daemonOf names it, for the commands that run without a Pane.
func (g *Gateway) CurrentDaemon(ctx context.Context, workspace string) (uid, name string) {
	uid, name, _ = g.daemonOf(ctx, workspace)
	return uid, name
}

// currentDaemonUID is the uid of the daemon the Gateway holds now, for the writes that carry no connection. "" counts as untagged.
func (g *Gateway) currentDaemonUID(ctx context.Context) string {
	uid, _, _ := g.daemonOf(g.pinned(ctx), g.workspace)
	return uid
}

func pendingOf(e model.AgentEntry) model.PendingRemoval {
	return model.PendingRemoval{DaemonUID: e.DaemonUID, DaemonName: e.DaemonName, ProjectID: e.ProjectID, IssueUID: e.IssueUID, Block: e.Block, Address: e.Address}
}

// holdRemovals keeps the record removals in agents.json for the daemons they belong to; one already held for the same agent is kept
// once.
func (g *Gateway) holdRemovals(held []model.PendingRemoval) {
	if len(held) == 0 {
		return
	}
	file, err := g.agentsFile()
	if err != nil {
		return
	}
	_, _, _ = updateAgentsDoc(file, func(entries []model.AgentEntry, pending []model.PendingRemoval) ([]model.AgentEntry, []model.PendingRemoval) {
		for _, p := range held {
			if !slices.ContainsFunc(pending, func(q model.PendingRemoval) bool { return q.DaemonUID == p.DaemonUID && q.Block == p.Block }) {
				pending = append(pending, p)
			}
		}
		return entries, pending
	})
}

// runPendingRemovals removes the records the daemon with instance uid is owed: what is left at the agent's Agent address, then the
// record, for each agent whose entry went while the Pane was on another daemon. A removal that landed is dropped from the list;
// one that failed stays for the next time.
func (g *Gateway) runPendingRemovals(ctx context.Context, workspace, uid string) error {
	if uid == "" {
		return nil
	}
	file, err := g.agentsFile()
	if err != nil {
		return err
	}
	pending, err := ReadPendingRemovals(file)
	if err != nil {
		return err
	}
	pending = slices.DeleteFunc(pending, func(p model.PendingRemoval) bool { return p.DaemonUID != uid })
	if len(pending) == 0 {
		return nil
	}
	hostID, err := g.thisHostID()
	if err != nil {
		return err
	}
	var done []model.PendingRemoval
	var errs []error
	for _, p := range pending {
		err := g.withDaemon(ctx, workspace, func(c *Client) error {
			var clearErr error
			if p.Address != "" {
				clearErr = c.ClearAgentAddress(ctx, model.ClearAgentAddress{ProjectID: p.ProjectID, UID: p.IssueUID, Actor: model.AgentAddressActor(p.Address), Address: p.Address})
			}
			if clearErr != nil {
				return clearErr
			}
			return c.removeHostRecord(ctx, p.ProjectID, p.IssueUID, hostID, p.Block)
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		done = append(done, p)
	}
	if len(done) == 0 {
		return errors.Join(errs...)
	}
	_, _, err = updateAgentsDoc(file, func(entries []model.AgentEntry, pending []model.PendingRemoval) ([]model.AgentEntry, []model.PendingRemoval) {
		return entries, slices.DeleteFunc(pending, func(p model.PendingRemoval) bool {
			return slices.ContainsFunc(done, func(d model.PendingRemoval) bool { return d.DaemonUID == p.DaemonUID && d.Block == p.Block })
		})
	})
	return errors.Join(append(errs, err)...)
}

// reconcileAgentsOnSwitch is what the Pane owes the daemon it has just connected to: the record removals held for it run, and the
// records of the agents started on it are published (those whose block Tern still lists; when Tern cannot be asked nothing is
// published). The ctx names the connection of the switch, so a later switch refuses what is left.
func (g *Gateway) reconcileAgentsOnSwitch(ctx context.Context, cmd model.ReconcileAgents) model.Msg {
	uid, _, err := g.daemonOf(ctx, cmd.Workspace)
	if err != nil {
		return model.AgentsReconciled{Err: err}
	}
	if uid == "" {
		return model.AgentsReconciled{}
	}
	errs := []error{g.runPendingRemovals(ctx, cmd.Workspace, uid)}
	dirs, derr := g.workerDirs()
	file, ferr := g.agentsFile()
	if derr != nil || dirs.State == "" || ferr != nil {
		return model.AgentsReconciled{Err: errors.Join(append(errs, derr, ferr)...)}
	}
	live, _, lerr := g.liveBlocks(ctx, true)
	if lerr != nil {
		return model.AgentsReconciled{Err: errors.Join(append(errs, lerr)...)}
	}
	errs = append(errs, g.syncAgentRecords(ctx, cmd.Workspace, agentDirs{config: dirs.Config, state: dirs.State}, file, uid, live))
	return model.AgentsReconciled{Err: errors.Join(errs...)}
}
