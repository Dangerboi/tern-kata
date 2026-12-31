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

	gen "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	// crunchLeadQuiet is how long the lead has to have been away from `crunch-lead` before it is nudged.
	crunchLeadQuiet = 2 * time.Minute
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
	if run.LeadBlock == "" {
		since := run.StartedAt
		if run.LeadSeen != nil {
			since = *run.LeadSeen
		}
		if g.now().Sub(since) < model.TeamPendingMaxAge {
			return nil // a start is under way
		}
		// A start that died after starting the lead but before recording its block left the lead's entry.
		if i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.IssueUID == uid && !slices.Contains(exited, e.Block) }); i >= 0 {
			e := entries[i]
			if run, err = UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
				if r.LeadBlock == "" {
					r.LeadBlock, r.LeadAddress, r.LeadTeammate = e.Block, e.Address, e.Teammate+"-"+e.Block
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
			return nil
		})
		switch {
		case err == nil:
			run = saved
			out.Lines = append(out.Lines, fmt.Sprintf("Crunch on %s is paused: its lead is gone.", run.IssueRef))
			g.publishCrunchState(ctx, run)
		case !errors.Is(err, errCrunchUnchanged):
			return err
		}
	}

	run, err = g.settleCrunch(ctx, uid)
	if errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	if err != nil {
		return g.crunchOutage(ctx, path, uid, err, out)
	}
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
	if !closedByHand {
		if err := g.crunchAttention(ctx, path, uid, false); err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
	}

	if alive && !closedByHand && run.State != model.CrunchPaused {
		if run, err = g.lookAtCrunch(ctx, path, run); err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
	}

	end := closedByHand
	switch {
	case closedByHand:
		if err := g.letGoWorked(ctx, crunchIdle(run, entries, exited), "the run's Issue was closed"); err != nil {
			return g.crunchOutage(ctx, path, uid, err, out)
		}
	case run.State == model.CrunchStopping:
		if !alive {
			// An agent of its own goes on without the lead, so the run waits for it.
			if err := g.letGoWorked(ctx, crunchIdle(run, entries, exited), "the run was stopped and its lead is gone"); err != nil {
				return g.crunchOutage(ctx, path, uid, err, out)
			}
		}
		// A lead still there finishes what is being worked.
		end = !alive || !crunchBusy(run)
		// A stuck agent would keep the run from ending, so its lead hears of it while stopping too.
		if !end {
			stuck, gone := model.PlanCrunch(run, nil).Stuck, crunchAgentsGone(run, entries, exited)
			if len(stuck)+len(gone) > 0 {
				return g.nudgeCrunchLead(ctx, workspace, path, run, model.CrunchPlan{Stuck: stuck}, gone...)
			}
		}
	case run.State == model.CrunchRunning:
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
		plan := model.PlanCrunch(run, issues)
		if !plan.Done {
			return g.nudgeCrunchLead(ctx, workspace, path, run, plan, crunchAgentsGone(run, entries, exited)...)
		}
		end = true
	}
	if !end {
		return nil
	}
	_, ended, err := g.endCrunch(ctx, uid)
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

