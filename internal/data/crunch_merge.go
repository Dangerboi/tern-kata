package data

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	gitcmd "go.kenn.io/kit/git/cmd"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	// crunchLookEvery is how often a pull request is read from GitHub at most.
	crunchLookEvery = time.Minute
	// crunchGitHubPatience is the time limit of the merge's waits: `gh` failing, GitHub refusing a read or blocking a merge, a
	// merged pull request without its commit.
	crunchGitHubPatience = 10 * time.Minute
	// crunchRowGap is how far apart two looks may be and still follow each other. Those limits count only looks that do: a
	// machine that slept between two has not watched all that time.
	crunchRowGap = 5 * time.Minute
	// crunchClaimFor is how long a claim to merge or park a pull request holds. It is longer than everything done under it, so
	// that only the claim of a process that died runs out.
	crunchClaimFor = 15 * time.Minute
	// crunchRefusals is how often GitHub has to turn down a merge, with nothing else to say why, before it is left to the person.
	crunchRefusals = 3
	// crunchCallWithin is how long after its claim a merge call may still go out. The reads under the claim take seconds; an
	// older claim is one a machine slept through, and what was read under it no longer holds.
	crunchCallWithin = 5 * time.Minute
)

// crunchGitHubError is a failure to reach GitHub, through `gh` or `git fetch`: nothing changes, and it counts towards the pause.
type crunchGitHubError struct{ err error }

func (e crunchGitHubError) Error() string { return e.err.Error() }
func (e crunchGitHubError) Unwrap() error { return e.err }

// mergeCrunch looks at the pull requests the run opened and merges at most one of those it may. Only a running run merges: a
// stopping one still sees what the person merged or closed, and a paused one reads nothing. It returns the record as saved; a
// failure of GitHub is recorded there and is no error.
func (g *Gateway) mergeCrunch(ctx context.Context, run model.CrunchRun) (model.CrunchRun, error) {
	if run.State == model.CrunchPaused {
		return run, nil
	}
	path, err := g.crunchRunsPath()
	if err != nil {
		return run, err
	}
	for _, uid := range crunchWatched(run) {
		t, claimed, err := g.claimCrunchLook(path, run.IssueUID, uid)
		if err != nil {
			return run, err
		}
		if !claimed {
			continue
		}
		tried, err := g.lookAtCrunchPR(ctx, path, &run, t)
		if failed, ok := errors.AsType[crunchGitHubError](err); ok && ctx.Err() == nil {
			// Only a run that waits to merge needs GitHub: one that watches what the person merges goes on without it.
			if t.Stage == model.CrunchMerging && run.State == model.CrunchRunning {
				// A refusal to show this one pull request is its own: it is parked and the others go on, unless a merge
				// call went out in this look.
				if crunchDenied(failed) {
					if err := g.crunchGitHubDenied(ctx, path, run, t, failed); err != nil {
						return run, err
					}
					if !tried {
						continue
					}
				} else if err := g.crunchGitHubFailed(path, run.IssueUID, uid, failed); err != nil {
					return run, err
				}
			}
			break
		}
		if err != nil {
			return run, err
		}
		if err := g.crunchGitHubAnswered(path, run.IssueUID, uid); err != nil {
			return run, err
		}
		// Whatever became of a merge that was tried, the others may be behind: they are read again by a later drive.
		if tried {
			break
		}
	}
	saved, found, err := findCrunchRun(path, run.IssueUID)
	if err != nil || !found {
		return run, err
	}
	return saved, nil
}

// crunchWatched are the Issues whose pull request is looked at: those the run may merge first, then those the person merges, and
// then those it handed over or skipped with one.
func crunchWatched(run model.CrunchRun) []string {
	var uids []string
	for _, stages := range [][]model.CrunchStage{{model.CrunchMerging}, {model.CrunchParked}, {model.CrunchHanded, model.CrunchSkipped}} {
		for _, t := range run.Issues {
			if slices.Contains(stages, t.Stage) && crunchWatches(t) {
				uids = append(uids, t.UID)
			}
		}
	}
	return uids
}

