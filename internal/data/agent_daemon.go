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

// runPending runs what the daemon with instance uid is owed: for each removal held for it, what is left at the agent's Agent address
// and then the record; for each held hand-off, the Issue read and, when it is open, handed to a person as a stop does. What landed is
// dropped from the lists; a failed one, an Issue that cannot be read included, stays for the next time.
func (g *Gateway) runPending(ctx context.Context, workspace, uid string) error {
	if uid == "" {
		return nil
	}
	file, err := g.agentsFile()
	if err != nil {
		return err
	}
	removals, handOffs, err := ReadPending(file)
	if err != nil {
		return err
	}
	removals = slices.DeleteFunc(removals, func(p model.PendingRemoval) bool { return p.DaemonUID != uid })
	handOffs = slices.DeleteFunc(handOffs, func(p model.PendingHandOff) bool { return p.DaemonUID != uid })
	if len(removals) == 0 && len(handOffs) == 0 {
		return nil
	}
	var errs []error
	var removed []model.PendingRemoval
	if len(removals) > 0 {
		hostID, err := g.thisHostID()
		if err != nil {
			return err
		}
		for _, p := range removals {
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
				continue
			}
			removed = append(removed, p)
		}
	}
	var handed []model.PendingHandOff
	for _, h := range handOffs {
		err := g.withDaemon(ctx, workspace, func(c *Client) error { return c.releaseHandOff(ctx, h) })
		if err != nil {
			errs = append(errs, err)
			continue
		}
		handed = append(handed, h)
	}
	if len(removed) > 0 || len(handed) > 0 {
		_, err = updateAgentsDoc(file, func(d *agentsDoc) {
			d.Pending = slices.DeleteFunc(d.Pending, func(p model.PendingRemoval) bool {
				return slices.ContainsFunc(removed, func(r model.PendingRemoval) bool { return sameRemoval(p, r) })
			})
			d.HandOffs = slices.DeleteFunc(d.HandOffs, func(p model.PendingHandOff) bool {
				return slices.ContainsFunc(handed, func(r model.PendingHandOff) bool { return sameHandOff(p, r) })
			})
		})
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// releaseHandOff hands the Issue of a stopped agent to a person, as a stop on its own daemon does: only an Issue that is open, with the
// labels swapped when it holds ready-for-agent. An Issue kata no longer has needs nothing; one that cannot be read is an error.
func (c *Client) releaseHandOff(ctx context.Context, h model.PendingHandOff) error {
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
	errs := []error{g.runPending(ctx, cmd.Workspace, uid)}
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

// ReadPendingWrites is what agents.json holds for daemons the Pane was not on when it was due, for `tern-kata agents`.
func (g *Gateway) ReadPendingWrites() ([]model.PendingRemoval, []model.PendingHandOff, error) {
	file, err := g.agentsFile()
	if err != nil {
		return nil, nil, err
	}
	return ReadPending(file)
}
