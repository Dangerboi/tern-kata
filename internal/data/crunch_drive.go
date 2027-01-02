package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

const (
	// crunchLeadQuiet is how long the lead has to have been away from `crunch-lead` before it is nudged.
	crunchLeadQuiet = 2 * time.Minute
	// crunchLeadPatience is how long a lead may leave a message that reached it unanswered before it counts as silent.
	crunchLeadPatience = 30 * time.Minute
	// crunchNudgeAgain is how long an idle lead is left before it is told of the same plan again.
	crunchNudgeAgain = 10 * time.Minute
)

// errCrunchUnchanged ends a guarded update that has nothing to write.
var errCrunchUnchanged = errors.New("nothing to change")

// driveCrunch moves every run of crunch.json forward (see model.DriveCrunch). One run's failure never stops the next. With no run
// recorded it asks nobody.
func (g *Gateway) driveCrunch(ctx context.Context, cmd model.DriveCrunch) model.CrunchDriven {
	var out model.CrunchDriven
	path, err := g.crunchRunsPath()
	if err != nil {
		out.Err = err
		return out
	}
	runs, err := ReadCrunchRuns(path)
	if err != nil || len(runs) == 0 {
		out.Err = err
		return out
	}
	exited := cmd.Exited
	if cmd.Headless {
		agentsFile := filepath.Join(filepath.Dir(path), AgentsFile)
		entries, err := ReadAgents(agentsFile)
		// With no entry there is no block to judge: every lead is gone by its entry.
		if err == nil && len(entries) > 0 {
			exited, err = g.headlessExited(ctx, agentsFile, cmd.HostLoadedAt, entries)
		}
		if err != nil {
			out.Runs, out.Err = runs, err
			return out
		}
	}
	for _, run := range runs {
		if err := g.driveCrunchRun(ctx, cmd, path, run.IssueUID, exited, &out); err != nil && ctx.Err() == nil {
			out.Failures = append(out.Failures, model.Cannot("drive", "the Crunch run on "+run.IssueRef, err))
		}
	}
	out.Runs, out.Err = ReadCrunchRuns(path)
	return out
}