func crunchWatches(t model.CrunchIssue) bool {
	switch t.Stage {
	case model.CrunchMerging, model.CrunchParked:
		return t.PR != nil
	case model.CrunchHanded, model.CrunchSkipped:
		return t.PR != nil && !t.PR.Unwatched
	}
	return false
}

// claimCrunchLook takes the Issue's next look at GitHub, so that of two drives one reads and at most once a minute.
func (g *Gateway) claimCrunchLook(path, runUID, uid string) (entry model.CrunchIssue, claimed bool, err error) {
	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		t := r.Issue(uid)
		// One under a claim is being changed by whoever holds it.
		if r.State == model.CrunchPaused || t == nil || !crunchWatches(*t) || crunchClaimed(t.PR, now) {
			return errCrunchUnchanged
		}
		if t.PR.LookedAt != nil && !crunchAged(now, *t.PR.LookedAt, crunchLookEvery) {
			return errCrunchUnchanged
		}
		// A time limit starts over after looks that do not follow each other.
		afterGap := t.PR.LookedAt == nil || now.Sub(*t.PR.LookedAt) > crunchRowGap
		if afterGap {
			t.PR.BlockedSince, t.PR.DeniedSince, t.PR.UnfoundSince = nil, nil, nil
		}
		t.PR.LookedAt = &now
		// A clock that was set back would otherwise hold the merge until it has caught up.
		if t.PR.PushedAt != nil && t.PR.PushedAt.After(now) {
			t.PR.PushedAt = &now
		}
		if t.PR.GreenSince != nil && t.PR.GreenSince.After(now) {
			t.PR.GreenSince = nil
		}
		if t.PR.BlockedSince != nil && t.PR.BlockedSince.After(now) {
			t.PR.BlockedSince = nil
		}
		if t.PR.UnfoundSince != nil && t.PR.UnfoundSince.After(now) {
			t.PR.UnfoundSince = nil
		}
		entry = *t
		pr := *t.PR
		pr.AfterGap = afterGap
		entry.PR = &pr
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return entry, false, nil
	}
	return entry, err == nil, err
}

