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

	gen "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	// crunchLeadQuiet is how long the lead has to have been away from `crunch-lead` before it is nudged.
	crunchLeadQuiet = 2 * time.Minute
	// crunchUnreadPatience is how long a lead may leave the nudges about an ended Issue unanswered before the run ends without it.
	crunchUnreadPatience = 30 * time.Minute
	// crunchNudgeAgain is how long an idle lead is left before it is told of the same plan again.
	crunchNudgeAgain = 10 * time.Minute
	// crunchSummaryHead begins the summary comment, by which a second end finds that it is written.
	crunchSummaryHead = "Crunch run ended."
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
	alive := agentAlive(entries, exited, run.LeadBlock)
	if !alive && run.State == model.CrunchRunning {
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

	// without says that the run ends although its lead has not seen the end of every Issue.
	end, without := false, false
	switch run.State {
	case model.CrunchStopping:
		if !alive {
			if err := g.letGoWorked(ctx, run, "the run was stopped and its lead is gone"); err != nil {
				return g.crunchOutage(ctx, path, uid, err, out)
			}
		}
		// A lead still there finishes what is being worked, and reads how each Issue ended.
		if alive && (crunchBusy(run) || len(run.Unread()) > 0 && !crunchUnreadGivenUp(run, g.now())) {
			return g.nudgeCrunchLead(ctx, workspace, path, run, model.CrunchPlan{})
		}
		end, without = true, !alive || crunchUnreadGivenUp(run, g.now())
	case model.CrunchRunning:
		issues, err := g.crunchIssues(ctx, run)
		if err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
		plan := model.PlanCrunch(run, issues)
		givenUp := len(plan.Unread) > 0 && crunchUnreadGivenUp(run, g.now())
		if !plan.NoWork() || alive && len(plan.Unread) > 0 && !givenUp {
			return g.nudgeCrunchLead(ctx, workspace, path, run, plan)
		}
		without = !alive || givenUp
		// A lead just at work may be between two steps, such as closing an Issue and creating the ones it is split into.
		end = without || crunchAged(g.now(), crunchLeadSeen(run), crunchLeadQuiet)
	}
	if !end {
		return nil
	}
	_, ended, err := g.endCrunch(ctx, uid, without)
	if err != nil {
		return g.crunchOutage(ctx, path, uid, err, out)
	}
	if ended {
		out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s has ended.", run.IssueRef))
	}
	return nil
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

// crunchUnreadGivenUp says that the lead was told of an ended Issue and has not used `crunch-lead` since, for too long.
func crunchUnreadGivenUp(run model.CrunchRun, now time.Time) bool {
	return run.UnreadNudged != nil && run.UnreadNudged.After(crunchLeadSeen(run)) && crunchAged(now, *run.UnreadNudged, crunchUnreadPatience)
}

// nudgeCrunchLead tells an idle lead that there is something to do, when the plan changed or enough time passed. An Issue that
// only the lead can move on, one reopened or left without a worktree, is told of at once; work under way only after nothing
// changed for a while.
func (g *Gateway) nudgeCrunchLead(ctx context.Context, workspace, path string, run model.CrunchRun, plan model.CrunchPlan) error {
	if run.LeadAddress == "" {
		return nil
	}
	now := g.now().UTC().Truncate(time.Second)
	seen := crunchLeadSeen(run)
	if !crunchAged(now, seen, crunchLeadQuiet) {
		return nil
	}
	working, changed := false, seen
	var stuck []string
	for _, t := range run.Issues {
		for _, at := range []*time.Time{t.StartedAt, t.EndedAt} {
			if at != nil && at.After(changed) {
				changed = *at
			}
		}
		if t.Unread() {
			stuck = append(stuck, t.UID)
		}
		// A refused close is told of once, and a later one is news again.
		refusal := ""
		if t.Reopened != "" && !t.RefusalTold && t.RefusedAt != nil {
			refusal = t.UID + "@" + t.RefusedAt.UTC().Format(time.RFC3339Nano)
		}
		if t.Stage == model.CrunchAside && refusal != "" {
			stuck = append(stuck, refusal)
		}
		if t.Stage != model.CrunchWorking && t.Stage != model.CrunchClaiming {
			continue
		}
		working = true
		started := t.StartSign == nil || crunchAged(now, *t.StartSign, model.TeamPendingMaxAge)
		if t.Stage == model.CrunchWorking && started {
			switch {
			case refusal != "":
				stuck = append(stuck, refusal)
			case t.Worktree == "":
				stuck = append(stuck, t.UID)
			}
		}
	}
	// The wait for an answer about ended Issues is counted from the first nudge since the lead was last there.
	if len(run.Unread()) > 0 && (run.UnreadNudged == nil || !run.UnreadNudged.After(seen)) {
		if _, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
			r.UnreadNudged = &now
			return nil
		}); err != nil && !errors.Is(err, ErrNoCrunchRun) {
			return err
		}
	}
	actionable := run.State == model.CrunchRunning && len(plan.Prepare)+len(plan.Start)+len(plan.Ask)+len(plan.Close)+len(plan.Check) > 0
	if !actionable && len(stuck) == 0 && !(working && crunchAged(now, changed, crunchNudgeAgain)) {
		return nil
	}
	key := plan.Key() + " " + string(run.State) + " " + strings.Join(stuck, " ")
	var before string
	var beforeAt *time.Time
	// The nudge is recorded before it is sent, so two drives at once send one.
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		if r.State != run.State || r.Nudged == key && r.NudgedAt != nil && !crunchAged(now, *r.NudgedAt, crunchNudgeAgain) {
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
	sent, err := g.tellCrunchLead(ctx, workspace, run, fmt.Sprintf("Crunch on %s has work waiting for you. Run `tern-kata crunch-lead next`.", run.IssueRef))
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
		judged, err := g.judgeClosed(ctx, run, t, state)
		if err != nil {
			return err
		}
		if after := judged.Issue(uid); after == nil || after.Stage.Ended() {
			return nil
		}
		return g.letGoCrunch(ctx, runUID, uid, reason, question)
	}
	// An Issue the run does not hold and somebody owns is theirs: nothing on it changes. So is one another session claims.
	foreign := crunchForeign(run, t, state)
	ours := state.Status == "open" && (state.Owner == "" || held && !foreign)
	if held && foreign && state.Status == "open" {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			return restoreCrunchVerify(ctx, c, run.Actor, t)
		}); err != nil {
			return err
		}
	}
	worked := held && crunchWorked(ctx, t)

	var message string
	switch {
	case question != "":
		message = "The Crunch run's question was not answered: " + oneLine(question)
	case worked:
		message = "The Crunch run left this unfinished: " + reason + "."
	}
	if message != "" && t.Branch != "" {
		message += fmt.Sprintf(" Branch %s in %s.", t.Branch, t.Worktree)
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
			return r.Close(uid, "", now)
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
		if err := g.letGoCrunch(ctx, uid, q.IssueUID, unanswered, q.Text); err != nil {
			return err
		}
		for _, t := range run.Issues {
			if t.UID == q.IssueUID || t.Stage.Ended() || !slices.Contains(t.HeldFor, q.ID) {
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
		r.LeadSeen, r.Nudged, r.NudgedAt, r.EndingAt, r.Published, r.UnreadNudged = nil, "", nil, nil, nil, nil
		raw, err := json.Marshal(r)
		if err != nil {
			return ""
		}
		return string(raw)
	}
	return text(a) == text(b)
}

// endCrunch writes the summary, closes the run's Issue and removes the record, once however many call it. ended is true for the
// one call that did; a run that is paused, has an Issue still being worked or something left to do, or is already being ended, is
// left as it is. So is one whose lead has not seen how every Issue ended, unless withoutLead says it never will.
func (g *Gateway) endCrunch(ctx context.Context, uid string, withoutLead bool) (summary string, ended bool, err error) {
	run, err := g.settleCrunch(ctx, uid)
	if errors.Is(err, ErrNoCrunchRun) {
		return "", false, nil
	}
	if err != nil || crunchBusy(run) {
		return "", false, err
	}
	if run.State == model.CrunchPaused || !withoutLead && len(run.Unread()) > 0 {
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
		if r.EndingAt != nil && !crunchAged(now, *r.EndingAt, model.TeamPendingMaxAge) || !crunchSame(*r, planned) {
			return errCrunchUnchanged
		}
		// Nothing starts from here on.
		r.EndingAt, r.State = &now, model.CrunchStopping
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if summary, err = g.writeCrunchEnd(ctx, path, run); err != nil {
		_, releaseErr := UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
			r.EndingAt = nil
			// A run that was not stopping can still be paused, resumed and take new Issues.
			if planned.State == model.CrunchRunning && !r.Stopped {
				r.State = planned.State
			}
			return nil
		})
		return "", false, errors.Join(err, releaseErr)
	}
	_, ended, err = RemoveCrunchRun(path, uid)
	return summary, ended, err
}

