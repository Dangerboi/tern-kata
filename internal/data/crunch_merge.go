package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	// crunchLookEvery is how often a pull request is read from GitHub at most.
	crunchLookEvery = time.Minute
	// crunchGitHubPatience is how long `gh` may fail, call after call, before the run pauses. Failures further apart than that
	// are not one row: a machine that slept between them has not watched GitHub fail all that time.
	crunchGitHubPatience = 10 * time.Minute
)

// crunchGitHubError is a failure to reach GitHub, through `gh` or `git fetch`: nothing changes, and it counts towards the pause.
type crunchGitHubError struct{ err error }

func (e crunchGitHubError) Error() string { return e.err.Error() }
func (e crunchGitHubError) Unwrap() error { return e.err }

// mergeCrunch looks at the pull requests the run opened and merges at most one of those it may. A paused or stopping run merges
// nothing. It returns the record as saved; a failure of GitHub is recorded there and is no error.
func (g *Gateway) mergeCrunch(ctx context.Context, run model.CrunchRun) (model.CrunchRun, error) {
	if run.State != model.CrunchRunning {
		return run, nil
	}
	path, err := g.crunchRunsPath()
	if err != nil {
		return run, err
	}
	// Those the run may merge come first, then those the person merges, which are only watched.
	var uids []string
	for _, stage := range []model.CrunchStage{model.CrunchMerging, model.CrunchParked} {
		for _, t := range run.Issues {
			if t.Stage == stage && t.PR != nil {
				uids = append(uids, t.UID)
			}
		}
	}
	for _, uid := range uids {
		t, claimed, err := g.claimCrunchLook(path, run.IssueUID, uid)
		if err != nil {
			return run, err
		}
		if !claimed {
			continue
		}
		mergedNow, err := g.lookAtCrunchPR(ctx, path, run, t)
		if failed, ok := errors.AsType[crunchGitHubError](err); ok && ctx.Err() == nil {
			if err := g.crunchGitHubFailed(path, run.IssueUID, failed); err != nil {
				return run, err
			}
			break
		}
		if err != nil {
			return run, err
		}
		if err := g.crunchGitHubAnswered(path, run.IssueUID); err != nil {
			return run, err
		}
		// The others are behind now: they are read again by a later drive.
		if mergedNow {
			break
		}
	}
	saved, found, err := findCrunchRun(path, run.IssueUID)
	if err != nil || !found {
		return run, err
	}
	return saved, nil
}

// claimCrunchLook takes the Issue's next look at GitHub, so that of two drives one reads and at most once a minute.
func (g *Gateway) claimCrunchLook(path, runUID, uid string) (entry model.CrunchIssue, claimed bool, err error) {
	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		t := r.Issue(uid)
		if r.State != model.CrunchRunning || t == nil || t.PR == nil || t.Stage != model.CrunchMerging && t.Stage != model.CrunchParked {
			return errCrunchUnchanged
		}
		if t.PR.LookedAt != nil && now.Sub(*t.PR.LookedAt) < crunchLookEvery {
			return errCrunchUnchanged
		}
		t.PR.LookedAt = &now
		entry = *t
		pr := *t.PR
		entry.PR = &pr
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return entry, false, nil
	}
	return entry, err == nil, err
}