// lookAtCrunchPR reads the Issue's pull request once and does what that read allows. tried says that a merge call went out.
func (g *Gateway) lookAtCrunchPR(ctx context.Context, path string, run *model.CrunchRun, t model.CrunchIssue) (tried bool, err error) {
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
	case t.Stage != model.CrunchMerging || run.State != model.CrunchRunning:
		return false, nil
	}
	if q := run.OpenQuestion(t); q != nil && q.State == model.CrunchUnanswered {
		return false, g.parkCrunchPR(ctx, path, *run, t, "question "+q.ID+" about it was not answered", "")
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
	if q := run.OpenQuestion(t); q != nil {
		f.Question = q.ID
	}
	if t.PR.BlockedSince != nil {
		f.BlockedFor = g.now().Sub(*t.PR.BlockedSince)
	}
	if f.HooksDir, err = crunchHooksDir(ctx, run.Checkout); err != nil {
		return d, f, err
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
	if f.Packages, err = g.crunchPackages(ctx, run, t, pr.Base, f.Files); err != nil {
		return fail(err)
	}
	if len(f.Checks) == 0 && len(f.Known) == 0 {
		f.ChecksElsewhere = slices.ContainsFunc(run.Issues, func(other model.CrunchIssue) bool {
			return other.UID != t.UID && other.PR != nil && len(other.PR.Checks) > 0
		})
		if !f.ChecksElsewhere {
			if f.ChecksElsewhere, err = g.ghHasChecks(ctx, run.Checkout, t.PR.Repo, pr.Base); err != nil {
				return fail(err)
			}
		}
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
		switch {
		case !d.Blocked:
			saved.BlockedSince = nil
		case saved.BlockedSince == nil:
			saved.BlockedSince = &now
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

// crunchCallOut says a merge call for the pull request has been let out and its outcome is not recorded yet.
func crunchCallOut(pr *model.CrunchPR, now time.Time) bool {
	return pr.CalledAt != nil && crunchClaimed(pr, now)
}

func crunchUnclaim(pr *model.CrunchPR) { pr.MergingAt, pr.CalledAt, pr.ClaimID = nil, nil, "" }

// crunchClaimLeft is how long the claim on pr still holds when nothing releases it, in words.
func crunchClaimLeft(pr *model.CrunchPR, now time.Time) string {
	left := int((pr.MergingAt.Add(crunchClaimFor).Sub(now) + time.Minute - 1) / time.Minute)
	if left == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", left)
}

// crunchMergeUnderWay says a merge of the run was claimed and its outcome is not recorded yet.
func crunchMergeUnderWay(run model.CrunchRun, now time.Time) bool {
	return slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return t.PR != nil && crunchClaimed(t.PR, now) })
}

// claimCrunchPR claims the pull request that was read, to merge or park it, while the record still says what the read was about.
// A merge is claimed only while the run runs and nothing else of it is claimed, so that it has one under way at a time. id names
// the claim and release ends it; release is nil when there is none.
func (g *Gateway) claimCrunchPR(path, runUID string, read model.CrunchIssue, merge bool) (id string, release func() error, err error) {
	now := g.now().UTC().Truncate(time.Second)
	id = rand.Text()
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		entry := r.Issue(read.UID)
		if entry == nil || entry.PR == nil || entry.Stage != model.CrunchMerging || entry.PR.Head != read.PR.Head ||
			crunchClaimed(entry.PR, now) || merge && (r.State != model.CrunchRunning || crunchMergeUnderWay(*r, now)) {
			return errCrunchUnchanged
		}
		crunchUnclaim(entry.PR)
		entry.PR.MergingAt, entry.PR.ClaimID, entry.PR.Waits = &now, id, ""
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return id, g.releaseCrunchPR(path, runUID, read.UID, id), nil
}

func (g *Gateway) releaseCrunchPR(path, runUID, uid, id string) func() error {
	return func() error {
		_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
			entry := r.Issue(uid)
			if entry == nil || entry.PR == nil || entry.PR.ClaimID != id {
				return errCrunchUnchanged
			}
			crunchUnclaim(entry.PR)
			return nil
		})
		if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
			return nil
		}
		return err
	}
}

// takeCrunchPR takes the pull request of an Issue the lead lets go of from a merge that is being prepared, which calls that
// merge off. It refuses once the merge call is out.
func (g *Gateway) takeCrunchPR(path, runUID string, t model.CrunchIssue) (release func() error, err error) {
	if t.PR == nil {
		return func() error { return nil }, nil
	}
	now := g.now().UTC().Truncate(time.Second)
	id := rand.Text()
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if entry == nil || entry.PR == nil {
			return errCrunchUnchanged
		}
		if crunchCallOut(entry.PR, now) {
			return fmt.Errorf("the run may be merging the pull request of %s right now: run `%s next` in a minute. A merge that was cut off is let go of within %s",
				entry.Ref, crunchLeadCmd, crunchClaimLeft(entry.PR, now))
		}
		crunchUnclaim(entry.PR)
		entry.PR.MergingAt, entry.PR.ClaimID = &now, id
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	return g.releaseCrunchPR(path, runUID, t.UID, id), nil
}

