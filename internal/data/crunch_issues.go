package data

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// errCrunchOtherDaemon refuses to touch a run from another daemon: a replica shares Issue uids with its hub.
var errCrunchOtherDaemon = errors.New("the Crunch run was started on another daemon, so it is left as it is")

// crunchIssues are the open Issues of the run's Project as PlanCrunch takes them: Kata's, with the Teams of this machine and
// whether finished work has been merged.
func (g *Gateway) crunchIssues(ctx context.Context, run model.CrunchRun) ([]model.CrunchCandidate, error) {
	teamsFile, _, err := g.teamPaths()
	if err != nil {
		return nil, err
	}
	teams, err := ReadTeams(teamsFile)
	if err != nil {
		return nil, err
	}
	var candidates []model.CrunchCandidate
	commits, pulls := map[string]string{}, map[string]string{}
	var blockers, children map[string][]crunchBlocker
	err = g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		found, open, err := c.crunchCandidates(ctx, run.ProjectID, teams)
		if err != nil {
			return err
		}
		if blockers, children, err = c.crunchClosedBlockers(ctx, run.ProjectID, open); err != nil {
			return err
		}
		for _, candidate := range found {
			if !candidate.Finished {
				continue
			}
			state, err := c.ReadCrunchIssue(ctx, candidate.UID)
			// An Issue deleted since the list has no mark to read.
			if _, gone := errors.AsType[errNoSuchIssue](err); gone {
				continue
			}
			if err != nil {
				return err
			}
			if state.Mark != nil {
				commits[candidate.UID], pulls[candidate.UID] = state.Mark.Commit, state.PRURL
			}
		}
		candidates = found
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A squash or a rebase leaves the commit out of the base, so its pull request is asked too.
	merged := func(commit, prURL string) bool {
		return crunchMerged(ctx, run.Checkout, commit) || g.crunchPRMerged(ctx, run, prURL, commit)
	}
	for i := range candidates {
		if uid := candidates[i].UID; commits[uid] != "" {
			candidates[i].Merged = merged(commits[uid], pulls[uid])
		}
		for _, blocker := range blockers[candidates[i].UID] {
			if !g.crunchHasCode(ctx, run, blocker) {
				candidates[i].Unmerged = append(candidates[i].Unmerged, blocker.Ref)
			}
		}
		for _, child := range children[candidates[i].UID] {
			if !g.crunchHasCode(ctx, run, child) {
				candidates[i].UnmergedChildren = append(candidates[i].UnmergedChildren, child.Ref)
			}
		}
	}
	return candidates, nil
}

// crunchHasCode says whether work on an Issue of the run's Project would start with what closed finished. Another Project's work
// only has to be merged where it was made.
func (g *Gateway) crunchHasCode(ctx context.Context, run model.CrunchRun, closed crunchBlocker) bool {
	if project, _, _ := strings.Cut(closed.Ref, "#"); project != run.Project {
		return crunchMerged(ctx, cmp.Or(closed.Checkout, run.Checkout), closed.Commit)
	}
	return g.crunchInStart(ctx, run, closed.Commit, closed.PRURL)
}

// crunchInStart says whether the branch a new worktree of the run starts from has the work of commit, whose pull request is at
// prURL. That branch is the one checked out, or in a run with --pr the base as last fetched, which a squash or a rebase reaches
// without the commit.
func (g *Gateway) crunchInStart(ctx context.Context, run model.CrunchRun, commit, prURL string) bool {
	if !run.Flags.PR {
		return crunchInBase(ctx, run.Checkout, commit)
	}
	if g.crunchPRMerged(ctx, run, prURL, commit) {
		return true
	}
	if run.BaseRemote == "" {
		return crunchInBase(ctx, run.Checkout, commit)
	}
	if !crunchMerged(ctx, run.Checkout, commit) {
		return false
	}
	reached, err := crunchReaches(ctx, run.Checkout, commit, "refs/remotes/"+run.BaseRemote+"/"+run.BaseBranch)
	return err == nil && reached
}

// crunchInBase says whether commit is merged and in the branch checked out in dir, which is where a new worktree starts.
func crunchInBase(ctx context.Context, dir, commit string) bool {
	if !crunchMerged(ctx, dir, commit) {
		return false
	}
	reached, err := crunchReaches(ctx, dir, commit, "HEAD")
	return err == nil && reached
}

// crunchAged says whether d has passed since at. A time well ahead of now is from before the clock was set back, so it counts as
// old too.
func crunchAged(now, at time.Time, d time.Duration) bool {
	age := now.Sub(at)
	return age >= d || age < -time.Minute
}