func (g *Gateway) driveCrunchRun(ctx context.Context, cmd model.DriveCrunch, path, uid string, exited []string, out *model.CrunchDriven) error {
	run, found, err := findCrunchRun(path, uid)
	if err != nil || !found {
		return err
	}
	drives := false
	// Whatever changed the run since it was last written there shows on its Issue.
	defer func() {
		if drives {
			g.publishCrunchState(ctx, run)
		}
	}()
	// A run is driven under the actor that started it: its claims and its messages are that actor's. A Pane of another leaves it.
	workspace := cmd.Workspace
	if cmd.Headless {
		workspace = run.Checkout
	} else if run.Actor != cmd.Actor {
		return nil
	}
	if run.Actor == "" {
		return nil
	}
	daemon, _, err := g.daemonOf(ctx, workspace)
	if err != nil {
		return err
	}
	if daemon != "" && model.OtherDaemon(run.DaemonUID, daemon) {
		return nil
	}
	if readOnly, err := g.readOnlyConnection(ctx, workspace); err == nil && readOnly {
		return nil
	}
	agentsFile := filepath.Join(filepath.Dir(path), AgentsFile)
	entries, err := ReadAgents(agentsFile)
	if err != nil {
		return err
	}
	drives = true
	// Silence is judged as of began: a machine that sleeps in the middle of a drive leaves a gap for the next one to see.
	began := g.now().UTC().Truncate(time.Second)
	if run.Drove(began, crunchRowGap) {
		saved, err := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
			if !r.Drove(began, crunchRowGap) {
				return errCrunchUnchanged
			}
			return nil
		})
		switch {
		case err == nil:
			run = saved
		case errors.Is(err, ErrNoCrunchRun):
			return nil
		case !errors.Is(err, errCrunchUnchanged):
			return err
		}
	}
	if run.LeadBlock == "" {
		since := run.StartedAt
		if run.LeadSeen != nil {
			since = *run.LeadSeen
		}
		if run.LeadStarting != nil {
			since = *run.LeadStarting
		}
		if !crunchAged(g.now(), since, model.TeamPendingMaxAge) {
			return nil // a start is under way
		}
		// A start that died after starting the lead but before recording its block left the lead's entry.
		if i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.IssueUID == uid && !slices.Contains(exited, e.Block) }); i >= 0 {
			e := entries[i]
			if run, err = UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
				if r.LeadBlock == "" {
					r.LeadBlock, r.LeadAddress, r.LeadTeammate, r.LeadStarting = e.Block, e.Address, e.Teammate+"-"+e.Block, nil
					// The lead may have started work before its block was recorded.
					for i := range r.Issues {
						if t := &r.Issues[i]; t.Stage == model.CrunchWorking && t.LeadBlock == "" {
							t.LeadBlock = e.Block
						}
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	alive := agentAlive(entries, exited, run.LeadBlock, run.IssueUID)
	if !alive && (run.State == model.CrunchRunning || run.Pause == model.CrunchPauseLeadSilent) {
		block := run.LeadBlock
		saved, err := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
			// A resume that replaced the lead meanwhile is not this lead's loss.
			if r.LeadBlock != block || !r.PauseFor(model.CrunchPauseLeadGone, "The lead's block is gone.") {
				return errCrunchUnchanged
			}
			r.LeadStarting = nil
			return nil
		})
		switch {
		case err == nil:
			run = saved
			out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s is paused: its lead is gone.", run.IssueRef))
		case !errors.Is(err, errCrunchUnchanged):
			return err
		}
	}

	settled, err := g.settleCrunch(ctx, uid)
	if errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	if err != nil {
		return g.crunchOutage(ctx, path, uid, err, out)
	}
	run = settled
	closedByHand := false
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		state, err := c.ReadCrunchIssue(ctx, uid)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			closedByHand = true
			return nil
		}
		closedByHand = err == nil && state.Status != "open"
		return err
	}); err != nil {
		return g.crunchOutage(ctx, path, uid, err, out)
	}
	// Closing the run's Issue by hand stops the run: what is being worked is finished as after `stop`.
	if closedByHand && run.State != model.CrunchStopping {
		stopped, err := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
			if r.State == model.CrunchStopping {
				return errCrunchUnchanged
			}
			return r.Stop()
		})
		switch {
		case err == nil:
			run = stopped
			out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s is stopping: its Issue was closed.", run.IssueRef))
		case !errors.Is(err, errCrunchUnchanged):
			return err
		}
	}

	if err := g.crunchAttention(ctx, path, uid, false); err != nil {
		if DaemonUnreachable(err) || unreachable(err) {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
		// A request kata refuses is said and the run goes on.
		out.Failures = append(out.Failures, model.Cannot("raise", "an Attention request of the Crunch run on "+run.IssueRef, err))
	}
	// A stop without a lead waits for the agents only while they work, so it looks at them too.
	if run.State != model.CrunchPaused && (alive || run.State == model.CrunchStopping && run.Flags.FullAgents) {
		if run, err = g.lookAtCrunch(ctx, path, run); err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
	}

	// unheard is why the lead counts as silent or out of reach, "" while it does not.
	var pause model.CrunchPause
	var unheard string
	switch {
	case !alive:
	case run.LeadSilent(began, crunchLeadPatience):
		pause, unheard = model.CrunchPauseLeadSilent, "It ran no command for 30 minutes after a message reached it."
		// Read now: a paused run lists no stuck agent.
		var stuck []string
		for _, s := range model.PlanCrunch(run, nil).Stuck {
			stuck = append(stuck, s.Ref)
		}
		if len(stuck) > 0 {
			unheard += " Stuck meanwhile: " + strings.Join(stuck, ", ") + "."
		}
	case run.State == model.CrunchStopping:
		// What a failed message left there; see nudgeCrunchLead.
		unheard = run.Unheard
	}
	// The drive ends only a stopping run; a running one is ended by its lead's `next`.
	switch run.State {
	case model.CrunchPaused:
		return nil
	case model.CrunchRunning:
		if unheard != "" {
			return g.pauseUnheardLead(path, run, pause, unheard, began, out)
		}
		if run.WakeAgents {
			if _, err := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error { r.WakeAgents = false; return nil }); err != nil {
				return err
			}
			if note := g.wakeCrunchAgents(ctx, workspace, run); note != "" {
				out.Lines = append(out.Lines, note)
			}
		}
		merged, err := g.mergeCrunch(ctx, run)
		if err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
		if run = merged; run.State == model.CrunchPaused && run.Pause == model.CrunchPauseGitHub {
			out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s is paused: GitHub cannot be reached.", run.IssueRef))
			g.publishCrunchState(ctx, run)
			return nil
		}
		issues, err := g.crunchIssues(ctx, run)
		if err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
		return g.nudgeCrunchLead(ctx, workspace, path, run, model.PlanCrunch(run, issues), began, out, crunchAgentsGone(run, entries, exited, g.now())...)
	}
	// A lead that is there finishes what is being worked and accepts each close. Only one that is gone loses what it works on:
	// a silent one may still have subagents at work.
	if run.State == model.CrunchStopping {
		// Nothing is merged any more, and what the person merged or closed is still taken as that.
		looked, err := g.mergeCrunch(ctx, run)
		if err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
		run = looked
	}
	worked := crunchBusy(run)
	var how crunchEnd
	switch {
	case !alive:
		how.withoutLead = true
		// An agent of its own goes on without the lead, so the run waits for it.
		const reason = "the run was stopped and its lead is gone"
		if err := g.letGoWorked(ctx, crunchIdle(run, entries, exited, g.now()), reason); err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
		// Nobody finishes what a living agent reported, and nobody is told of one that stopped: neither is waited for.
		for _, t := range run.Issues {
			if run.Flags.FullAgents && t.Stage == model.CrunchWorking && run.Quiet(&t) {
				if err := g.letGoCrunch(ctx, uid, t.UID, reason, ""); err != nil {
					return g.crunchOutage(ctx, path, uid, err, out)
				}
			}
		}
		// A mend nobody is at work on any more is not waited for either.
		for _, t := range run.Issues {
			if _, runs := crunchAgentAt(entries, exited, t); run.Mending(&t) && (!run.Flags.FullAgents || !runs || run.Quiet(&t)) {
				if err := g.parkCrunchPR(ctx, path, run, t, "the run was stopped and its lead is gone while it was being mended", ""); err != nil {
					return g.crunchOutage(ctx, path, uid, err, out)
				}
			}
		}
	case unheard != "" && !worked:
		seen := crunchLeadSeen(run)
		how.withoutLead, how.heard = true, &seen
		if pause == model.CrunchPauseLeadSilent {
			how.silent = began
		} else {
			how.kept = unheard
		}
	default:
		if unheard != "" && run.Unheard != unheard {
			seen := crunchLeadSeen(run)
			saved, err := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
				if !crunchLeadSeen(*r).Equal(seen) || pause == model.CrunchPauseLeadSilent && !r.LeadSilent(began, crunchLeadPatience) {
					return errCrunchUnchanged
				}
				r.Unheard = unheard
				return nil
			})
			switch {
			case err == nil:
				run = saved
			case !errors.Is(err, errCrunchUnchanged):
				return err
			}
		}
		if worked || len(run.Unaccepted()) > 0 || crunchUntold(run) {
			return g.nudgeCrunchLead(ctx, workspace, path, run, model.CrunchPlan{}, began, out)
		}
		how.holdUntold = true
	}
	_, ended, err := g.endCrunch(ctx, uid, how)
	if err != nil {
		return g.crunchOutage(ctx, path, uid, err, out)
	}
	if ended {
		out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s has ended.", run.IssueRef))
	}
	return nil
}

