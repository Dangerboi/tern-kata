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
	// crunchClaimFor is how long a claim to merge or park a pull request holds. It is longer than everything done under it, so
	// that only the claim of a process that died runs out.
	crunchClaimFor = 15 * time.Minute
	// crunchRefusals is how often GitHub has to turn down a merge, with nothing else to say why, before it is left to the person.
	crunchRefusals = 3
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
		mergedNow, err := g.lookAtCrunchPR(ctx, path, &run, t)
		if failed, ok := errors.AsType[crunchGitHubError](err); ok && ctx.Err() == nil {
			// Only a run that waits to merge needs GitHub: one that watches what the person merges goes on without it.
			if t.Stage == model.CrunchMerging {
				if err := g.crunchGitHubFailed(path, run.IssueUID, failed); err != nil {
					return run, err
				}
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
		if t.PR.LookedAt != nil && !crunchAged(now, *t.PR.LookedAt, crunchLookEvery) {
			return errCrunchUnchanged
		}
		t.PR.LookedAt = &now
		// A clock that was set back would otherwise hold the merge until it has caught up.
		if t.PR.PushedAt != nil && t.PR.PushedAt.After(now) {
			t.PR.PushedAt = &now
		}
		if t.PR.GreenSince != nil && t.PR.GreenSince.After(now) {
			t.PR.GreenSince = nil
		}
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
func (g *Gateway) lookAtCrunchPR(ctx context.Context, path string, run *model.CrunchRun, t model.CrunchIssue) (merged bool, err error) {
	pr, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	if err != nil {
		return false, crunchGitHubError{err}
	}
	// A default branch renamed during the run takes the open pull requests with it.
	base := run.BaseBranch
	if pr.Base != base && (pr.State == "MERGED" || t.Stage == model.CrunchMerging) {
		if err := g.followCrunchBase(ctx, path, run); err != nil {
			return false, err
		}
		if t.PR.Base == base {
			t.PR.Base = run.BaseBranch
		}
	}
	switch {
	case pr.State == "MERGED":
		return false, g.landCrunchPR(ctx, path, *run, t, pr, base)
	case pr.State == "CLOSED":
		return false, g.handCrunchPR(ctx, path, *run, t, "closed", "its pull request was closed", "without being merged")
	case t.Stage == model.CrunchParked:
		return false, nil
	}

	d, facts, err := g.judgeCrunchPR(ctx, *run, t, &pr)
	if err != nil {
		return false, err
	}
	switch d.Action {
	case model.CrunchMergeNow:
		return g.mergeCrunchPR(ctx, path, *run, t)
	case model.CrunchMergePark:
		return false, g.parkCrunchPR(ctx, path, *run, t, d.Why, "")
	case model.CrunchMergeGiveUp:
		message := fmt.Sprintf("Its pull request still fails after one fix round, so it is yours: %s. %s", d.Why, t.PR.URL)
		return false, g.parkCrunchPR(ctx, path, *run, t, d.Why, message)
	}
	return false, g.saveCrunchJudgement(path, run.IssueUID, t, facts, d)
}

// judgeCrunchPR reads what the decision about an open pull request rests on and decides. pr is what was just read of it, or nil
// to read it here, after the slower reads, so that the decision rests on the newest reviews, draft state and base. The distance
// to the base is read last: a merge by anyone before it shows there.
func (g *Gateway) judgeCrunchPR(ctx context.Context, run model.CrunchRun, t model.CrunchIssue, pr *ghPullRequest) (model.CrunchMergeDecision, model.CrunchPRFacts, error) {
	var d model.CrunchMergeDecision
	var f model.CrunchPRFacts
	fail := func(err error) (model.CrunchMergeDecision, model.CrunchPRFacts, error) {
		return d, f, crunchGitHubError{err}
	}
	files, err := g.ghPRFiles(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	switch {
	case errors.Is(err, errCrunchFilesIncomplete):
		f.Skipped = true
	case err != nil:
		return fail(err)
	}
	queue, err := g.ghMergeQueue(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	if err != nil {
		return fail(err)
	}
	events, running, err := g.ghHeadRuns(ctx, run.Checkout, t.PR.Repo, t.PR.Head)
	if err != nil {
		return fail(err)
	}
	if pr == nil {
		read, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
		if err != nil {
			return fail(err)
		}
		pr = &read
	}
	f = model.CrunchPRFacts{
		State: pr.State, Draft: pr.Draft, Head: pr.Head, Base: pr.Base, Mergeable: pr.Mergeable, MergeState: pr.MergeState,
		Queue: queue, ReviewDecision: pr.ReviewDecision, ChangesRequested: pr.ChangesRequested, Running: running,
		Files: files, Skipped: f.Skipped, Opened: t.PR.Opened,
		Pushed: t.PR.Head, DefaultBranch: run.BaseBranch, Known: t.PR.Checks, Green: t.PR.Green,
		FixRounds: t.PR.FixRounds, Counted: len(t.PR.Failing) > 0,
	}
	if t.PR.PushedAt != nil {
		f.SincePush = g.now().Sub(*t.PR.PushedAt)
	}
	if t.PR.GreenSince != nil {
		f.GreenFor = g.now().Sub(*t.PR.GreenSince)
	}
	for _, c := range ghChecks(pr.Rollup, events) {
		f.Checks = append(f.Checks, model.CrunchCheck{Name: c.Name, State: model.CrunchCheckState(c.State)})
	}
	if pr.Head == t.PR.Head && pr.Mergeable != "CONFLICTING" {
		if f.BehindBy, err = g.ghBehindBy(ctx, run.Checkout, t.PR.Repo, pr.Base, pr.Head); err != nil {
			return fail(err)
		}
	}
	return model.DecideCrunchMerge(f), f, nil
}

// saveCrunchJudgement records what a look that did not merge or park found.
func (g *Gateway) saveCrunchJudgement(path, runUID string, t model.CrunchIssue, f model.CrunchPRFacts, d model.CrunchMergeDecision) error {
	now := g.now().UTC().Truncate(time.Second)
	return g.saveCrunchPR(path, runUID, t, func(saved *model.CrunchPR) {
		saved.Behind, saved.Conflict, saved.Moved, saved.Waits = false, false, false, ""
		if d.Green == nil || f.Head != t.PR.Head {
			saved.Green, saved.GreenSince = nil, nil
		} else if saved.GreenSince == nil || !slices.Equal(saved.Green, d.Green) {
			saved.Green, saved.GreenSince = d.Green, &now
		}
		if f.Head == t.PR.Head {
			for _, c := range f.Checks {
				if !slices.Contains(saved.Checks, c.Name) {
					saved.Checks = append(saved.Checks, c.Name)
				}
			}
			// A check that failed and passed when run again leaves nothing to mend.
			if d.Green != nil {
				saved.Failing = nil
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
			saved.Behind = f.BehindBy > 0
		default:
			saved.Waits = d.Why
		}
	})
}

// setCrunchBase records branch as where the run's pull requests go now, with those that went to the old one.
func (g *Gateway) setCrunchBase(ctx context.Context, path string, run *model.CrunchRun, branch string) error {
	if err := g.fetchCrunchBase(ctx, run.Checkout, run.BaseRemote, branch); err != nil {
		return crunchGitHubError{err}
	}
	old := run.BaseBranch
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		r.BaseBranch = branch
		for i := range r.Issues {
			if pr := r.Issues[i].PR; pr != nil && pr.Base == old {
				pr.Base = branch
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	run.BaseBranch = branch
	return nil
}

// followCrunchBase takes up a new default branch of the repository, if it has one.
func (g *Gateway) followCrunchBase(ctx context.Context, path string, run *model.CrunchRun) error {
	repo, err := g.ghRepoInfo(ctx, run.Checkout, run.MergeRepo)
	if err != nil {
		return crunchGitHubError{err}
	}
	if repo.DefaultBranch == "" || repo.DefaultBranch == run.BaseBranch {
		return nil
	}
	return g.setCrunchBase(ctx, path, run, repo.DefaultBranch)
}

// landCrunchPR takes a pull request GitHub says is merged. It closes the Issue only when the merge put the work where the run's
// goes: into the base, with the commit the run pushed. before is the base as it was before this look.
func (g *Gateway) landCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, pr ghPullRequest, before string) error {
	if pr.Base != run.BaseBranch && pr.Base != before {
		why := fmt.Sprintf("its pull request was merged into %s and not into %s", oneLine(pr.Base), oneLine(run.BaseBranch))
		return g.handCrunchPR(ctx, path, run, t, "merged", why, "so the work is not where it was to go")
	}
	if pr.Head != t.PR.Head {
		missing, err := g.ghBehindBy(ctx, run.Checkout, t.PR.Repo, t.PR.Head, pr.Head)
		if err != nil {
			return crunchGitHubError{err}
		}
		if missing > 0 {
			return g.handCrunchPR(ctx, path, run, t, "merged", "its pull request was merged without the commit the run pushed", "so check what of the work is in it")
		}
	}
	return g.finishMergedCrunchPR(ctx, path, run, t, pr.MergeCommit)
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

// crunchClaimed says the pull request is claimed to be merged or parked. A claim as old as a dead process's no longer counts.
func crunchClaimed(pr *model.CrunchPR, now time.Time) bool {
	return pr.MergingAt != nil && !crunchAged(now, *pr.MergingAt, crunchClaimFor)
}

// crunchMergeUnderWay says a merge of the run was claimed and its outcome is not recorded yet.
func crunchMergeUnderWay(run model.CrunchRun, now time.Time) bool {
	return slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return t.PR != nil && crunchClaimed(t.PR, now) })
}

// claimCrunchPR claims the pull request that was read, to merge or park it, while the record still says what the read was about.
// A merge is claimed only while the run runs and nothing else of it is claimed, so that it has one under way at a time. release
// ends the claim; it is nil when there is none.
func (g *Gateway) claimCrunchPR(path, runUID string, read model.CrunchIssue, merge bool) (release func() error, err error) {
	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		entry := r.Issue(read.UID)
		if entry == nil || entry.PR == nil || entry.Stage != model.CrunchMerging || entry.PR.Head != read.PR.Head ||
			crunchClaimed(entry.PR, now) || merge && (r.State != model.CrunchRunning || crunchMergeUnderWay(*r, now)) {
			return errCrunchUnchanged
		}
		entry.PR.MergingAt, entry.PR.Waits = &now, ""
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return func() error {
		_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
			entry := r.Issue(read.UID)
			if entry == nil || entry.PR == nil || entry.PR.MergingAt == nil || !entry.PR.MergingAt.Equal(now) {
				return errCrunchUnchanged
			}
			entry.PR.MergingAt = nil
			return nil
		})
		if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
			return nil
		}
		return err
	}, nil
}

// mergeCrunchPR merges a pull request that was found ready. The record claims the merge first and everything is then read again,
// so that nothing the run or anyone did before the claim is missed; `--match-head-commit` refuses a head pushed since the read.
func (g *Gateway) mergeCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) (merged bool, err error) {
	release, err := g.claimCrunchPR(path, run.IssueUID, t, true)
	if err != nil || release == nil {
		return false, err
	}
	// The claim is over however this ends; a merge whose close failed is found merged at the next look.
	defer func() { err = errors.Join(err, release()) }()
	ctx, cancel := context.WithTimeout(ctx, crunchClaimFor-time.Minute)
	defer cancel()

	// The person may have closed the Issue or taken it since the drive settled it.
	var theirs bool
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		state, err := c.ReadCrunchIssue(ctx, t.UID)
		theirs = err == nil && (state.Status != "open" || crunchForeign(run, t, state))
		return err
	}); err != nil || theirs {
		return false, err
	}
	repo, err := g.ghRepoInfo(ctx, run.Checkout, t.PR.Repo)
	if err != nil {
		return false, crunchGitHubError{err}
	}
	if len(repo.Methods) == 0 {
		return false, g.parkClaimedCrunchPR(ctx, path, run, t, "the repository allows no way to merge it", "")
	}
	d, facts, err := g.judgeCrunchPR(ctx, run, t, nil)
	if err != nil {
		return false, err
	}
	if d.Action != model.CrunchMergeNow {
		// The next look says what to do about what there is now.
		return false, g.saveCrunchJudgement(path, run.IssueUID, t, facts, d)
	}

	refusal := g.ghMergePR(ctx, run.Checkout, t.PR.Repo, t.PR.Number, repo.Methods[0], t.PR.Head)
	// A success of `gh` is not a merge, and an answer can be lost after GitHub merged: only the pull request says.
	after, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	switch {
	case err != nil:
		return false, crunchGitHubError{err}
	case after.State == "MERGED":
		return true, g.landCrunchPR(ctx, path, run, t, after, run.BaseBranch)
	case refusal == nil:
		return false, nil
	case errors.Is(refusal, context.DeadlineExceeded) || crunchPassingRefusal(refusal):
		return false, crunchGitHubError{refusal}
	case after.State != "OPEN" || after.Head != t.PR.Head || after.Mergeable != "MERGEABLE" || strings.Contains(refusal.Error(), "was modified"):
		return false, nil
	}
	behind, err := g.ghBehindBy(ctx, run.Checkout, t.PR.Repo, after.Base, after.Head)
	if err != nil {
		return false, crunchGitHubError{err}
	}
	if behind > 0 {
		return false, nil
	}
	if t.PR.Refused+1 >= crunchRefusals {
		return false, g.parkClaimedCrunchPR(ctx, path, run, t, "GitHub refused the merge: "+oneLine(refusal.Error()), "")
	}
	return false, g.saveCrunchPR(path, run.IssueUID, t, func(saved *model.CrunchPR) {
		saved.Refused++
		saved.Waits = "GitHub refused the merge: " + oneLine(refusal.Error())
	})
}

