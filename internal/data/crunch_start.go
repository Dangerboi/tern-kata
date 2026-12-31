package data

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/teammate"
)

// crunchRunTitle names the run's Issue to its lead.
const crunchRunTitle = "Crunch run"

func (g *Gateway) crunchRunsPath() (string, error) {
	state, err := g.stateDir()
	if err != nil {
		return "", err
	}
	return CrunchFile(state), nil
}

func findCrunchRun(path, uid string) (model.CrunchRun, bool, error) {
	runs, err := ReadCrunchRuns(path)
	if i := slices.IndexFunc(runs, func(r model.CrunchRun) bool { return r.IssueUID == uid }); i >= 0 {
		return runs[i], true, err
	}
	return model.CrunchRun{}, false, err
}

// crunchRunOf finds the run of the Project on the daemon, as AddCrunchRun counts them.
func crunchRunOf(runs []model.CrunchRun, projectID int64, daemon string) (model.CrunchRun, bool) {
	i := slices.IndexFunc(runs, func(r model.CrunchRun) bool {
		return r.ProjectID == projectID && (daemon == "" || !model.OtherDaemon(r.DaemonUID, daemon))
	})
	if i < 0 {
		return model.CrunchRun{}, false
	}
	return runs[i], true
}

// onCrunchDaemon runs fn against the daemon workspace reaches, within the one-shot budget.
func (g *Gateway) onCrunchDaemon(ctx context.Context, workspace string, fn func(context.Context, *Client) error) error {
	_, err := g.call(ctx, workspace, func(ctx context.Context, c *Client) (model.Msg, error) { return nil, fn(ctx, c) })
	return err
}

// publishCrunchState writes the run's flags and state on its Issue, for people reading Kata. The record decides, so a write that
// fails stops nothing.
func (g *Gateway) publishCrunchState(ctx context.Context, run model.CrunchRun) {
	_ = g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, run.IssueUID, run.Actor, map[string]any{crunchRunKey: map[string]any{"flags": run.Flags, "state": run.State}})
	})
}

// tellCrunchLead writes message to the lead's address on the run's Issue from the person, as Team's end message is written.
func (g *Gateway) tellCrunchLead(ctx context.Context, workspace string, run model.CrunchRun, message string) (model.AgentMessageSent, error) {
	var sent model.AgentMessageSent
	err := g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) (err error) {
		sent, err = c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: run.IssueUID, Actor: run.Actor,
			Address: run.LeadAddress, Message: message})
		return err
	})
	return sent, err
}

// crunchRefusal is why the agent settings cannot make a Crunch run, "" when they can: the lead is driven by message and names
// its comments, so it needs what a Team's coordinator needs.
func crunchRefusal(settings AgentSettings, actor string) string {
	if agentNoAddress(settings.Command) != "" {
		return "Crunch needs an omp agent: the agent command is not omp, so no extension loads."
	}
	if actor == "" {
		return "Crunch needs an actor: agents have no address without one."
	}
	// A block id has up to 20 digits.
	if settings.Name == "" || !teammate.Valid(settings.Name+"-"+strings.Repeat("9", 20)) {
		return fmt.Sprintf("The agent name %q cannot be a teammate: <name>-<block id> must be at most 64 bytes.", settings.Name)
	}
	return ""
}

// startCrunch starts a run in the Project, or resumes its paused one (see model.StartCrunch).
func (g *Gateway) startCrunch(ctx context.Context, cmd model.StartCrunch) model.CrunchStarted {
	failed := func(err error) model.CrunchStarted { return model.CrunchStarted{Err: err} }
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return failed(cmp.Or(err, errors.New("tern-kata's folders are not known")))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return failed(err)
	}
	if reason := crunchRefusal(cfg.For(cmd.ProjectName), cmd.Actor); reason != "" {
		return failed(errors.New(reason))
	}
	if cmd.Placement == model.AgentSplit && cmd.PaneBlock == "" {
		return failed(errors.New("A split needs a Pane to split: use --tab or --background."))
	}
	if err := g.checkConnection(ctx); err != nil {
		return failed(err)
	}
	if readOnly, err := g.readOnlyConnection(ctx, cmd.Workspace); err == nil && readOnly {
		return failed(model.ErrReadOnly)
	}
	daemonUID, daemonName, err := g.daemonOf(ctx, cmd.Workspace)
	if err != nil {
		return failed(err)
	}
	path := CrunchFile(dirs.State)
	runs, err := ReadCrunchRuns(path)
	if err != nil {
		return failed(err)
	}
	have, found := crunchRunOf(runs, cmd.ProjectID, daemonUID)
	var out model.CrunchStarted
	switch {
	case cmd.Resume && !found:
		return failed(fmt.Errorf("There is no paused Crunch run in %s.", cmd.ProjectName))
	case cmd.Resume:
		out = g.resumeCrunch(ctx, cmd, path, have)
	case found:
		out.Existing = &have
	default:
		out = g.newCrunch(ctx, cmd, path, daemonUID, daemonName)
	}
	runs, err = ReadCrunchRuns(path)
	out.Runs, out.Err = runs, cmp.Or(out.Err, err)
	return out
}