// sendCrunchMerge is the one guarded step that lets a merge call go out: the run is running, the claim is the one the reads were
// made under and not old, the head is the one that was judged and no question about the Issue is open. What changes the record
// before it calls the merge off; what comes after it finds the mark that the call is out. slow says that only the age of the
// claim holds it back.
func (g *Gateway) sendCrunchMerge(path, runUID string, t model.CrunchIssue, claim string) (send, slow bool, err error) {
	now := g.now().UTC().Truncate(time.Second)
	_, err = UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if r.State != model.CrunchRunning || entry == nil || entry.Stage != model.CrunchMerging || entry.PR == nil ||
			entry.PR.Head != t.PR.Head || entry.PR.ClaimID != claim || entry.PR.MergingAt == nil || r.OpenQuestion(*entry) != nil {
			return errCrunchUnchanged
		}
		if slow = crunchAged(now, *entry.PR.MergingAt, crunchCallWithin); slow {
			return errCrunchUnchanged
		}
		entry.PR.CalledAt = &now
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return false, slow, nil
	}
	return err == nil, false, err
}

// mergeCrunchPR merges a pull request that was found ready. The record claims the merge first and everything is then read again,
// so that nothing the run or anyone did before the claim is missed; sendCrunchMerge looks at the record once more right before
// the call, and `--match-head-commit` refuses a head pushed since the read. tried says that the call went out.
func (g *Gateway) mergeCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) (tried bool, err error) {
	claim, release, err := g.claimCrunchPR(path, run.IssueUID, t, true)
	if err != nil || release == nil {
		return false, err
	}
	// The claim is over however this ends; a merge whose close failed is found merged at the next look.
	defer func() { err = errors.Join(err, release()) }()
	ctx, cancel := context.WithTimeout(ctx, crunchClaimFor-time.Minute)
	defer cancel()

	// The person may have closed the Issue or taken it since the drive settled it, and a confirmation may no longer stand.
	var theirs bool
	var unconfirmed string
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		state, err := c.ReadCrunchIssue(ctx, t.UID)
		theirs = err == nil && (state.Status != "open" || crunchForeign(run, t, state, g.now()))
		if err != nil || theirs || !run.Flags.Verify && (state.VerifyRequired == nil || !*state.VerifyRequired) {
			return err
		}
		shown, err := c.crunchShow(ctx, t.UID)
		if err != nil {
			return err
		}
		_, unconfirmed = crunchConfirmed(run, t, shown, t.PR.Head)
		return nil
	}); err != nil || theirs {
		return false, err
	}
	if unconfirmed != "" {
		return false, g.parkClaimedCrunchPR(ctx, path, run, t, "the commit it holds is not confirmed: "+unconfirmed, "")
	}
	var slept bool
	ctx = withSleepWatch(ctx, &slept)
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
	send, slow, err := g.sendCrunchMerge(path, run.IssueUID, t, claim)
	switch {
	case err != nil:
		return false, err
	case slow && slept:
		return false, nil
	case slow:
		return false, g.countCrunchSlowRead(ctx, path, run, t)
	case !send:
		return false, nil
	}

	refusal := g.ghMergePR(ctx, run.Checkout, t.PR.Repo, t.PR.Number, repo.Methods[0], t.PR.Head)
	// A success of `gh` is not a merge, and an answer can be lost after GitHub merged: only the pull request says.
	after, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number)
	switch {
	case err != nil:
		return true, crunchGitHubError{err}
	case after.State == "MERGED":
		return true, g.landCrunchPR(ctx, path, run, t, after, run.BaseBranch)
	case refusal == nil:
		return true, nil
	case errors.Is(refusal, context.DeadlineExceeded) || crunchPassingRefusal(refusal):
		return true, crunchGitHubError{refusal}
	case after.State != "OPEN" || after.Head != t.PR.Head || after.Mergeable != "MERGEABLE" || strings.Contains(refusal.Error(), "was modified"):
		return true, nil
	}
	behind, err := g.ghBehindBy(ctx, run.Checkout, t.PR.Repo, after.Base, after.Head)
	if err != nil {
		return true, crunchGitHubError{err}
	}
	if behind > 0 {
		return true, nil
	}
	return true, g.countCrunchRefusal(ctx, path, run, t, "GitHub refused the merge: "+oneLine(refusal.Error()))
}