// crunchPassingRefusal says `gh` failed for a reason that trying later may not meet: GitHub or the way to it, not the pull request.
func crunchPassingRefusal(err error) bool {
	said := strings.ToLower(err.Error())
	return slices.ContainsFunc([]string{"http 5", "http 429", "rate limit", "too quickly", "error connecting", "could not resolve host",
		"connection re", "timeout", "eof"}, func(sign string) bool { return strings.Contains(said, sign) })
}

// finishMergedCrunchPR closes the Issue of a merged pull request. The base is fetched first: once Kata says closed, its
// dependents start, and they have to start from a base that has this work.
func (g *Gateway) finishMergedCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, mergeCommit string) error {
	if err := g.fetchCrunchBase(ctx, run.Checkout, run.BaseRemote, run.BaseBranch); err != nil {
		// The branch may be gone because the default one was renamed since the merge.
		if followed := g.followCrunchBase(ctx, path, &run); followed != nil || g.fetchCrunchBase(ctx, run.Checkout, run.BaseRemote, run.BaseBranch) != nil {
			return crunchGitHubError{err}
		}
	}
	if mergeCommit != "" {
		// A fetch right after the merge may still bring the base without it: the Issue then stays for the next look.
		have, err := crunchResolve(ctx, run.Checkout, mergeCommit)
		if err != nil {
			return err
		}
		if have != "" {
			in, err := crunchReaches(ctx, run.Checkout, mergeCommit, "refs/remotes/"+run.BaseRemote+"/"+run.BaseBranch)
			if err != nil {
				return err
			}
			if !in {
				have = ""
			}
		}
		if have == "" {
			return nil
		}
	}
	var done bool
	var refused error
	now := g.now().UTC().Truncate(time.Second)
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		var err error
		done, err = c.closeMergedCrunchPR(ctx, run, t, mergeCommit, now)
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
// done is false, with nothing written, while the Issue is claimed by a session that is not the run's (crunchForeign). The
// finished mark stays, as closed, on the commit GitHub put into the base, so that a checkout that lacks it still knows to wait; a
// squash or a rebase leaves the branch's own commit out for good. Calling it again is harmless.
func (c *Client) closeMergedCrunchPR(ctx context.Context, run model.CrunchRun, t model.CrunchIssue, mergeCommit string, at time.Time) (done bool, err error) {
	url, uid, actor := t.PR.URL, t.UID, run.Actor
	shown, err := c.crunchShow(ctx, uid)
	if _, gone := errors.AsType[errNoSuchIssue](err); gone {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if shown.Issue.Status == "open" {
		claim := CrunchIssueState{Owner: derefString(shown.Issue.Owner)}
		claim.claimMarks(shown.Issue.Metadata)
		if crunchForeign(run, t, claim) {
			return false, nil
		}
		evidence := []model.CloseEvidence{{Kind: model.EvidencePR, Value: url}}
		if t.PR.Claim != "" {
			evidence = append(evidence, model.CloseEvidence{Kind: EvidenceConfirmedClaim, Value: t.PR.Claim})
		}
		if err := c.CloseCrunchIssue(ctx, uid, actor, evidence); err != nil {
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

// onOpenCrunchIssue runs write on the Issue of t while it is open and nobody else's.
func (g *Gateway) onOpenCrunchIssue(ctx context.Context, run model.CrunchRun, t model.CrunchIssue, write func(context.Context, *Client) error) error {
	return g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		state, err := c.ReadCrunchIssue(ctx, t.UID)
		if _, gone := errors.AsType[errNoSuchIssue](err); gone {
			return nil
		}
		if err != nil || state.Status != "open" || crunchNotOurs(run, t, state) {
			return err
		}
		return write(ctx, c)
	})
}

// handCrunchPR hands an Issue whose pull request the person closed or merged in a way that does not finish it back to them. state
// is what became of the pull request, reason says it in words and rest what follows from it.
func (g *Gateway) handCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, state, reason, rest string) error {
	if err := g.onOpenCrunchIssue(ctx, run, t, func(ctx context.Context, c *Client) error {
		if err := c.patchCrunch(ctx, t.UID, run.Actor, map[string]any{model.WorkPRStateKey: state}); err != nil {
			return err
		}
		return c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), fmt.Sprintf("The Crunch run stopped here: %s, %s. %s Branch %s in %s.",
			reason, rest, t.PR.URL, t.Branch, t.Worktree))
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
// one only its claim is released. It claims the pull request first, so that nothing is written about a head the lead has since
// replaced.
func (g *Gateway) parkCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, note, message string) (err error) {
	release, err := g.claimCrunchPR(path, run.IssueUID, t, false)
	if err != nil || release == nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	return g.parkClaimedCrunchPR(ctx, path, run, t, note, message)
}

// parkClaimedCrunchPR is parkCrunchPR under a claim. Kata is written first, so that a call that fails is repeated.
func (g *Gateway) parkClaimedCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, note, message string) error {
	if err := g.onOpenCrunchIssue(ctx, run, t, func(ctx context.Context, c *Client) error {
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
		entry.PR.MergingAt = nil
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