// lookAtCrunchPR reads the Issue's pull request once and does what that read allows. merged says that the run merged it just now.
func (g *Gateway) lookAtCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) (merged bool, err error) {
	pr, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	if err != nil {
		return false, crunchGitHubError{err}
	}
	switch {
	case pr.State == "MERGED":
		return false, g.finishMergedCrunchPR(ctx, path, run, t, pr.MergeCommit)
	case pr.State == "CLOSED":
		return false, g.handClosedCrunchPR(ctx, path, run, t)
	case t.Stage == model.CrunchParked:
		return false, nil
	}

	facts := model.CrunchPRFacts{
		State: pr.State, Draft: pr.Draft, Head: pr.Head, Base: pr.Base, Mergeable: pr.Mergeable,
		ReviewDecision: pr.ReviewDecision, ChangesRequested: pr.ChangesRequested,
		Pushed: t.PR.Head, DefaultBranch: run.BaseBranch, Known: t.PR.Checks,
		FixRounds: t.PR.FixRounds, Counted: len(t.PR.Failing) > 0,
	}
	if t.PR.PushedAt != nil {
		facts.SincePush = g.now().Sub(*t.PR.PushedAt)
	}
	for _, c := range pr.Checks {
		facts.Checks = append(facts.Checks, model.CrunchCheck{Name: c.Name, State: model.CrunchCheckState(c.State)})
	}
	facts.Files, err = g.ghPRFiles(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	switch {
	case errors.Is(err, errCrunchFilesIncomplete):
		facts.Skipped = true
	case err != nil:
		return false, crunchGitHubError{err}
	}
	if pr.Head == t.PR.Head && pr.Mergeable != "CONFLICTING" {
		if facts.BehindBy, err = g.ghBehindBy(ctx, run.Checkout, t.PR.Repo, pr.Base, pr.Head); err != nil {
			return false, crunchGitHubError{err}
		}
	}

	d := model.DecideCrunchMerge(facts)
	switch d.Action {
	case model.CrunchMergeNow:
		return g.mergeCrunchPR(ctx, path, run, t)
	case model.CrunchMergePark:
		return false, g.parkCrunchPR(ctx, path, run, t, d.Why, "")
	case model.CrunchMergeGiveUp:
		message := fmt.Sprintf("Its pull request still fails after one fix round, so it is yours: %s. %s", d.Why, t.PR.URL)
		return false, g.parkCrunchPR(ctx, path, run, t, d.Why, message)
	}
	return false, g.saveCrunchPR(path, run.IssueUID, t, func(saved *model.CrunchPR) {
		saved.Behind, saved.Conflict, saved.Moved, saved.Waits = false, false, false, ""
		if pr.Head == t.PR.Head {
			for _, c := range pr.Checks {
				if !slices.Contains(saved.Checks, c.Name) {
					saved.Checks = append(saved.Checks, c.Name)
				}
			}
		}
		switch d.Action {
		case model.CrunchMergeBehind:
			saved.Behind = true
		case model.CrunchMergeConflict:
			saved.Conflict = true
		case model.CrunchMergeMoved:
			saved.Moved = true
		case model.CrunchMergeFailing:
			if len(saved.Failing) == 0 {
				saved.FixRounds++
			}
			saved.Failing = d.Failed
			saved.Behind = facts.BehindBy > 0
		default:
			saved.Waits = d.Why
		}
	})
}

// saveCrunchPR changes the record of the pull request that was read, unless the Issue has left merging or the lead has pushed
// another head meanwhile: what was read is then about the old one.
func (g *Gateway) saveCrunchPR(path, runUID string, read model.CrunchIssue, change func(*model.CrunchPR)) error {
	_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		t := r.Issue(read.UID)
		if t == nil || t.PR == nil || t.Stage != model.CrunchMerging || t.PR.Head != read.PR.Head {
			return errCrunchUnchanged
		}
		change(t.PR)
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// crunchMergeUnderWay says a merge of the run was claimed and its outcome is not recorded yet. A claim as old as a dead
// process's no longer counts.
func crunchMergeUnderWay(run model.CrunchRun, now time.Time) bool {
	return slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool {
		return t.PR != nil && t.PR.MergingAt != nil && now.Sub(*t.PR.MergingAt) < model.TeamPendingMaxAge
	})
}

// mergeCrunchPR merges the pull request that was just read and found ready. The record claims the merge first, so that the run
// has one under way at a time, and `--match-head-commit` refuses a head pushed since the read.
func (g *Gateway) mergeCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) (merged bool, err error) {
	repo, err := g.ghRepoInfo(ctx, run.Checkout, t.PR.Repo)
	if err != nil {
		return false, crunchGitHubError{err}
	}
	if len(repo.Methods) == 0 {
		return false, g.parkCrunchPR(ctx, path, run, t, "the repository allows no way to merge it", "")
	}
	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if r.State != model.CrunchRunning || entry == nil || entry.PR == nil || entry.Stage != model.CrunchMerging ||
			entry.PR.Head != t.PR.Head || crunchMergeUnderWay(*r, now) {
			return errCrunchUnchanged
		}
		entry.PR.MergingAt, entry.PR.Waits = &now, ""
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() {
		// The claim is over however this ends; a merge whose close failed is found merged at the next look.
		_, releaseErr := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
			entry := r.Issue(t.UID)
			if entry == nil || entry.PR == nil || entry.PR.MergingAt == nil || !entry.PR.MergingAt.Equal(now) {
				return errCrunchUnchanged
			}
			entry.PR.MergingAt = nil
			return nil
		})
		if releaseErr != nil && !errors.Is(releaseErr, errCrunchUnchanged) && !errors.Is(releaseErr, ErrNoCrunchRun) {
			err = errors.Join(err, releaseErr)
		}
	}()

	refusal := g.ghMergePR(ctx, run.Checkout, t.PR.Repo, t.PR.Number, repo.Methods[0], t.PR.Head)
	if refusal == nil {
		// Only the pull request says which commit GitHub made of it; without the answer no mark is left.
		done, _ := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
		return true, g.finishMergedCrunchPR(ctx, path, run, t, done.MergeCommit)
	}
	// An answer can be lost after GitHub merged, and a refusal can be about what changed since the read.
	after, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	switch {
	case err != nil:
		return false, crunchGitHubError{err}
	case after.State == "MERGED":
		return true, g.finishMergedCrunchPR(ctx, path, run, t, after.MergeCommit)
	case errors.Is(refusal, context.DeadlineExceeded) || strings.Contains(refusal.Error(), "HTTP 5"):
		return false, crunchGitHubError{refusal}
	// The next look reads what there is now and says what to do about it.
	case after.State != "OPEN" || after.Head != t.PR.Head || after.Mergeable != "MERGEABLE" ||
		strings.Contains(refusal.Error(), "Base branch was modified"):
		return false, nil
	}
	behind, err := g.ghBehindBy(ctx, run.Checkout, t.PR.Repo, after.Base, after.Head)
	if err != nil {
		return false, crunchGitHubError{err}
	}
	if behind > 0 {
		return false, nil
	}
	return false, g.parkCrunchPR(ctx, path, run, t, "GitHub refused the merge: "+oneLine(refusal.Error()), "")
}

