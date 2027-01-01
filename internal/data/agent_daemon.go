package data

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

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
	now := time.Now().UTC() // wall clock: dropStale ages items by it
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		for _, p := range held {
			if !slices.ContainsFunc(d.Pending, func(q model.PendingRemoval) bool { return sameRemoval(p, q) }) {
				if p.HeldAt.IsZero() {
					p.HeldAt = now
				}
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
	h.HeldAt = cmpOrNow(h.HeldAt, time.Now())
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		if !slices.ContainsFunc(d.HandOffs, func(q model.PendingHandOff) bool { return sameHandOff(h, q) }) {
			d.HandOffs = append(d.HandOffs, h)
		}
	})
	return err
}

func cmpOrNow(at, now time.Time) time.Time {
	if at.IsZero() {
		return now.UTC()
	}
	return at
}

// dropStale removes the items held longer than model.HeldExpiry before now: the daemon they wait for was never reached again. The 30 days
// alone bound the lists (kata's catalog names only local profiles' uids, so a removed daemon's items cannot be told apart from its name). Items with no
// date (written before it was kept) stay.
func (d *agentsDoc) dropStale(now time.Time) {
	old := func(at time.Time) bool { return !at.IsZero() && now.Sub(at) > model.HeldExpiry }
	d.Pending = slices.DeleteFunc(d.Pending, func(p model.PendingRemoval) bool { return old(p.HeldAt) })
	d.HandOffs = slices.DeleteFunc(d.HandOffs, func(p model.PendingHandOff) bool { return old(p.HeldAt) })
	d.Exits = slices.DeleteFunc(d.Exits, func(p model.PendingExit) bool { return old(p.HeldAt) })
	d.Clears = slices.DeleteFunc(d.Clears, func(p model.PendingClear) bool { return old(p.HeldAt) })
	d.Branches = slices.DeleteFunc(d.Branches, func(p model.PendingBranch) bool { return old(p.HeldAt) })
}

func (d agentsDoc) holdsFresh(uid string) bool {
	d.dropStale(time.Now())
	return d.holds(uid)
}

// holds says the document keeps something for the daemon with instance uid.
func (d agentsDoc) holds(uid string) bool {
	return slices.ContainsFunc(d.Pending, func(p model.PendingRemoval) bool { return p.DaemonUID == uid }) ||
		slices.ContainsFunc(d.HandOffs, func(p model.PendingHandOff) bool { return p.DaemonUID == uid }) ||
		slices.ContainsFunc(d.Exits, func(p model.PendingExit) bool { return p.Entry.DaemonUID == uid }) ||
		slices.ContainsFunc(d.Clears, func(p model.PendingClear) bool { return p.DaemonUID == uid }) ||
		slices.ContainsFunc(d.Branches, func(p model.PendingBranch) bool { return p.DaemonUID == uid })
}

// pendingWork is what a Pane has claimed in agents.json for one daemon.
type pendingWork struct {
	removals []model.PendingRemoval
	handOffs []model.PendingHandOff
	exits    []model.PendingExit
	clears   []model.PendingClear
	branches []model.PendingBranch
	// wrote are the branches among them that were written: a newer item for the same Issue then takes the branch as the value it replaces.
	wrote []model.PendingBranch
}

func (w pendingWork) empty() bool {
	return len(w.removals)+len(w.handOffs)+len(w.exits)+len(w.clears)+len(w.branches) == 0
}

func sameClear(a, b model.PendingClear) bool {
	return a.DaemonUID == b.DaemonUID && a.IssueUID == b.IssueUID && a.Address == b.Address && slices.Equal(a.Messages, b.Messages)
}

func sameBranch(a, b model.PendingBranch) bool {
	return a.DaemonUID == b.DaemonUID && a.IssueUID == b.IssueUID && a.Branch == b.Branch && a.Was == b.Was
}

func sameExit(a, b model.PendingExit) bool {
	return a.Entry.DaemonUID == b.Entry.DaemonUID && a.Entry.Block == b.Entry.Block
}

// agentBack says the agent whose record p removes is in agents.json again: the record of its block is then that agent's.
func agentBack(entries []model.AgentEntry, p model.PendingRemoval) bool {
	return slices.ContainsFunc(entries, func(e model.AgentEntry) bool {
		return e.Block == p.Block && e.IssueUID == p.IssueUID && !model.OtherDaemon(e.DaemonUID, p.DaemonUID)
	})
}