// countCrunchSlowRead records that GitHub answered too slowly to merge on what was read. The first look after a sleep or a
// resume is not counted. The reads were watched to their end, so the next look follows this one however long they took.
func (g *Gateway) countCrunchSlowRead(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) error {
	why := fmt.Sprintf("reading it took more than %d minutes, too long to merge on what was read", int(crunchCallWithin/time.Minute))
	now := g.now().UTC().Truncate(time.Second)
	if err := g.saveCrunchPR(path, run.IssueUID, t, func(saved *model.CrunchPR) {
		// A resume during the reads took it away, to start the time limits over.
		if saved.LookedAt != nil {
			saved.LookedAt = &now
		}
		saved.Waits = why
	}); err != nil || t.PR.AfterGap {
		return err
	}
	return g.countCrunchRefusal(ctx, path, run, t, why)
}

// countCrunchRefusal records why a pull request found ready was not merged, and parks it at the crunchRefusals time. The
// caller holds its claim.
func (g *Gateway) countCrunchRefusal(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, why string) error {
	if t.PR.Refused+1 >= crunchRefusals {
		return g.parkClaimedCrunchPR(ctx, path, run, t, why, "")
	}
	return g.saveCrunchPR(path, run.IssueUID, t, func(saved *model.CrunchPR) {
		saved.Refused++
		saved.Waits = why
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
	// GitHub may say merged before it names the merge commit, and a fetch right after the merge may still bring the base without
	// it: either way the Issue stays for the next looks.
	var have string
	if mergeCommit != "" {
		var err error
		if have, err = crunchResolve(ctx, run.Checkout, mergeCommit); err != nil {
			return err
		}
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
		return g.awaitCrunchMergeCommit(ctx, path, run, t)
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
				fmt.Sprintf("Its pull request is merged, but Kata would not close it: %s. %s%s", model.Reason(refused), t.PR.URL, g.crunchAgentNamed(ctx, run, t)))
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
		if entry == nil || !crunchWatches(*entry) {
			return errCrunchUnchanged
		}
		crunchUnclaim(entry.PR)
		entry.PR.Waits = ""
		switch {
		case refused == nil:
			return r.CloseMerged(t.UID, now)
		case entry.Stage.Ended() && entry.Stage != model.CrunchParked:
			entry.PR.Unwatched = true
			return nil
		}
		return r.HandOver(t.UID, "merged, but Kata would not close it: "+model.Reason(refused), "", false, now)
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// awaitCrunchMergeCommit waits for the merge commit of a merged pull request to show in the base, and hands the Issue over
// when it has not for crunchGitHubPatience: a rewritten base never gets it.
func (g *Gateway) awaitCrunchMergeCommit(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue) error {
	now := g.now().UTC().Truncate(time.Second)
	since := now
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if entry == nil || !crunchWatches(*entry) || entry.PR.Head != t.PR.Head {
			return errCrunchUnchanged
		}
		if entry.PR.UnfoundSince == nil || entry.PR.UnfoundSince.After(now) {
			entry.PR.UnfoundSince = &now
		}
		since = *entry.PR.UnfoundSince
		if entry.Stage == model.CrunchMerging {
			entry.PR.Waits = "it is merged, but its merge commit is not in " + oneLine(run.BaseBranch) + " yet"
		}
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	if err != nil || now.Sub(since) < crunchGitHubPatience {
		return err
	}
	why := fmt.Sprintf("its pull request is merged, but no merge commit of it was found in %s for %d minutes", oneLine(run.BaseBranch), int(crunchGitHubPatience/time.Minute))
	return g.handCrunchPR(ctx, path, run, t, "merged", why, "so check that the work is there")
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
		if crunchForeign(run, t, claim, at) {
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
		if err != nil || state.Status != "open" || crunchNotOurs(run, t, state, g.now()) {
			return err
		}
		return write(ctx, c)
	})
}

// handCrunchPR hands an Issue whose pull request the person closed or merged in a way that does not finish it back to them. state
// is what became of the pull request, reason says it in words and rest what follows from it. One the run had let go of already
// only takes the state.
func (g *Gateway) handCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, state, reason, rest string) error {
	gone := t.Stage == model.CrunchHanded || t.Stage == model.CrunchSkipped
	left := g.crunchAgentNamed(ctx, run, t)
	if err := g.onOpenCrunchIssue(ctx, run, t, func(ctx context.Context, c *Client) error {
		if err := c.patchCrunch(ctx, t.UID, run.Actor, map[string]any{model.WorkPRStateKey: state}); err != nil {
			return err
		}
		if gone {
			// The work it marked as waiting for this merge waits for nothing now.
			return c.ClearCrunchFinished(ctx, t.UID, run.Actor)
		}
		return c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), fmt.Sprintf("The Crunch run stopped here: %s, %s. %s Branch %s in %s.%s",
			reason, rest, t.PR.URL, t.Branch, t.Worktree, left))
	}); err != nil {
		return err
	}
	now := g.now().UTC().Truncate(time.Second)
	_, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		entry := r.Issue(t.UID)
		if entry == nil || !crunchWatches(*entry) {
			return errCrunchUnchanged
		}
		entry.PR.Unwatched = true
		if gone {
			return nil
		}
		mended := crunchMended(entry.PR)
		if err := r.HandOver(t.UID, reason, "", false, now); err != nil {
			return err
		}
		crunchTellMended(r, t.UID, mended)
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// crunchMended says the lead had something to mend on the pull request, so that a subagent may be at work on its branch.
func crunchMended(pr *model.CrunchPR) bool {
	return pr.Behind || pr.Conflict || pr.Moved || len(pr.Failing) > 0
}