// crunchUntold says whether an Issue that was started ended without the lead being told, so that its subagent may still be at
// work on it.
func crunchUntold(run model.CrunchRun) bool {
	return slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return t.Owed == model.CrunchOwesReading && t.StartedAt != nil })
}

// crunchOutage pauses the run when err says Kata cannot be reached, so that silence is never read as an empty queue. Any other
// error is returned: a slow answer or a cancelled context is not an outage.
func (g *Gateway) crunchOutage(ctx context.Context, path, uid string, err error, out *model.CrunchDriven) error {
	if ctx.Err() != nil || !DaemonUnreachable(err) && !unreachable(err) {
		return err
	}
	run, updateErr := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
		if !r.PauseFor(model.CrunchPauseKata, model.Reason(err)) {
			return errCrunchUnchanged
		}
		return nil
	})
	switch {
	case updateErr == nil:
		out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s is paused: Kata cannot be reached.", run.IssueRef))
		return nil
	case errors.Is(updateErr, errCrunchUnchanged):
		return nil
	}
	return updateErr
}

// crunchLeadSeen is when the lead last used `crunch-lead`, or else when the run started.
func crunchLeadSeen(run model.CrunchRun) time.Time {
	if run.LeadSeen != nil {
		return *run.LeadSeen
	}
	return run.StartedAt
}

// pauseUnheardLead pauses a running run whose lead does not answer or cannot be reached. Nothing is ended or released.
func (g *Gateway) pauseUnheardLead(path string, run model.CrunchRun, pause model.CrunchPause, note string, began time.Time, out *model.CrunchDriven) error {
	seen := crunchLeadSeen(run)
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		// A command of the lead since the drive read the record is an answer.
		// So is a wait it has begun since.
		if !crunchLeadSeen(*r).Equal(seen) || pause == model.CrunchPauseLeadSilent && !r.LeadSilent(began, crunchLeadPatience) || !r.PauseFor(pause, note) {
			return errCrunchUnchanged
		}
		return nil
	})
	switch {
	case err == nil:
		what := "does not answer"
		if pause == model.CrunchPauseLeadUnreached {
			what = "cannot be reached"
		}
		out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s is paused: its lead %s.", run.IssueRef, what))
	case errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun):
		return nil
	}
	return err
}