// claimPending claims what is held for the daemon with instance uid, under the file's guard: each item stays in agents.json, marked
// with the claiming Pane's block and the time, so that only one Pane runs it and a Pane that dies loses nothing. Another Pane takes it
// once the claimer's block is no longer live (live, nil when Tern could not be asked) or the claim is old (model.Claim.Takeable).
func (g *Gateway) claimPending(file, uid, by string, live map[string]bool) (pendingWork, error) {
	now := g.now()
	// Nothing takeable: the file is not written.
	if doc, err := readJSONDoc[agentsDoc](file); err == nil {
		probe := doc
		probe.Pending, probe.HandOffs, probe.Exits = slices.Clone(doc.Pending), slices.Clone(doc.HandOffs), slices.Clone(doc.Exits)
		probe.Clears, probe.Branches = slices.Clone(doc.Clears), slices.Clone(doc.Branches)
		if claimInto(&probe, uid, by, live, now).empty() && len(probe.Pending) == len(doc.Pending) {
			return pendingWork{}, nil
		}
	}
	var w pendingWork
	_, err := updateAgentsDoc(file, func(d *agentsDoc) { w = claimInto(d, uid, by, live, now) })
	return w, err
}

// claimInto marks what is takeable in d for the daemon uid as claimed by the Pane with block by, and returns it.
func claimInto(d *agentsDoc, uid, by string, live map[string]bool, now time.Time) pendingWork {
	var w pendingWork
	// An agent that is in the block again has the record a held removal names: the removal is over.
	d.Pending = slices.DeleteFunc(d.Pending, func(p model.PendingRemoval) bool {
		return agentBack(d.Agents, p)
	})
	for i := range d.Pending {
		if p := &d.Pending[i]; p.DaemonUID == uid && p.Takeable(now, live, blockID) {
			p.Take(by, now)
			w.removals = append(w.removals, *p)
		}
	}
	for i := range d.HandOffs {
		if p := &d.HandOffs[i]; p.DaemonUID == uid && p.Takeable(now, live, blockID) {
			p.Take(by, now)
			w.handOffs = append(w.handOffs, *p)
		}
	}
	for i := range d.Exits {
		// Exits are handed to a Pane that started the agent, or to one of a Pane that is no longer live.
		p := &d.Exits[i]
		mine := by != "" && p.Entry.PaneBlock == by || live != nil && !live[p.Entry.PaneBlock]
		if p.Entry.DaemonUID == uid && mine && p.Takeable(now, live, blockID) {
			p.Take(by, now)
			w.exits = append(w.exits, *p)
		}
	}
	for i := range d.Clears {
		if p := &d.Clears[i]; p.DaemonUID == uid && p.Takeable(now, live, blockID) {
			p.Take(by, now)
			w.clears = append(w.clears, *p)
		}
	}
	for i := range d.Branches {
		if p := &d.Branches[i]; p.DaemonUID == uid && p.Takeable(now, live, blockID) {
			p.Take(by, now)
			w.branches = append(w.branches, *p)
		}
	}
	return w
}

// finishPending settles what a Pane ran: an item that is done leaves the lists, one that failed has its claim released (it stays, to be run
// next time). Exits are neither: they stay claimed until the Pane confirms it has taken them (ConfirmExits), or the claim expires.
func (g *Gateway) finishPending(file, by string, done, failed pendingWork) error {
	if done.empty() && failed.empty() && len(done.wrote) == 0 {
		return nil
	}
	_, err := updateAgentsDoc(file, func(d *agentsDoc) {
		d.Pending = slices.DeleteFunc(d.Pending, func(p model.PendingRemoval) bool {
			return slices.ContainsFunc(done.removals, func(r model.PendingRemoval) bool { return sameRemoval(p, r) })
		})
		d.HandOffs = slices.DeleteFunc(d.HandOffs, func(p model.PendingHandOff) bool {
			return slices.ContainsFunc(done.handOffs, func(r model.PendingHandOff) bool { return sameHandOff(p, r) })
		})
		d.Clears = slices.DeleteFunc(d.Clears, func(p model.PendingClear) bool {
			return slices.ContainsFunc(done.clears, func(r model.PendingClear) bool { return sameClear(p, r) })
		})
		d.Branches = slices.DeleteFunc(d.Branches, func(p model.PendingBranch) bool {
			return slices.ContainsFunc(done.branches, func(r model.PendingBranch) bool { return sameBranch(p, r) })
		})
		// A branch that was written is what a newer item for the same Issue now replaces.
		for i := range d.Branches {
			for _, r := range done.wrote {
				if q := &d.Branches[i]; q.DaemonUID == r.DaemonUID && q.IssueUID == r.IssueUID && q.HeldAt.After(r.HeldAt) {
					q.Was = r.Branch
				}
			}
		}
		for i := range d.Pending {
			if slices.ContainsFunc(failed.removals, func(r model.PendingRemoval) bool { return sameRemoval(d.Pending[i], r) }) {
				d.Pending[i].Release(by)
			}
		}
		for i := range d.HandOffs {
			if slices.ContainsFunc(failed.handOffs, func(r model.PendingHandOff) bool { return sameHandOff(d.HandOffs[i], r) }) {
				d.HandOffs[i].Release(by)
			}
		}
		for i := range d.Clears {
			if slices.ContainsFunc(failed.clears, func(r model.PendingClear) bool { return sameClear(d.Clears[i], r) }) {
				d.Clears[i].Release(by)
			}
		}
		for i := range d.Branches {
			if slices.ContainsFunc(failed.branches, func(r model.PendingBranch) bool { return sameBranch(d.Branches[i], r) }) {
				d.Branches[i].Release(by)
			}
		}
	})
	return err
}