// finishMergedCrunchPR closes the Issue of a merged pull request. The base is fetched first: once Kata says closed, its
// dependents start, and they have to start from a base that has this work.
func (g *Gateway) finishMergedCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, mergeCommit string) error {
	if err := g.fetchCrunchBase(ctx, run.Checkout, run.BaseRemote, run.BaseBranch); err != nil {
		return crunchGitHubError{err}
	}
	var done bool
	var refused error
	now := g.now().UTC().Truncate(time.Second)
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		var err error
		done, err = c.closeMergedCrunchPR(ctx, t.UID, run.Actor, run.Claimant(), t, mergeCommit, now)
		if err != nil && ctx.Err() == nil && !DaemonUnreachable(err) && !unreachable(err) {
			// Kata will not close it (it wants a confirmation, say), which trying again does not change.
			refused = err
			done, err = false, c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(),
				fmt.Sprintf("Its pull request is merged, but Kata would not close it: %s. %s", model.Reason(refused), t.PR.URL))
		}
		return err
	}); err != nil {
		return err
	}
	if !done && refused == nil {
		return nil
	}
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if entry == nil || entry.Stage != model.CrunchMerging && entry.Stage != model.CrunchParked {
			return errCrunchUnchanged
		}
		if entry.PR != nil {
			entry.PR.MergingAt, entry.PR.Waits = nil, ""
		}
		if refused != nil {
			return r.HandOver(t.UID, "merged, but Kata would not close it: "+model.Reason(refused), "", false, now)
		}
		return r.CloseMerged(t.UID, now)
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// closeMergedCrunchPR closes uid with its merged pull request as evidence and takes off what handed it over or held it open.
// done is false, with nothing written, while the Issue is another actor's: claimant is the one whose claim is the run's own. The
// finished mark stays, as closed, on the commit GitHub put into the base, so that a checkout that lacks it still knows to wait; a
// squash or a rebase leaves the branch's own commit out for good. Calling it again is harmless.
func (c *Client) closeMergedCrunchPR(ctx context.Context, uid, actor, claimant string, t model.CrunchIssue, mergeCommit string, at time.Time) (done bool, err error) {
	url := t.PR.URL
	shown, err := c.crunchShow(ctx, uid)
	if _, gone := errors.AsType[errNoSuchIssue](err); gone {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if shown.Issue.Status == "open" {
		if owner := derefString(shown.Issue.Owner); owner != "" && owner != claimant {
			return false, nil
		}
		if err := c.CloseCrunchIssue(ctx, uid, actor, []model.CloseEvidence{{Kind: model.EvidencePR, Value: url}}); err != nil {
			return false, err
		}
	} else if derefString(shown.Issue.ClosedReason) != string(model.ReasonDone) {
		return true, nil
	}
	patch := map[string]any{model.WorkPRStateKey: "merged", crunchFinishedKey: nil, model.WorkAttentionKey: nil, model.WorkAttentionMsgKey: nil}
	if mergeCommit != "" {
		patch[crunchFinishedKey] = CrunchMark{Commit: mergeCommit, Branch: t.Branch, Checkout: t.Checkout, At: at, Closed: true}
	}
	if err := c.patchCrunch(ctx, uid, actor, patch); err != nil {
		return false, err
	}
	if _, _, err := c.updateLabels(ctx, shown.Issue.ProjectID, uid, actor, nil, []string{needsReviewLabel}); err != nil {
		return false, daemonError(err)
	}
	return true, nil
}

// onOpenCrunchIssue runs write on the Issue uid while it is open and nobody else's.
func (g *Gateway) onOpenCrunchIssue(ctx context.Context, run model.CrunchRun, uid string, write func(context.Context, *Client) error) error {
	return g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		state, err := c.ReadCrunchIssue(ctx, uid)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			return nil
		}
		if err != nil || state.Status != "open" || state.Owner != "" && state.Owner != run.Claimant() {
			return err
		}
		return write(ctx, c)
	})
}