// nudgeCrunchLead tells an idle lead that there is something to do, when the plan changed or enough time passed. Messages that
// have failed for 30 minutes pause a running run, and mark a stopping one's lead as unheard. What only the lead can move on is
// told of at once: a close to accept, an Issue reopened or left without a worktree, a pull request to mend, an agent that shows
// no progress and one whose terminal is gone, which gone names. Other work under way only after nothing changed for a while.
func (g *Gateway) nudgeCrunchLead(ctx context.Context, workspace, path string, run model.CrunchRun, plan model.CrunchPlan, began time.Time, out *model.CrunchDriven, gone ...string) error {
	now := g.now().UTC().Truncate(time.Second)
	seen := crunchLeadSeen(run)
	if !crunchAged(now, seen, crunchLeadQuiet) {
		return nil
	}
	working, changed, reported := false, seen, false
	var idle []string
	for _, t := range run.Issues {
		for _, at := range []*time.Time{t.StartedAt, t.EndedAt} {
			if at != nil && at.After(changed) {
				changed = *at
			}
		}
		if t.Owed != "" {
			idle = append(idle, t.UID)
		}
		// A refused close is told of once, and a later one is news again.
		refusal := ""
		if t.Reopened != "" && !t.RefusalTold && t.RefusedAt != nil {
			refusal = t.UID + "@" + t.RefusedAt.UTC().Format(time.RFC3339Nano)
		}
		if (t.Stage == model.CrunchAside || t.Stage == model.CrunchPrepared || t.Stage == model.CrunchMerging) && refusal != "" {
			idle = append(idle, refusal)
		}
		reported = reported || run.Work(&t) == model.CrunchReported || t.AwaitsPR()
		if t.Stage != model.CrunchWorking && t.Stage != model.CrunchClaiming {
			continue
		}
		working = true
		started := t.StartSign == nil || crunchAged(now, *t.StartSign, model.TeamPendingMaxAge)
		if t.Stage == model.CrunchWorking && started {
			switch {
			case refusal != "":
				idle = append(idle, refusal)
			case t.Worktree == "":
				idle = append(idle, t.UID)
			}
		}
	}
	// A question asked in the chat stays there until something changes: nothing closes it, and it is not asked again. It
	// is in the chat once the turn it was printed in ended normally.
	asks := len(plan.Ask)
	if !run.Program().Abilities().Has(program.AsksQuestions) && run.Asking != nil && run.Asking.Posed &&
		!slices.ContainsFunc(plan.Ask, func(id string) bool { return !slices.Contains(run.Asking.IDs, id) }) {
		asks = 0
	}
	// With everything done, only the lead's `next` ends the run.
	actionable := run.State == model.CrunchRunning && (plan.Done || len(plan.Prepare)+len(plan.Start)+asks+len(plan.Close)+len(plan.Check)+len(plan.Mend) > 0)
	if !actionable && len(idle)+len(plan.Stuck)+len(gone) == 0 && !(working && crunchAged(now, changed, crunchNudgeAgain)) {
		// With nothing to say, an earlier failed message is not being retried.
		if run.UnsentSince == nil {
			return nil
		}
		_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
			r.UnsentSince, r.UnsentWhy = nil, ""
			return nil
		})
		if errors.Is(err, ErrNoCrunchRun) {
			return nil
		}
		return err
	}
	key := plan.Key() + " " + string(run.State) + " " + strings.Join(idle, " ")
	if len(gone) > 0 {
		key += " gone " + strings.Join(gone, " ")
	}
	var before string
	var beforeAt *time.Time
	// The nudge is recorded before it is sent, so two drives at once send one.
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		// A lead that moved meanwhile is told at its new address by the next drive.
		if r.State != run.State || r.LeadAddress != run.LeadAddress || r.Nudged == key && r.NudgedAt != nil && !crunchAged(now, *r.NudgedAt, crunchNudgeAgain) {
			return errCrunchUnchanged
		}
		before, beforeAt = r.Nudged, r.NudgedAt
		r.Nudged, r.NudgedAt = key, &now
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	if err != nil {
		return err
	}
	// A lead that only waits for agents of their own that are at work has nothing to answer: a reminder that nothing changed
	// does not start the count of its silence. An agent that reported or whose terminal is gone waits for the lead.
	waits := run.Flags.FullAgents && !actionable && !reported && len(idle)+len(plan.Stuck)+len(gone) == 0
	var sent model.AgentMessageSent
	if run.LeadAddress == "" {
		err = errors.New("the lead has no address to be told at: close its terminal")
	} else {
		sent, err = g.tellCrunchLead(ctx, workspace, run, crunchWorkWaits(run))
	}
	// Without an error a message is with the lead, this one or an earlier one it has not cleared: its silence is counted from here.
	unreached := ""
	noted, noteErr := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		// A command of the lead meanwhile settles both counts.
		if !crunchLeadSeen(*r).Equal(seen) {
			return errCrunchUnchanged
		}
		if err == nil {
			// A stopping run's lead that a message reaches again is out of reach no more.
			if r.UnsentSince != nil {
				r.UnsentSince, r.UnsentWhy, r.Unheard = nil, "", ""
			}
			if !waits && !r.LeadExcused(now) && (r.ToldAt == nil || r.ToldAt.After(now)) {
				r.ToldAt = &now
			}
			return nil
		}
		if r.UnsentSince == nil || r.UnsentSince.After(now) {
			r.UnsentSince = &now
		}
		r.UnsentWhy = model.Reason(err)
		if began.Sub(*r.UnsentSince) >= crunchLeadPatience {
			unreached = "No message could be delivered to it for 30 minutes: " + oneLine(r.UnsentWhy) + "."
			if r.State == model.CrunchStopping {
				r.Unheard = unreached
			}
		}
		return nil
	})
	switch {
	case errors.Is(noteErr, errCrunchUnchanged) || errors.Is(noteErr, ErrNoCrunchRun):
	case noteErr != nil:
		return errors.Join(err, noteErr)
	case unreached != "" && noted.State == model.CrunchRunning:
		return g.pauseUnheardLead(path, noted, model.CrunchPauseLeadUnreached, unreached, began, out)
	}
	if err == nil && sent.Held == "" {
		return nil
	}
	// A message still unread is not replaced; a later drive tries again.
	_, undoErr := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		if r.NudgedAt == nil || !r.NudgedAt.Equal(now) {
			return errCrunchUnchanged
		}
		r.Nudged, r.NudgedAt = before, beforeAt
		return nil
	})
	if errors.Is(undoErr, errCrunchUnchanged) || errors.Is(undoErr, ErrNoCrunchRun) {
		undoErr = nil
	}
	return errors.Join(err, undoErr)
}