// crunchMerged says whether commit is where work counts as done in the checkout dir: in the remote's default branch as last
// fetched when the repository has a remote, else in the checked-out branch. It never fetches, and whatever git cannot tell is
// not merged.
func crunchMerged(ctx context.Context, dir, commit string) bool {
	// The commit comes from Issue metadata, which anyone may write: only an object name is looked up, never another revision.
	if len(commit) < 7 || strings.Trim(commit, "0123456789abcdef") != "" {
		return false
	}
	remotes, err := crunchGit(ctx, dir, "remote")
	if err != nil {
		return false
	}
	tip := "HEAD"
	if names := strings.Fields(remotes); len(names) > 0 {
		if tip = crunchDefaultBranch(ctx, dir, names); tip == "" {
			return false
		}
	}
	reached, err := crunchReaches(ctx, dir, commit, tip)
	return err == nil && reached
}

// crunchDefaultBranch is the tracking ref of a remote's default branch, "" when none is known. A fork's work lands in `upstream`,
// so that one is asked first, then `origin`.
func crunchDefaultBranch(ctx context.Context, dir string, remotes []string) string {
	rank := func(name string) int {
		switch name {
		case "upstream":
			return 0
		case "origin":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(remotes, func(a, b string) int { return rank(a) - rank(b) })
	for _, remote := range remotes {
		prefix := "refs/remotes/" + remote + "/"
		if head, err := crunchGit(ctx, dir, "symbolic-ref", "--quiet", prefix+"HEAD"); err == nil {
			return strings.TrimSpace(head)
		}
		// Only a clone records the remote's HEAD; a remote added by hand does not.
		for _, branch := range []string{"main", "master"} {
			if sha, err := crunchResolve(ctx, dir, prefix+branch); err == nil && sha != "" {
				return prefix + branch
			}
		}
	}
	return ""
}

// crunchBusy says an Issue of the run is being worked, which keeps it from ending. One set aside waits for an answer and is not.
func crunchBusy(run model.CrunchRun) bool {
	return slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool {
		return t.Stage == model.CrunchClaiming || t.Stage == model.CrunchWorking
	})
}

// settleCrunch brings the run's record in line with Kata and git and returns it as saved: claims a crash left half done, Issues
// closed or taken over by others, and finished commits merged since.
func (g *Gateway) settleCrunch(ctx context.Context, uid string) (model.CrunchRun, error) {
	path, err := g.crunchRunsPath()
	if err != nil {
		return model.CrunchRun{}, err
	}
	run, found, err := findCrunchRun(path, uid)
	if err != nil {
		return run, err
	}
	if !found {
		return run, ErrNoCrunchRun
	}
	daemon, _, err := g.daemonOf(ctx, run.Checkout)
	if err != nil {
		return run, err
	}
	if daemon != "" && model.OtherDaemon(run.DaemonUID, daemon) {
		return run, errCrunchOtherDaemon
	}

	// merged are closed entries whose commit no longer holds dependents up, handed finished work that is now to be closed, and
	// kept the commits of those of them that the checked-out branch still lacks.
	merged, handed, kept := map[string]string{}, map[string]string{}, map[string]string{}
	for _, t := range run.Issues {
		var prURL string
		if t.PR != nil {
			prURL = t.PR.URL
		}
		switch {
		case t.Commit == "":
		case t.Stage == model.CrunchClosed && g.crunchInStart(ctx, run, t.Commit, prURL):
			merged[t.UID] = t.Commit
		case t.Stage == model.CrunchHanded && t.Finished && (crunchMerged(ctx, run.Checkout, t.Commit) || g.crunchPRMerged(ctx, run, prURL, t.Commit)):
			handed[t.UID] = t.Commit
			if !g.crunchInStart(ctx, run, t.Commit, prURL) {
				kept[t.UID] = t.Commit
			}
		}
	}
	closed := map[string]bool{}
	if len(handed) > 0 {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			for uid, commit := range handed {
				done, err := c.closeMergedCrunchIssue(ctx, uid, run.Actor, run.Claimant(), commit, crunchMerged(ctx, run.Checkout, commit), g.now())
				// A close kata refuses (it wants a confirmation, say) leaves the Issue with the person; only silence is an error.
				if err != nil && (ctx.Err() != nil || DaemonUnreachable(err) || unreachable(err)) {
					return err
				}
				closed[uid] = done && err == nil
			}
			return nil
		}); err != nil {
			return run, err
		}
	}
	states := map[string]CrunchIssueState{}
	if slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return t.Stage.Held() }) {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			for _, t := range run.Issues {
				if !t.Stage.Held() {
					continue
				}
				state, err := c.ReadCrunchIssue(ctx, t.UID)
				if _, gone := errors.AsType[errNoSuchIssue](err); gone {
					states[t.UID] = CrunchIssueState{Status: "closed"}
					continue
				}
				if err != nil {
					return err
				}
				states[t.UID] = state
				// An Issue another actor took leaves the run open, with verify.required as it was.
				if state.Status == "open" && state.Owner != "" && state.Owner != run.Claimant() {
					if err := restoreCrunchVerify(ctx, c, run.Actor, t); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			return run, err
		}
	}
	for _, t := range slices.Clone(run.Issues) {
		state, read := states[t.UID]
		if !read || !crunchClosedDone(state) || !t.Stage.Held() {
			continue
		}
		if run, err = g.judgeClosed(ctx, run, t, state); err != nil {
			return run, err
		}
		delete(states, t.UID)
	}
	if len(states) == 0 && len(merged) == 0 && len(closed) == 0 {
		return run, nil
	}
	now := g.now().UTC().Truncate(time.Second)
	return UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
		for i := range r.Issues {
			t := &r.Issues[i]
			if commit := merged[t.UID]; commit != "" && t.Commit == commit {
				t.Commit = ""
			}
			// Another drive may have recorded the close already.
			if closed[t.UID] && t.Stage == model.CrunchHanded && t.Finished {
				if err := r.CloseMerged(t.UID, now); err != nil {
					return err
				}
				t.Commit = kept[t.UID]
				continue
			}
			state, read := states[t.UID]
			if !read || !t.Stage.Held() {
				continue
			}
			// Each move checks the stage it leaves, which is the one seen here.
			var err error
			switch {
			// A close as done was judged above; one that appeared since is judged by the next call.
			case crunchClosedDone(state):
			case state.Status != "open":
				err = r.Close(t.UID, "", now)
			case t.Stage == model.CrunchClaiming:
				// A start under way renews its sign of life; an entry without one is judged by when the lead was last there.
				sign := cmp.Or(t.StartSign, r.LeadSeen)
				switch {
				case sign != nil && !crunchAged(now, *sign, model.TeamPendingMaxAge):
				case state.Owner == r.Claimant():
					err = r.Begin(t.UID, model.CrunchBegin{}, now)
					t.StartSign = nil
				default:
					err = r.Unclaim(t.UID)
				}
			case state.Owner != "" && state.Owner != r.Claimant():
				err = r.Pass(t.UID, now)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func crunchClosedDone(state CrunchIssueState) bool {
	return state.Status != "open" && state.ClosedReason == string(model.ReasonDone)
}

// judgeClosed judges a close as done of an Issue the run holds and does what the verdict says.
func (g *Gateway) judgeClosed(ctx context.Context, run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState) (model.CrunchRun, error) {
	verdict, err := g.judgeCrunchClose(ctx, run, t, state, nil)
	if err != nil {
		return run, err
	}
	return g.applyCrunchClose(ctx, run, t, verdict)
}

// closeMergedCrunchIssue closes uid, whose finished work is merged, with commit as evidence, and takes off what handed it over:
// needs-review and the attention signal. The finished mark stays, as closed, so that a checkout that lacks the commit still knows
// to wait for it. done is false, with nothing written, while the Issue is another actor's, the person has asked for changes, or
// it was closed as something else. Calling it again is harmless.
func (c *Client) closeMergedCrunchIssue(ctx context.Context, uid, actor, claimant, commit string, inBase bool, at time.Time) (done bool, err error) {
	shown, err := c.crunchShow(ctx, uid)
	if _, gone := errors.AsType[errNoSuchIssue](err); gone {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	mark := crunchMark(shown.Issue.Metadata)
	if shown.Issue.Status == "open" {
		owner := derefString(shown.Issue.Owner)
		if owner != "" && owner != claimant || mark == nil || crunchChangesAsked(shown, mark) {
			return false, nil
		}
		if err := c.CloseCrunchIssue(ctx, uid, actor, []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: commit}}); err != nil {
			return false, err
		}
	} else if derefString(shown.Issue.ClosedReason) != string(model.ReasonDone) {
		return false, nil
	}
	patch := map[string]any{model.WorkAttentionKey: nil, model.WorkAttentionMsgKey: nil}
	if url, _ := shown.Issue.Metadata[model.WorkPRURLKey].(string); url != "" {
		patch[model.WorkPRStateKey] = "merged"
	}
	switch {
	// A squash or a rebase leaves the commit out of the base for good, so a mark on it would hold its dependents for ever.
	case !inBase:
		patch[crunchFinishedKey] = nil
	case mark != nil && !mark.Closed:
		mark.Closed, mark.At = true, at
		patch[crunchFinishedKey] = mark
	}
	if err := c.patchCrunch(ctx, uid, actor, patch); err != nil {
		return false, err
	}
	if _, _, err := c.updateLabels(ctx, shown.Issue.ProjectID, uid, actor, nil, []string{needsReviewLabel}); err != nil {
		return false, daemonError(err)
	}
	return true, nil
}