// confirmExits removes the exits a Pane has taken into its model.
func (g *Gateway) confirmExits(_ context.Context, cmd model.ConfirmExits) model.Msg {
	file, err := g.agentsFile()
	if err != nil {
		return model.ExitsConfirmed{Err: err}
	}
	if doc, err := readJSONDoc[agentsDoc](file); err == nil && !slices.ContainsFunc(doc.Exits, func(p model.PendingExit) bool {
		return slices.ContainsFunc(cmd.Exits, func(e model.AgentEntry) bool { return e.DaemonUID == p.Entry.DaemonUID && e.Block == p.Entry.Block })
	}) {
		return model.ExitsConfirmed{}
	}
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		d.Exits = slices.DeleteFunc(d.Exits, func(p model.PendingExit) bool {
			return slices.ContainsFunc(cmd.Exits, func(e model.AgentEntry) bool { return e.DaemonUID == p.Entry.DaemonUID && e.Block == p.Entry.Block })
		})
	})
	return model.ExitsConfirmed{Err: err}
}

// holdAgentClears keeps the clears a quitting Pane could not send for the daemons they belong to, one per request.
func (g *Gateway) holdAgentClears(_ context.Context, cmd model.HoldAgentClears) model.Msg {
	file, err := g.agentsFile()
	if err != nil {
		return model.AgentClearsHeld{Err: err}
	}
	now := time.Now().UTC()
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		for _, p := range cmd.Clears {
			if !slices.ContainsFunc(d.Clears, func(q model.PendingClear) bool { return sameClear(p, q) }) {
				p.HeldAt = cmpOrNow(p.HeldAt, now)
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
	b.HeldAt = cmpOrNow(b.HeldAt, time.Now())
	_, err = updateAgentsDoc(file, func(d *agentsDoc) {
		// One item per (daemon, Issue, branch, value held); an unclaimed one for the same Issue with another branch is replaced, a claimed one
		// is left to its Pane (finishPending removes it by its own key) and the new one is added beside it.
		if slices.ContainsFunc(d.Branches, func(q model.PendingBranch) bool { return sameBranch(b, q) }) {
			return
		}
		if i := slices.IndexFunc(d.Branches, func(q model.PendingBranch) bool {
			return q.DaemonUID == b.DaemonUID && q.IssueUID == b.IssueUID && !q.Claimed()
		}); i >= 0 {
			d.Branches[i] = b
		} else {
			d.Branches = append(d.Branches, b)
		}
	})
	return err
}

// statusError is an error shown as daemonError words it that still says the HTTP status kata answered, which daemonError's text loses.
// Only the writes that decide on the status make one (statusOf reads it); daemonError itself is unchanged.
type statusError struct {
	status int
	error
}

func (e statusError) Unwrap() error { return e.error }

// withStatus is daemonError(err) that keeps the status of err.
func withStatus(err error) error {
	if err == nil {
		return nil
	}
	status := client.StatusCode(err)
	if envelope, ok := errors.AsType[g.ErrorEnvelope](err); ok && status == 0 {
		status = int(envelope.Status)
	}
	return statusError{status: status, error: daemonError(err)}
}

// statusOf is the HTTP status an error of withStatus (or kata's own) carries, 0 when it says none.
func statusOf(err error) int {
	if s, ok := errors.AsType[statusError](err); ok {
		return s.status
	}
	return client.StatusCode(err)
}

// gone says err is the daemon's answer that what the write names does not exist: for a removal, it is removed.
func gone(err error) bool { return statusOf(err) == http.StatusNotFound }

// runPending runs what the daemon with instance uid is owed, claiming each item first (claimPending) so that another Pane does not run it
// too, and settling it after (finishPending): for each removal, what is left at the agent's Agent address and then the record (an
// answer that it is gone counts as removed); for each hand-off, the Issue read and, when it is open and no agent works on it, handed to
// a person; each held clear of a raised request, and each work.branch the Issue still holds the value it had. The exits held for it
// are returned for the Pane to raise (and confirm). A failed item keeps its place, its claim released; one whose Issue the daemon
// no longer has is dropped.
func (g *Gateway) runPending(ctx context.Context, workspace, uid, paneBlock string) (exited []model.AgentEntry, err error) {
	if uid == "" {
		return nil, nil
	}
	file, err := g.agentsFile()
	if err != nil {
		return nil, err
	}
	// Tern is asked, and the file written, only when something is kept for this daemon.
	if doc, err := readJSONDoc[agentsDoc](file); err != nil || !doc.holdsFresh(uid) {
		return nil, err
	}
	live, _, liveErr := g.liveBlocks(ctx, false)
	if liveErr != nil {
		live = nil
	}
	w, err := g.claimPending(file, uid, paneBlock, live)
	if err != nil || w.empty() {
		return nil, err
	}
	var errs []error
	var done, failed pendingWork
	if len(w.removals) > 0 {
		hostID, err := g.thisHostID()
		if err != nil {
			errs = append(errs, err)
			failed.removals = w.removals
		} else {
			for _, p := range w.removals {
				// It may have come back since the claim.
				if entries, err := ReadAgents(file); err == nil && agentBack(entries, p) {
					done.removals = append(done.removals, p)
					continue
				}
				err := g.withDaemon(ctx, workspace, func(c *Client) error {
					if p.Address != "" {
						if err := c.ClearAgentAddress(ctx, model.ClearAgentAddress{ProjectID: p.ProjectID, UID: p.IssueUID, Actor: model.AgentAddressActor(p.Address), Address: p.Address}); err != nil && !gone(err) {
							return err
						}
					}
					if err := c.removeHostRecord(ctx, p.ProjectID, p.IssueUID, hostID, p.Block); err != nil && !gone(err) {
						return err
					}
					return nil
				})
				if err != nil {
					errs = append(errs, err)
					failed.removals = append(failed.removals, p)
				} else {
					done.removals = append(done.removals, p)
				}
			}
		}
	}
	for _, h := range w.handOffs {
		if err := g.withDaemon(ctx, workspace, func(c *Client) error { return g.releaseHandOff(ctx, c, file, h) }); err != nil {
			errs = append(errs, err)
			failed.handOffs = append(failed.handOffs, h)
		} else {
			done.handOffs = append(done.handOffs, h)
		}
	}
	for _, p := range w.clears {
		err := g.withDaemon(ctx, workspace, func(c *Client) error {
			return c.ClearAgentAttention(ctx, model.ClearAgentAttention{ProjectID: p.ProjectID, UID: p.IssueUID, Actor: p.Actor, From: p.From, Address: p.Address, Messages: p.Messages})
		})
		switch {
		case err != nil && !gone(err):
			errs = append(errs, err)
			failed.clears = append(failed.clears, p)
		default:
			done.clears = append(done.clears, p)
		}
	}
	for _, p := range w.branches {
		// An older item whose Issue has a newer one is not written: the newer one is the branch the person ended with.
		if g.newerBranchHeld(file, w.branches, p) {
			done.branches = append(done.branches, p)
			continue
		}
		var wrote bool
		err := g.withDaemon(ctx, workspace, func(c *Client) (err error) { wrote, err = c.writeBranchIfUnchanged(ctx, p); return err })
		switch status := statusOf(err); {
		case err == nil:
			done.branches = append(done.branches, p)
			if wrote {
				done.wrote = append(done.wrote, p)
			}
		case gone(err) || status >= http.StatusBadRequest && status < http.StatusInternalServerError && !temporaryRefusal(status):
			// The daemon refused it for good (a 4xx that is not a passing one): retrying changes nothing.
			done.branches = append(done.branches, p)
		default:
			errs = append(errs, err)
			failed.branches = append(failed.branches, p)
		}
	}
	errs = append(errs, g.finishPending(file, paneBlock, done, failed))
	for _, x := range w.exits {
		exited = append(exited, x.Entry)
	}
	return exited, errors.Join(errs...)
}

// writeBranchIfUnchanged writes the held work.branch only while the Issue's work.branch is still what it was when the item was kept,
// as one guarded write (kata checks the value it replaces): one that changed since, before the read or between it and the write, is
// someone's own and is left, and the item is done.
func (c *Client) writeBranchIfUnchanged(ctx context.Context, p model.PendingBranch) (wrote bool, err error) {
	metadata, found, err := c.readMetadata(ctx, p.ProjectID, p.IssueUID)
	if err != nil || !found {
		return false, err
	}
	var seen *string
	var current string
	if raw, ok := metadata[model.WorkBranchKey]; ok {
		_ = json.Unmarshal(raw, &current)
		text := string(raw)
		seen = &text
	}
	if current != p.Was {
		return false, nil
	}
	if _, err := c.patchMetadataKey(ctx, p.ProjectID, p.IssueUID, p.Actor, model.WorkBranchKey, p.Branch, seen); err != nil {
		if daemonCode(err) == "metadata_guard_failed" {
			return false, nil
		}
		return false, withStatus(err)
	}
	return true, nil
}

// temporaryRefusal says a 4xx answer that passes: not signed in yet, a request that timed out, too many requests.
func temporaryRefusal(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
}

// newerBranchHeld says another branch item for the same daemon and Issue, held after p, waits in this run or in the file.
func (g *Gateway) newerBranchHeld(file string, claimed []model.PendingBranch, p model.PendingBranch) bool {
	newer := func(q model.PendingBranch) bool {
		return q.DaemonUID == p.DaemonUID && q.IssueUID == p.IssueUID && !sameBranch(p, q) && q.HeldAt.After(p.HeldAt)
	}
	if slices.ContainsFunc(claimed, newer) {
		return true
	}
	doc, err := readJSONDoc[agentsDoc](file)
	return err == nil && slices.ContainsFunc(doc.Branches, newer)
}

// releaseHandOff hands the Issue of a stopped agent to a person, as a stop on its own daemon does: only an Issue that is open, with the
// labels swapped when it holds ready-for-agent. It is dropped (nil) only for evidence that an agent works on the Issue again: an entry in
// agents.json for another block that started at or after the stop, or an Agent record of another host, or of this host for a block
// that agents.json still holds. An Issue kata no longer has needs nothing; one that cannot be read is an error.
func (g *Gateway) releaseHandOff(ctx context.Context, c *Client, file string, h model.PendingHandOff) error {
	entries, _ := ReadAgents(file)
	if slices.ContainsFunc(entries, func(e model.AgentEntry) bool {
		return e.IssueUID == h.IssueUID && e.Block != h.Block && !e.StartedAt.Before(h.StoppedAt)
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
		host, block, ok := model.ParseAgentRecordKey(key)
		if !ok || host == hostID && block == h.Block {
			continue
		}
		if host != hostID || slices.ContainsFunc(entries, func(e model.AgentEntry) bool { return e.Block == block && e.IssueUID == h.IssueUID }) {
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
	// What is held stays held: kata would refuse each write of a read-only connection.
	if !cmd.HeldOnly {
		if readOnly, err := g.readOnlyConnection(ctx, cmd.Workspace); err == nil && readOnly {
			return model.AgentsReconciled{}
		}
	}
	exited, perr := g.runPending(ctx, cmd.Workspace, uid, cmd.PaneBlock)
	errs := []error{perr}
	if cmd.HeldOnly {
		return model.AgentsReconciled{Exited: exited, Err: errors.Join(errs...)}
	}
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
func (g *Gateway) ReadPendingWrites() (model.PendingWrites, error) {
	file, err := g.agentsFile()
	if err != nil {
		return model.PendingWrites{}, err
	}
	doc, err := readJSONDoc[agentsDoc](file)
	doc.dropStale(time.Now())
	return model.PendingWrites{Removals: doc.Pending, HandOffs: doc.HandOffs, Exits: doc.Exits, Clears: doc.Clears, Branches: doc.Branches}, err
}