// letGoWorked ends the run's part in every Issue being worked, which nobody will go on with.
func (g *Gateway) letGoWorked(ctx context.Context, run model.CrunchRun, reason string) error {
	for _, t := range run.Issues {
		if t.Stage == model.CrunchClaiming || t.Stage == model.CrunchWorking {
			if err := g.letGoCrunch(ctx, run.IssueUID, t.UID, reason, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// crunchWorked says whether something was done on the Issue that its worktree holds. What git cannot tell counts as done: a claim
// is never released on a guess.
func crunchWorked(ctx context.Context, t model.CrunchIssue) bool {
	if t.Worktree == "" {
		return false
	}
	untouched, err := crunchUntouched(ctx, t.Worktree, t.Branch, cmp.Or(t.StartCommit, t.Base))
	return err != nil || !untouched
}

// letGoCrunch ends the run's part in the Issue uid of the run. An Issue with work in it, and one whose question nobody answered
// (question is its text), is handed to the person with where the work is; any other is released. Kata is written first, so that a
// call that fails is repeated by the next drive.
func (g *Gateway) letGoCrunch(ctx context.Context, runUID, uid, reason, question string) error {
	path, err := g.crunchRunsPath()
	if err != nil {
		return err
	}
	run, found, err := findCrunchRun(path, runUID)
	if err != nil || !found {
		return err
	}
	entry := run.Issue(uid)
	if entry == nil || entry.Stage.Ended() {
		return nil
	}
	t := *entry
	held := t.Stage.Held()

	var state CrunchIssueState
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) (err error) {
		state, err = c.ReadCrunchIssue(ctx, uid)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			state = CrunchIssueState{Status: "closed"}
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	// A close is judged before the run lets go. A refused one leaves the Issue open and being worked, to be let go like any other.
	if held && crunchClosedDone(state) {
		judged, _, err := g.judgeClosed(ctx, run, t, state)
		if err != nil {
			return err
		}
		if after := judged.Issue(uid); after == nil || after.Stage.Ended() {
			return nil
		}
		return g.letGoCrunch(ctx, runUID, uid, reason, question)
	}
	// An Issue the run does not hold and somebody owns is theirs: nothing on it changes. So is one another session claims.
	foreign := crunchForeign(run, t, state, g.now())
	ours := state.Status == "open" && (state.Owner == "" || held && !foreign)
	if held && foreign && state.Status == "open" {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			return restoreCrunchVerify(ctx, c, run.Actor, t)
		}); err != nil {
			return err
		}
	}
	worked := held && crunchWorked(ctx, t)

	var left string
	if held {
		if left, err = g.crunchAgentLeft(ctx, run, t); err != nil {
			return err
		}
		// What an agent may still commit is handed over, never released.
		worked = worked || left != ""
	}

	var message string
	switch {
	case t.AwaitsPR() && question == "" && worked:
		message = fmt.Sprintf("The Crunch run stopped before it opened the pull request of the finished commit %s: %s.", t.Commit, reason)
	case question != "":
		message = "The Crunch run's question was not answered: " + oneLine(question)
	case worked:
		message = "The Crunch run left this unfinished: " + reason + "."
	}
	if message != "" && t.Branch != "" {
		message += fmt.Sprintf(" Branch %s in %s.", t.Branch, t.Worktree)
	}
	if message != "" && left != "" {
		message += " " + left
	}

	if ours {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			if held {
				if err := restoreCrunchVerify(ctx, c, run.Actor, t); err != nil {
					return err
				}
			}
			switch {
			case message != "":
				return c.HandOverCrunchIssue(ctx, uid, run.Claimant(), message)
			case held:
				return c.ReleaseCrunchIssue(ctx, uid, run.Claimant())
			}
			return nil
		}); err != nil {
			return err
		}
	}

	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		switch current := r.Issue(uid); {
		case current == nil || current.Stage.Ended():
			return errCrunchUnchanged
		case state.Status != "open" && current.Stage.Held():
			if err := r.Close(uid, "", crunchOwes(*r, *current, state, now), now); err != nil {
				return err
			}
			r.SawClose(uid, state.ClosedAt)
			return nil
		case foreign && current.Stage.Held():
			return r.Pass(uid, now)
		case worked && question == "":
			return r.HandOver(uid, reason, "", false, now)
		}
		return r.Release(uid, reason, now)
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// crunchGivenUp says a question was put to the person as often as it will be.
func crunchGivenUp(q model.CrunchQuestion) bool {
	return q.State == model.CrunchUnanswered || q.State == model.CrunchWaiting && q.Asked >= 2
}

// letGoUnanswered skips the Issues of the questions nobody answered and those held for them, then lets go of what is still set
// aside, which nobody will continue once the run is over.
func (g *Gateway) letGoUnanswered(ctx context.Context, path, uid string) error {
	const unanswered = "its question was not answered"
	run, found, err := findCrunchRun(path, uid)
	if err != nil || !found {
		return err
	}
	for _, q := range run.Questions {
		if !crunchGivenUp(q) {
			continue
		}
		// A question asked before its Issue was prepared has no entry to end yet.
		if run.Issue(q.IssueUID) == nil {
			if run, err = UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
				if r.Issue(q.IssueUID) != nil {
					return nil
				}
				return r.Prepare(q.IssueUID, q.IssueRef, "", nil, nil)
			}); err != nil {
				return err
			}
		}
		// Work that waits for its merge is parked on its pull request at the end, not skipped.
		if t := run.Issue(q.IssueUID); t != nil && t.Stage == model.CrunchMerging {
			continue
		}
		if err := g.letGoCrunch(ctx, uid, q.IssueUID, unanswered, q.Text); err != nil {
			return err
		}
		for _, t := range run.Issues {
			if t.UID == q.IssueUID || t.Stage.Ended() || t.Stage == model.CrunchMerging || !slices.Contains(t.HeldFor, q.ID) {
				continue
			}
			if err := g.letGoCrunch(ctx, uid, t.UID, unanswered, ""); err != nil {
				return err
			}
		}
	}
	if run, found, err = findCrunchRun(path, uid); err != nil || !found {
		return err
	}
	for _, t := range run.Issues {
		if t.Stage != model.CrunchAside {
			continue
		}
		if err := g.letGoCrunch(ctx, uid, t.UID, "the run ended before it was continued", ""); err != nil {
			return err
		}
	}
	return nil
}