// nudgeCrunchLead tells an idle lead that there is something to do, when the plan changed or enough time passed. A lead that only
// has to wait is left alone.
func (g *Gateway) nudgeCrunchLead(ctx context.Context, workspace, path string, run model.CrunchRun, plan model.CrunchPlan, gone ...string) error {
	if run.LeadAddress == "" || len(plan.Prepare)+len(plan.Start)+len(plan.Ask)+len(plan.Close)+len(plan.Mend)+len(plan.Stuck)+len(gone) == 0 {
		return nil
	}
	now := g.now().UTC().Truncate(time.Second)
	seen := run.StartedAt
	if run.LeadSeen != nil {
		seen = *run.LeadSeen
	}
	if now.Sub(seen) < crunchLeadQuiet {
		return nil
	}
	key := plan.Key()
	if len(gone) > 0 {
		key += " gone " + strings.Join(gone, " ")
	}
	var before string
	var beforeAt *time.Time
	// The nudge is recorded before it is sent, so two drives at once send one.
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		if r.State == model.CrunchPaused || r.Nudged == key && r.NudgedAt != nil && now.Sub(*r.NudgedAt) < crunchNudgeAgain {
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

	var state CrunchIssueState
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		var err error
		state, err = c.ReadCrunchIssue(ctx, uid)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			state = CrunchIssueState{Status: "closed"}
			return nil
		}
		if err != nil {
			return err
		}
		// Its agent closed it and no `finish` will look: a later run still has to know the commit it waits for.
		if state.Status != "open" && state.ClosedReason == string(model.ReasonDone) && t.Branch != "" {
			if i := slices.IndexFunc(state.Evidence, func(e model.CloseEvidence) bool { return e.Kind == model.EvidenceCommit }); i >= 0 {
				return c.MarkCrunchFinished(ctx, uid, run.Actor,
					CrunchMark{Commit: state.Evidence[i].Value, Branch: t.Branch, Checkout: t.Checkout, At: g.now(), Closed: true})
			}
		}
		if state.Status != "open" || state.Owner != "" && state.Owner != run.Actor {
			return nil
		}
		if held {
			if err := restoreCrunchVerify(ctx, c, run.Actor, t); err != nil {
				return err
			}
		}
		switch {
		case message != "":
			return c.HandOverCrunchIssue(ctx, uid, run.Actor, message)
		case held:
			return c.ReleaseCrunchIssue(ctx, uid, run.Actor)
		}
		return nil
	}); err != nil {
		return err
	}

	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		switch current := r.Issue(uid); {
		case current == nil || current.Stage.Ended():
			return errCrunchUnchanged
		case state.Status != "open" && current.Stage.Held():
			return r.Close(uid, "", now)
		case state.Owner != "" && state.Owner != r.Actor && current.Stage.Held():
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

// endCrunch writes the summary, closes the run's Issue and removes the record, once however many call it. ended is true for the
// one call that did; a run with an Issue still being worked, or already being ended, is left as it is.
func (g *Gateway) endCrunch(ctx context.Context, uid string) (summary string, ended bool, err error) {
	run, err := g.settleCrunch(ctx, uid)
	if errors.Is(err, ErrNoCrunchRun) {
		return "", false, nil
	}
	if err != nil || crunchBusy(run) {
		return "", false, err
	}
	path, err := g.crunchRunsPath()
	if err != nil {
		return "", false, err
	}
	now := g.now().UTC().Truncate(time.Second)
	// The end is claimed in the record: a claim that is old was left by a caller that died.
	run, err = UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
		if r.EndingAt != nil && now.Sub(*r.EndingAt) < model.TeamPendingMaxAge || crunchBusy(*r) || crunchMergeUnderWay(*r, now) {
			return errCrunchUnchanged
		}
		r.EndingAt = &now
		if r.State != model.CrunchStopping {
			return r.Stop()
		}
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
	summary := model.CrunchSummary(run, model.PlanCrunch(run, issues))
	err = g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		shown, err := c.crunchShow(ctx, run.IssueUID)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			return nil
		}
		// Closed by hand, or by a caller that died before it removed the record: nothing more is written.
		if err != nil || shown.Issue.Status != "open" {
			return err
		}
		if !slices.ContainsFunc(shown.Comments, func(comment gen.CommentOut) bool {
			return commentTeammate(comment) == crunchTeammate && strings.HasPrefix(comment.Body, crunchSummaryHead)
		}) {
			if _, err := c.CommentCrunch(ctx, run.IssueUID, run.Actor, summary); err != nil {
				return err
			}
		}
		return c.CloseCrunchIssue(ctx, run.IssueUID, run.Actor, []model.CloseEvidence{{Kind: model.EvidenceExternal,
			Value: "The Crunch run ended with no Issue left that it can work on."}})
	})
	return summary, err
}