// crunchTellMended has `next` say once that an Issue being mended is no longer the run's, so that the mending stops.
func crunchTellMended(r *model.CrunchRun, uid string, mended bool) {
	if t := r.Issue(uid); t != nil && mended {
		t.Owed = model.CrunchOwesReading
	}
}

// parkCrunchPR leaves the pull request for the person, note saying why. With a message the Issue is handed to them too; without
// one only its claim is released. It claims the pull request first, so that nothing is written about a head the lead has since
// replaced.
func (g *Gateway) parkCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, note, message string) (err error) {
	_, release, err := g.claimCrunchPR(path, run.IssueUID, t, false)
	if err != nil || release == nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	return g.parkClaimedCrunchPR(ctx, path, run, t, note, message)
}

// parkClaimedCrunchPR is parkCrunchPR under a claim. Kata is written first, so that a call that fails is repeated.
func (g *Gateway) parkClaimedCrunchPR(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, note, message string) error {
	left := g.crunchAgentNamed(ctx, run, t)
	note += left
	if err := g.onOpenCrunchIssue(ctx, run, t, func(ctx context.Context, c *Client) error {
		if message != "" {
			return c.HandOverCrunchIssue(ctx, t.UID, run.Claimant(), message+left)
		}
		if left != "" {
			if _, err := c.CommentCrunch(ctx, run.IssueUID, t.UID, run.Actor, "The Crunch run let go of this Issue."+left); err != nil {
				return err
			}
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
		crunchUnclaim(entry.PR)
		// Releasing the claim ends nobody's work; a hand-over with a message is the fix round that did not help.
		mended := crunchMended(entry.PR)
		if err := r.Park(t.UID, note, now); err != nil {
			return err
		}
		crunchTellMended(r, t.UID, mended)
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// parkCrunchPRs looks a last time at the pull requests of a run that ends, so that what the person merged or closed is taken
// as that, and parks what is still to be merged.
func (g *Gateway) parkCrunchPRs(ctx context.Context, path string, run model.CrunchRun) error {
	for _, uid := range crunchWatched(run) {
		t := *run.Issue(uid)
		// The note says no more than this look saw.
		note := "the run ended before it was seen merged"
		if pr, err := g.ghPR(ctx, run.Checkout, t.PR.Repo, t.PR.Number); err == nil {
			switch pr.State {
			case "OPEN":
				note = "the run ended before it was merged"
			case "MERGED":
				note = "its pull request is merged, but the run ended before its Issue could be closed"
				err = g.landCrunchPR(ctx, path, run, t, pr, run.BaseBranch)
			case "CLOSED":
				err = g.handCrunchPR(ctx, path, run, t, "closed", "its pull request was closed", "without being merged")
			}
			// A base that cannot be fetched leaves the Issue for a later run to close.
			if _, github := errors.AsType[crunchGitHubError](err); err != nil && !github {
				return err
			}
		}
		if t.Stage != model.CrunchMerging {
			continue
		}
		if q := run.OpenQuestion(t); q != nil {
			note = "question " + q.ID + " about it was not answered"
		}
		// Nothing is parked that the look above settled.
		if err := g.parkCrunchPR(ctx, path, run, t, note, ""); err != nil {
			return err
		}
	}
	return nil
}

// crunchGitHubFailed counts a failure of GitHub to show the pull request of uid and pauses the run once they have gone on for
// crunchGitHubPatience.
func (g *Gateway) crunchGitHubFailed(path, runUID, uid string, failed error) error {
	now := g.now().UTC().Truncate(time.Second)
	_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		if r.GitHubDown == nil || now.Sub(r.GitHubDown.Latest) > crunchRowGap {
			r.GitHubDown = &model.CrunchOutage{Since: now, UID: uid}
		}
		r.GitHubDown.Latest = now
		if t := r.Issue(uid); t != nil && t.PR != nil && t.Stage == model.CrunchMerging {
			t.PR.Waits = "GitHub cannot be reached: " + oneLine(failed.Error())
		}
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

// crunchGitHubAnswered ends the row of failures once the pull request they were about is read again, or no longer waits.
func (g *Gateway) crunchGitHubAnswered(path, runUID, uid string) error {
	_, err := UpdateCrunchRun(path, runUID, func(r *model.CrunchRun) error {
		changed := false
		if t := r.Issue(uid); t != nil && t.PR != nil && t.PR.DeniedSince != nil {
			t.PR.DeniedSince, changed = nil, true
		}
		if down := r.GitHubDown; down != nil {
			if t := r.Issue(down.UID); down.UID == uid || t == nil || t.Stage != model.CrunchMerging {
				r.GitHubDown, changed = nil, true
			}
		}
		if !changed {
			return errCrunchUnchanged
		}
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return nil
	}
	return err
}

// crunchDenied says GitHub was reached and would not show what was asked for, which trying later does not change by itself.
// `gh api` names the kind of a GraphQL error; the other commands print only GitHub's words.
func crunchDenied(err error) bool {
	if _, typed := errors.AsType[ghDeniedError](err); typed {
		return true
	}
	said := strings.ToLower(err.Error())
	if slices.ContainsFunc([]string{"could not resolve to a ", "resource not accessible by", "resource protected by organization saml",
		"although you appear to have the correct authorization credentials"}, func(sign string) bool { return strings.Contains(said, sign) }) {
		return true
	}
	return (strings.Contains(said, "http 403") || strings.Contains(said, "http 404")) && !crunchPassingRefusal(err)
}

// crunchGitHubDenied parks a pull request that GitHub has refused to show the run for crunchGitHubPatience.
func (g *Gateway) crunchGitHubDenied(ctx context.Context, path string, run model.CrunchRun, t model.CrunchIssue, denied error) error {
	now := g.now().UTC().Truncate(time.Second)
	since := now
	if err := g.saveCrunchPR(path, run.IssueUID, t, func(saved *model.CrunchPR) {
		if saved.DeniedSince == nil || saved.DeniedSince.After(now) {
			saved.DeniedSince = &now
		}
		since = *saved.DeniedSince
		saved.Waits = "GitHub refuses the run's reads: " + oneLine(denied.Error())
	}); err != nil {
		return err
	}
	if now.Sub(since) < crunchGitHubPatience {
		return nil
	}
	return g.parkCrunchPR(ctx, path, run, t, "GitHub refuses the run's reads: "+oneLine(denied.Error()), "")
}

// crunchHooksDir is the folder of the repository at dir that core.hooksPath names, "" when it names none inside it and "."
// when it names the repository itself. The person's global config counts, as it does for git.
func crunchHooksDir(ctx context.Context, dir string) (string, error) {
	runner := gitcmd.New()
	runner.NullGlobalConfig, runner.NoSystemConfig = false, false
	runner.Env = os.Environ()
	out, _, err := runner.Run(ctx, dir, nil, "config", "--type=path", "--get", "core.hooksPath")
	switch {
	case gitcmd.IsExitCode(err, 1):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("git config core.hooksPath in %s: %w", dir, err)
	}
	hooks := strings.TrimSpace(string(out))
	if hooks == "" {
		return "", nil
	}
	if filepath.IsAbs(hooks) {
		top, err := crunchGit(ctx, dir, "rev-parse", "--show-toplevel")
		if err != nil {
			return "", err
		}
		top = strings.TrimSpace(top)
		rel, err := filepath.Rel(top, hooks)
		if err != nil || !filepath.IsLocal(rel) {
			// git names the top folder physically, and the setting may reach it through a symlink.
			rel, err = filepath.Rel(resolvedPath(top), resolvedPath(hooks))
		}
		if err != nil || !filepath.IsLocal(rel) {
			return "", nil //nolint:nilerr // hooks outside the checkout are no files of a pull request
		}
		hooks = rel
	}
	return path.Clean(filepath.ToSlash(hooks)), nil
}

// resolvedPath is p without symlinks, as far as it exists.
func resolvedPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolvedPath(parent), filepath.Base(p))
}

// crunchPackageKeys are the settings of package.json that run code on a machine or decide what is published.
var crunchPackageKeys = []string{
	"scripts", "husky", "gitHooks", "simple-git-hooks", "lint-staged", "pre-commit", "lefthook", "ghooks",
	"publishConfig", "release", "release-it", "np", "standard-version", "private", "files", "bin", "version",
}

// crunchPackages are those of files that are a package.json whose crunchPackageKeys the pull request changes: they differ
// between where its head left the base and that head. What the base changed since is not its doing. One that is missing on
// both sides or is no JSON object counts as changed.
func (g *Gateway) crunchPackages(ctx context.Context, run model.CrunchRun, t model.CrunchIssue, base string, files []string) ([]string, error) {
	var changed []string
	var from string
	for _, file := range files {
		if !strings.EqualFold(path.Base(file), "package.json") {
			continue
		}
		if from == "" {
			compared, err := g.ghCompare(ctx, run.Checkout, t.PR.Repo, base, t.PR.Head)
			if err != nil {
				return nil, err
			}
			if from = compared.MergeBase.SHA; from == "" {
				return nil, errors.New("gh api did not say where the branch left its base")
			}
		}
		var sides [2]map[string]any
		var found [2]bool
		readable := true
		for i, ref := range []string{from, t.PR.Head} {
			content, there, err := g.ghFileAt(ctx, run.Checkout, t.PR.Repo, file, ref)
			if err != nil {
				return nil, err
			}
			found[i] = there
			if there && (json.Unmarshal(content, &sides[i]) != nil || sides[i] == nil) {
				readable = false
			}
		}
		if !readable || !found[0] && !found[1] || slices.ContainsFunc(crunchPackageKeys, func(key string) bool {
			return !reflect.DeepEqual(sides[0][key], sides[1][key])
		}) {
			changed = append(changed, file)
		}
	}
	return changed, nil
}