// crunchSame says whether two readings of a run agree on everything an end is decided by.
func crunchSame(a, b model.CrunchRun) bool {
	text := func(r model.CrunchRun) string {
		r.LeadSeen, r.Nudged, r.NudgedAt, r.EndingAt, r.Published, r.ToldAt = nil, "", nil, nil, nil, nil
		r.UnsentSince, r.UnsentWhy, r.Unheard, r.DroveAt = nil, "", "", nil
		raw, err := json.Marshal(r)
		if err != nil {
			return ""
		}
		return string(raw)
	}
	return text(a) == text(b)
}

// crunchEnd says who asks for a run's end.
type crunchEnd struct {
	// withoutLead says that the lead will accept no close: it is gone, or silent with nothing being worked.
	withoutLead bool
	// heard is when the lead had last used crunch-lead when it was judged silent: a command since keeps the run.
	heard *time.Time
	// silent is as of when it was judged silent rather than out of reach, zero if it was not: a wait it has begun since keeps
	// the run too.
	silent time.Time
	// kept is the silence or failed message a stopping run had recorded, which a wait begun since may take back.
	kept string
	// holdUntold keeps the run while its lead has not been told to stop a subagent. The lead's own `next` tells it as it ends.
	holdUntold bool
}

// endCrunch writes the summary, closes the run's Issue and removes the record, once however many call it. ended is true for the
// one call that did; a run that is paused, has an Issue still being worked or something left to do, or is already being ended, is
// left as it is. So is one with a close its lead has not accepted, unless how says it never will.
func (g *Gateway) endCrunch(ctx context.Context, uid string, how crunchEnd) (summary string, ended bool, err error) {
	run, err := g.settleCrunch(ctx, uid)
	if errors.Is(err, ErrNoCrunchRun) {
		return "", false, nil
	}
	if err == nil {
		run, err = g.judgeClosedAgain(ctx, run)
	}
	// A close that changed while it was judged is judged by a later call, so this one does not end the run.
	if errors.Is(err, errCrunchUnchanged) {
		return "", false, nil
	}
	if err != nil || crunchBusy(run) {
		return "", false, err
	}
	if run.State == model.CrunchPaused || !how.withoutLead && len(run.Unaccepted()) > 0 || how.holdUntold && crunchUntold(run) {
		return "", false, nil
	}
	// The Issues are read again here, so that one that turned up since the caller's plan keeps the run going.
	if run.State == model.CrunchRunning {
		issues, err := g.crunchIssues(ctx, run)
		if err != nil || !model.PlanCrunch(run, issues).NoWork() {
			return "", false, err
		}
	}
	path, err := g.crunchRunsPath()
	if err != nil {
		return "", false, err
	}
	planned := run
	now := g.now().UTC().Truncate(time.Second)
	// The end is claimed in the record: a claim that is old was left by a caller that died.
	run, err = UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
		if r.EndingAt != nil && !crunchAged(now, *r.EndingAt, model.TeamPendingMaxAge) || !crunchSame(*r, planned) || crunchBusy(*r) ||
			crunchMergeUnderWay(*r, now) || how.heard != nil && !crunchLeadSeen(*r).Equal(*how.heard) ||
			!how.silent.IsZero() && !r.LeadSilent(how.silent, crunchLeadPatience) ||
			how.kept != "" && r.Unheard != how.kept {
			return errCrunchUnchanged
		}
		// No start begins while the claim is fresh.
		r.EndingAt = &now
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	// A request that cannot be cleared is not worth a run that never ends.
	_ = g.crunchAttention(ctx, path, uid, true)
	if summary, err = g.writeCrunchEnd(ctx, path, run); err != nil {
		_, releaseErr := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
			r.EndingAt = nil
			return nil
		})
		return "", false, errors.Join(err, releaseErr)
	}
	_, ended, err = RemoveCrunchRun(path, uid)
	return summary, ended, err
}