// handClosedCrunchPR hands an Issue whose pull request the person closed unmerged back to them.
func (g *Gateway) handClosedCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) error {
	const reason = "its pull request was closed"
	if err := g.onOpenCrunchIssue(ctx, run, t.UID, func(ctx context.Context, c *Client) error {
		if err := c.patchCrunch(ctx, t.UID, run.Actor, map[string]any{model.WorkPRStateKey: "closed"}); err != nil {
			return err
		}
		return c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), fmt.Sprintf("The Crunch run stopped here: %s without being merged. %s Branch %s in %s.",
			reason, t.PR.URL, t.Branch, t.Worktree))
	}); err != nil {
		return err
	}
	now := g.now().UTC().Truncate(time.Second)
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if entry == nil || entry.Stage != model.CrunchMerging && entry.Stage != model.CrunchParked {
			return errCrunchUnchanged
		}
		return r.HandOver(t.UID, reason, "", false, now)
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// parkCrunchPR leaves the pull request for the person, note saying why. With a message the Issue is handed to them too; without
// one only its claim is released. Kata is written first, so that a call that fails is repeated.
func (g *Gateway) parkCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, note, message string) error {
	if err := g.onOpenCrunchIssue(ctx, run, t.UID, func(ctx context.Context, c *Client) error {
		if message != "" {
			return c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), message)
		}
		return c.ReleaseCrunchIssue(ctx, t.UID, run.Claimant())
	}); err != nil {
		return err
	}
	now := g.now().UTC().Truncate(time.Second)
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if entry == nil || entry.PR == nil || entry.Stage != model.CrunchMerging || entry.PR.Head != t.PR.Head {
			return errCrunchUnchanged
		}
		return r.Park(t.UID, note, now)
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// parkCrunchPRs parks what is still to be merged when the run ends.
func (g *Gateway) parkCrunchPRs(ctx context.Context, path string, run model.CrunchRun) error {
	for _, t := range run.Issues {
		if t.Stage != model.CrunchMerging || t.PR == nil {
			continue
		}
		if err := g.parkCrunchPR(ctx, path, run, t, "the run ended before it was merged", ""); err != nil {
			return err
		}
	}
	return nil
}

// crunchGitHubFailed counts a failure of GitHub and pauses the run once they have gone on for crunchGitHubPatience.
func (g *Gateway) crunchGitHubFailed(path, runUID string, failed error) error {
	now := g.now().UTC().Truncate(time.Second)
	_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		if r.GitHubDown == nil || now.Sub(r.GitHubDown.Latest) > crunchGitHubPatience {
			r.GitHubDown = &model.CrunchOutage{Since: now}
		}
		r.GitHubDown.Latest = now
		if now.Sub(r.GitHubDown.Since) >= crunchGitHubPatience && r.PauseFor(model.CrunchPauseGitHub, oneLine(failed.Error())) {
			r.GitHubDown = nil
		}
		return nil
	})
	if errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

func (g *Gateway) crunchGitHubAnswered(path, runUID string) error {
	_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		if r.GitHubDown == nil {
			return errCrunchUnchanged
		}
		r.GitHubDown = nil
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}