func (g *Gateway) newCrunch(ctx context.Context, cmd model.StartCrunch, path, daemonUID, daemonName string) model.CrunchStarted {
	failed := func(err error) model.CrunchStarted { return model.CrunchStarted{Err: err} }
	site, err := g.issueCheckout(cmd.Workspace, cmd.ProjectName)
	if err != nil {
		return failed(err)
	}
	// Asked before anything is made or claimed: a run that cannot open its pull requests is refused.
	var pulls model.CrunchRun
	if cmd.Flags.PR {
		pulls.Flags = cmd.Flags
		if err := g.prepareCrunchPR(ctx, site.dir, &pulls); err != nil {
			return failed(err)
		}
	}
	// Read before the lead starts, so that nothing it does counts as having been there.
	before, changesErr := crunchChanges(ctx, site.dir)
	var uid, ref string
	if err := g.onCrunchDaemon(ctx, cmd.Workspace, func(ctx context.Context, c *Client) (err error) {
		uid, ref, err = c.CreateCrunchIssue(ctx, cmd.ProjectID, cmd.Actor, cmd.Flags)
		return err
	}); err != nil {
		return failed(err)
	}
	now := g.now().UTC().Truncate(time.Second)
	run := model.CrunchRun{IssueUID: uid, IssueRef: ref, ProjectID: cmd.ProjectID, Project: cmd.ProjectName, Actor: cmd.Actor, Flags: cmd.Flags,
		State: model.CrunchRunning, Checkout: site.dir, CheckoutBefore: before, StartedAt: now, LeadSeen: &now,
		DaemonUID: daemonUID, DaemonName: daemonName, Inbox: cmd.Inbox,
		MayMerge: pulls.MayMerge, MergeRepo: pulls.MergeRepo, MergeNote: pulls.MergeNote,
		BaseRemote: pulls.BaseRemote, BaseBranch: pulls.BaseBranch}
	if err := AddCrunchRun(path, run); err != nil {
		if exists, ok := errors.AsType[*CrunchRunExistsError](err); ok {
			// Two starts at once get the same Issue from kata; then it is the other's run and stays open.
			if exists.Run.IssueUID != uid {
				if err := g.closeUnusedCrunchIssue(ctx, run); err != nil {
					return model.CrunchStarted{Existing: &exists.Run, Note: "The Issue " + ref + " was made for nothing and could not be closed: " + model.Reason(err) + "."}
				}
			}
			return model.CrunchStarted{Existing: &exists.Run}
		}
		return failed(errors.Join(err, g.closeUnusedCrunchIssue(ctx, run)))
	}
	saved, entry, note, err := g.startCrunchLead(ctx, cmd, path, run)
	if err != nil {
		closeErr := g.closeUnusedCrunchIssue(ctx, run)
		_, _, removeErr := RemoveCrunchRun(path, uid)
		return failed(errors.Join(err, closeErr, removeErr))
	}
	if changesErr != nil {
		note = joinNotes(note, "The checkout's changed files could not be read, so the run cannot tell which change later: "+model.Reason(changesErr)+".")
	}
	if saved.MergeNote != "" {
		note = joinNotes(note, saved.MergeNote)
	}
	return model.CrunchStarted{Run: saved, Lead: entry, Note: note}
}

// closeUnusedCrunchIssue closes the Issue of a run that never began.
func (g *Gateway) closeUnusedCrunchIssue(ctx context.Context, run model.CrunchRun) error {
	ctx = context.WithoutCancel(ctx)
	return g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		_, err := c.closeRaw(ctx, model.CloseIssueCmd{UID: run.IssueUID, ProjectID: run.ProjectID, Actor: run.Actor, Reason: model.ReasonWontfix,
			Message: "Closed by tern-kata: the Crunch run on this Issue did not start.", Key: "tern-kata-crunch-unused-" + run.IssueUID})
		return closeError(err)
	})
}