func (g *Gateway) writeCrunchEnd(ctx context.Context, path string, run model.CrunchRun) (string, error) {
	// The claim on the end runs out after model.TeamPendingMaxAge: GitHub gets half of that for everything asked of it here.
	ctx = withNetUntil(ctx, time.Now().Add(model.TeamPendingMaxAge/2))
	if err := g.parkCrunchPRs(ctx, path, run); err != nil {
		return "", err
	}
	if err := g.letGoUnanswered(ctx, path, run.IssueUID); err != nil {
		return "", err
	}
	run, found, err := findCrunchRun(path, run.IssueUID)
	if err != nil || !found {
		return "", err
	}
	issues, err := g.crunchIssues(ctx, run)
	if err != nil {
		return "", err
	}
	var closedUnstarted []model.CrunchIssue
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		// An Issue the lead was told to prepare may have been closed without ever getting an entry.
		closedUnstarted = nil
		for _, o := range run.Offered {
			// Listed is only what the person or the run closed, not another session's work.
			if run.Issue(o.UID) != nil || slices.ContainsFunc(issues, func(issue model.CrunchCandidate) bool { return issue.UID == o.UID }) {
				continue
			}
			shown, err := c.crunchShow(ctx, o.UID)
			if _, gone := errors.AsType[errNoSuchIssue](err); gone {
				continue
			}
			if err != nil {
				return err
			}
			if shown.Issue.Status == "open" {
				continue
			}
			closer, err := c.crunchCloser(ctx, o.UID)
			if err != nil {
				return err
			}
			claim := CrunchIssueState{Owner: derefString(shown.Issue.Owner)}
			claim.claimMarks(shown.Issue.Metadata)
			claim.ClosedBy = closer
			if asked := (model.CrunchIssue{Ref: o.Ref}); !crunchOthersClose(run, asked, claim, g.now()) {
				closedUnstarted = append(closedUnstarted, model.CrunchIssue{UID: o.UID, Ref: o.Ref, Title: o.Title, Stage: model.CrunchClosed})
			}
		}
		return c.handBackReopened(ctx, &run, func(t model.CrunchIssue) string { return g.crunchAgentNamed(ctx, run, t) }, g.now())
	}); err != nil {
		return "", err
	}
	plan := model.PlanCrunch(run, issues)
	run.Issues = append(run.Issues, closedUnstarted...)
	// Looked up now: the person may have fetched a branch since it was finished.
	// Git that hangs must not hold the end for long; a branch it did not answer for goes without its command.
	look, cancel := context.WithTimeout(ctx, crunchGitTimeout)
	defer cancel()
	for i, t := range run.Issues {
		if t.Commit != "" && (t.Stage == model.CrunchClosed || t.Stage == model.CrunchHanded && t.Finished) {
			run.Issues[i].Fetch = crunchFetch(look, t, t.Commit)
		}
	}
	summary := model.CrunchSummary(run, plan)
	why := "The Crunch run ended with no Issue left that it can work on."
	if run.Stopped {
		why = "The Crunch run was stopped, and what was being worked is finished."
	}
	err = g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, run.IssueUID)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			return nil
		}
		if err != nil {
			return err
		}
		if err := c.patchCrunch(ctx, run.IssueUID, run.Actor, map[string]any{crunchRunKey: crunchProgress(run, crunchEndedState)}); err != nil {
			return err
		}
		// Closed by hand, or by a caller that died before it removed the record: nothing more is written.
		if shown.Issue.Status != "open" {
			return err
		}
		// The same words make no second comment, so an end that is repeated writes one and a later end writes its own.
		if _, err := c.CommentCrunch(ctx, run.IssueUID, run.IssueUID, run.Actor, summary); err != nil {
			return err
		}
		return c.CloseCrunchIssue(ctx, run.IssueUID, run.Actor, []model.CloseEvidence{{Kind: model.EvidenceExternal, Value: why}})
	})
	return summary, err
}