func (g *Gateway) writeCrunchEnd(ctx context.Context, path string, run model.CrunchRun) (string, error) {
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
			if shown.Issue.Status != "open" {
				closedUnstarted = append(closedUnstarted, model.CrunchIssue{UID: o.UID, Ref: o.Ref, Title: o.Title, Stage: model.CrunchClosed, LeadTold: true})
			}
		}
		return c.handBackReopened(ctx, &run)
	}); err != nil {
		return "", err
	}
	plan := model.PlanCrunch(run, issues)
	run.Issues = append(run.Issues, closedUnstarted...)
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
		if !slices.ContainsFunc(shown.Comments, func(comment gen.CommentOut) bool {
			return commentTeammate(comment) == crunchTeammate && strings.HasPrefix(comment.Body, crunchSummaryHead)
		}) {
			if _, err := c.CommentCrunch(ctx, run.IssueUID, run.IssueUID, run.Actor, summary); err != nil {
				return err
			}
		}
		return c.CloseCrunchIssue(ctx, run.IssueUID, run.Actor, []model.CloseEvidence{{Kind: model.EvidenceExternal, Value: why}})
	})
	return summary, err
}

// handBackReopened hands to the person each Issue the run lists as closed and that is open again, so that the summary does not call
// it closed and no claim of the run stays on it. An Issue another actor took is left as it is.
func (c *Client) handBackReopened(ctx context.Context, run *model.CrunchRun) error {
	for i := 0; i < len(run.Issues); i++ {
		t := &run.Issues[i]
		if t.Stage != model.CrunchClosed {
			continue
		}
		// One request each: a long run has many, and the end has to fit its time.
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
		state.Teammate, _ = shown.Issue.Metadata[teammateKey].(string)
		reason := "It was reopened after the run closed it."
		if t.Branch != "" {
			reason = fmt.Sprintf("It was reopened after the run closed it; its work is on the branch %s.", t.Branch)
		}
		if !crunchForeign(*run, *t, state) {
			if err := c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), reason); err != nil {
				return err
			}
		}
		t.Stage, t.Reason, t.Finished = model.CrunchHanded, reason, false
	}
	return nil
}