// startCrunchLead starts the lead of the recorded run and saves where it is.
func (g *Gateway) startCrunchLead(ctx context.Context, cmd model.StartCrunch, path string, run model.CrunchRun) (model.CrunchRun, model.AgentEntry, string, error) {
	started := g.startAgent(ctx, model.StartAgent{Placement: cmd.Placement, IssueUID: run.IssueUID, IssueRef: run.IssueRef, IssueTitle: crunchRunTitle,
		ProjectID: run.ProjectID, ProjectName: run.Project, Workspace: run.Checkout, PaneBlock: cmd.PaneBlock, Actor: run.Actor,
		Lead: &model.CrunchLead{RunUID: run.IssueUID, PR: run.Flags.PR, Merge: run.Flags.Merge && run.MayMerge}})
	if started.Err != nil {
		return run, model.AgentEntry{}, "", started.Err
	}
	entry := started.Entry
	saved, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		r.LeadBlock, r.LeadAddress, r.LeadTeammate = entry.Block, entry.Address, entry.Teammate+"-"+entry.Block
		return nil
	})
	if err != nil {
		state, stateErr := g.stateDir()
		var closeErr error
		if stateErr == nil {
			_, closeErr = g.closeAndForget(context.WithoutCancel(ctx), filepath.Join(state, AgentsFile), entry.Block)
		}
		return run, model.AgentEntry{}, "", closeStartError("Crunch lead", entry.Block, "the run could not be recorded", err, cmp.Or(stateErr, closeErr))
	}
	note := started.Note
	if started.Problem != "" {
		note = joinNotes(note, "The lead started, but "+started.Problem+".")
	}
	return saved, entry, note, nil
}

// crunchLeadEntry is the entry of the run's lead when its block is open and its program has not exited. A run whose lead has no
// entry asks Tern nothing.
func (g *Gateway) crunchLeadEntry(ctx context.Context, run model.CrunchRun) (model.AgentEntry, bool, error) {
	state, err := g.stateDir()
	if err != nil {
		return model.AgentEntry{}, false, err
	}
	entries, err := ReadAgents(filepath.Join(state, AgentsFile))
	if err != nil {
		return model.AgentEntry{}, false, err
	}
	i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.Block == run.LeadBlock && e.IssueUID == run.IssueUID })
	if run.LeadBlock == "" || i < 0 {
		return model.AgentEntry{}, false, nil
	}
	listed, _, err := g.blockListing(ctx, true)
	if err != nil {
		return model.AgentEntry{}, false, fmt.Errorf("cannot ask Tern which blocks are open: %w", err)
	}
	if len(listed.live) == 0 {
		return model.AgentEntry{}, false, errNoBlocksListed
	}
	return entries[i], listed.live[run.LeadBlock] && !listed.exited[run.LeadBlock], nil
}

// resumeCrunch runs a paused run again. It does not look whether an outage or a provider error that paused it is over: the next
// call that fails says so again.
func (g *Gateway) resumeCrunch(ctx context.Context, cmd model.StartCrunch, path string, run model.CrunchRun) model.CrunchStarted {
	failed := func(err error) model.CrunchStarted { return model.CrunchStarted{Err: err} }
	switch run.State {
	case model.CrunchRunning:
		return model.CrunchStarted{Existing: &run}
	case model.CrunchStopping:
		return failed(fmt.Errorf("The Crunch run on %s is stopping, so it cannot be resumed.", run.IssueRef))
	}
	if run.Actor != cmd.Actor {
		return failed(fmt.Errorf("The Crunch run on %s was started by %s; resume it under that actor.", run.IssueRef, run.Actor))
	}
	entry, alive, err := g.crunchLeadEntry(ctx, run)
	if err != nil {
		return failed(err)
	}
	var pause model.CrunchPause
	var note string
	// One guarded write leaves the paused state, so of two resumes at once only one starts a lead.
	resumed, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		pause, note = r.Pause, r.PauseNote
		if err := r.Resume(); err != nil {
			return err
		}
		r.Nudged, r.NudgedAt = "", nil
		r.Inbox = cmp.Or(cmd.Inbox, r.Inbox)
		if !alive {
			now := g.now().UTC().Truncate(time.Second)
			r.LeadBlock, r.LeadAddress, r.LeadTeammate, r.LeadSeen = "", "", "", &now
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	out := model.CrunchStarted{Run: resumed, Resumed: true, Lead: entry}
	if alive {
		sent, err := g.tellCrunchLead(ctx, cmd.Workspace, resumed, fmt.Sprintf("Crunch on %s is running again. Run `tern-kata crunch-lead next`.", resumed.IssueRef))
		switch {
		case err != nil:
			out.Note = "The lead could not be told: " + model.Reason(err) + "."
		case sent.Held != "":
			out.Note = "The lead has not read an earlier message, so it was not told again."
		}
	} else {
		saved, lead, leadNote, err := g.startCrunchLead(ctx, cmd, path, resumed)
		if err != nil {
			_, pauseErr := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
				r.PauseFor(pause, note)
				return nil
			})
			return failed(errors.Join(err, pauseErr))
		}
		out.Run, out.Lead, out.Note = saved, lead, leadNote
	}
	// The base may have moved while the run was paused. A fetch that fails leaves it as it was, and the next one says why.
	if out.Run.Flags.PR {
		if err := g.fetchCrunchBase(ctx, out.Run.Checkout, out.Run.BaseRemote, out.Run.BaseBranch); err != nil {
			out.Note = joinNotes(out.Note, "The base could not be fetched: "+model.Reason(err)+".")
		}
	}
	g.publishCrunchState(ctx, out.Run)
	return out
}