// handBackReopened hands to the person each Issue the run lists as closed and that is open again, so that the summary does not call
// it closed and no claim of the run stays on it. An Issue another actor took is left as it is.
func (c *Client) handBackReopened(ctx context.Context, run *model.CrunchRun, agentLeft func(model.CrunchIssue) string, now time.Time) error {
	// Only those in the list of open Issues are read: the end has read each closed one already, and has to fit its time.
	var open map[string]bool
	if slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return t.Stage == model.CrunchClosed }) {
		var err error
		if open, err = c.openCrunchUIDs(ctx, run.ProjectID); err != nil {
			return err
		}
	}
	for i := 0; i < len(run.Issues); i++ {
		t := &run.Issues[i]
		if t.Stage != model.CrunchClosed || !open[t.UID] {
			continue
		}
		shown, err := c.crunchShow(ctx, t.UID)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			continue
		}
		if err != nil {
			return err
		}
		if shown.Issue.Status != "open" {
			continue
		}
		// One the run never started is not its to hand over.
		if t.StartedAt == nil {
			run.Issues = slices.Delete(run.Issues, i, i+1)
			i--
			continue
		}
		state := CrunchIssueState{Owner: derefString(shown.Issue.Owner)}
		state.claimMarks(shown.Issue.Metadata)
		reason := "It was reopened after the run closed it."
		if t.Branch != "" {
			reason = fmt.Sprintf("It was reopened after the run closed it; its work is on the branch %s.", t.Branch) + crunchOnlyIn(ctx, *t, t.Commit)
		}
		reason += agentLeft(*t)
		// The run let its claim go with the close, so one under no name is the person's.
		if crunchTheirs(*run, *t, state, now) {
			passed := "it was reopened, and somebody else has it"
			if t.Branch != "" {
				passed += "; the run's work is on the branch " + t.Branch
			}
			t.Stage, t.Reason, t.Finished, t.Owed = model.CrunchPassed, passed, false, ""
			continue
		}
		if err := c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), reason); err != nil {
			return err
		}
		t.Stage, t.Reason, t.Finished, t.Owed = model.CrunchHanded, reason, false, ""
	}
	return nil
}