// setCrunchState pauses or stops a run. A stop that finds no Issue being worked ends it at once.
func (g *Gateway) setCrunchState(ctx context.Context, cmd model.SetCrunchState) model.CrunchStateSet {
	out := model.CrunchStateSet{IssueRef: cmd.IssueRef, Stop: cmd.Stop}
	path, err := g.crunchRunsPath()
	if err != nil {
		out.Err = err
		return out
	}
	run, err := UpdateCrunchRun(path, cmd.IssueUID, func(r *model.CrunchRun) error {
		switch {
		case cmd.Stop && r.State == model.CrunchStopping:
			return nil
		case cmd.Stop:
			return r.Stop()
		case r.State == model.CrunchStopping:
			return &model.CrunchMoveError{Reason: "The run is stopping, so it cannot be paused."}
		}
		r.PauseFor(model.CrunchPauseAsked, "")
		return nil
	})
	if errors.Is(err, ErrNoCrunchRun) {
		err = fmt.Errorf("There is no Crunch run on %s.", cmd.IssueRef)
	}
	if err == nil {
		g.publishCrunchState(ctx, run)
		if cmd.Stop && !crunchBusy(run) {
			out.Summary, out.Ended, err = g.endCrunch(ctx, run.IssueUID)
		}
	}
	out.Err = err
	runs, err := ReadCrunchRuns(path)
	out.Runs, out.Err = runs, cmp.Or(out.Err, err)
	return out
}

// previewCrunch says what a run with these flags would do. It writes nothing.
func (g *Gateway) previewCrunch(ctx context.Context, cmd model.PreviewCrunch) model.CrunchPreviewed {
	run := model.CrunchRun{ProjectID: cmd.ProjectID, Flags: cmd.Flags, State: model.CrunchRunning, Checkout: cmd.Workspace}
	out := model.CrunchPreviewed{ProjectID: cmd.ProjectID, Flags: cmd.Flags}
	issues, err := g.crunchIssues(withConnection(ctx, cmd.Connection), run)
	if err != nil {
		out.Err = err
		return out
	}
	out.Plan = model.PlanCrunch(run, issues)
	return out
}

// CrunchStatus is the Project's run on the daemon workspace reaches and what it can do now; found is false without one. It writes
// nothing. When only Kata cannot answer, the run is still returned with the error.
func (g *Gateway) CrunchStatus(ctx context.Context, workspace string, projectID int64) (run model.CrunchRun, found bool, plan model.CrunchPlan, err error) {
	path, err := g.crunchRunsPath()
	if err != nil {
		return run, false, plan, err
	}
	runs, err := ReadCrunchRuns(path)
	if err != nil || len(runs) == 0 {
		return run, false, plan, err
	}
	daemon, _, err := g.daemonOf(ctx, workspace)
	if err != nil {
		return run, false, plan, err
	}
	if run, found = crunchRunOf(runs, projectID, daemon); !found {
		return run, false, plan, nil
	}
	issues, err := g.crunchIssues(ctx, run)
	if err != nil {
		return run, true, plan, err
	}
	return run, true, model.PlanCrunch(run, issues), nil
}
