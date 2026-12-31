package data

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	gen "go.kenn.io/kata/pkg/client/generated"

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
		if err := c.readPullRequests(ctx, run, blockers, children); err != nil {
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
	for i := range candidates {
		if c := &candidates[i]; commits[c.UID] != "" {
			commit, prURL := commits[c.UID], pulls[c.UID]
			c.Merged = crunchMerged(ctx, run.Checkout, commit)
			// A squash or a rebase leaves the commit out of the base, so its pull request is asked too.
			if !c.Merged {
				switch pr := g.lookUpCrunchPR(ctx, run, prURL, commit); {
				// Closed now, its mark could never tell what to wait for: the run has nothing to do with it.
				case pr.merged && pr.commit == "" && !c.ChangesAsked:
					c.Unreadable = "has a merged pull request, but GitHub names no merge commit for it yet, so it is left open"
				case pr.merged:
					c.Merged = true
				case pr.err != nil && !run.Flags.PR && c.PRURL != "" && !c.ChangesAsked:
					c.Unreadable = "has an open pull request, and `gh` cannot tell whether it is merged: " + model.Reason(pr.err)
				}
			}
			c.Unpulled = c.Merged && !g.crunchInStart(ctx, run, commit, prURL)
		}
		for _, blocker := range blockers[candidates[i].UID] {
			has, err := g.crunchHasCode(ctx, run, blocker)
			if !has {
				candidates[i].Unmerged = append(candidates[i].Unmerged, blocker.Ref)
			}
			if err != nil {
				candidates[i].Unchecked = "`gh` cannot tell whether " + blocker.Ref + " is merged: " + model.Reason(err)
			}
		}
		for _, child := range children[candidates[i].UID] {
			has, err := g.crunchHasCode(ctx, run, child)
			if err != nil {
				candidates[i].Unchecked = "`gh` cannot tell whether " + child.Ref + " is merged: " + model.Reason(err)
			}
			if !has {
				candidates[i].UnmergedChildren = append(candidates[i].UnmergedChildren, child.Ref)
			}
		}
	}
	return candidates, nil
}

// crunchHasCode says whether work on an Issue of the run's Project would start with what closed finished. Another Project's work
// only has to be merged where it was made, as its commit or as what GitHub made of its pull request; the error says that `gh`
// could not tell about that one.
func (g *Gateway) crunchHasCode(ctx context.Context, run model.CrunchRun, closed crunchBlocker) (bool, error) {
	if project, _, _ := strings.Cut(closed.Ref, "#"); project != run.Project {
		dir := cmp.Or(closed.Checkout, run.Checkout)
		if crunchMerged(ctx, dir, closed.Commit) {
			return true, nil
		}
		// Asked as a run of that checkout without --pr would: it only reads, and only about a pull request of its repository.
		pr := g.lookUpCrunchPR(ctx, model.CrunchRun{Checkout: dir}, closed.PRURL, closed.Commit)
		if closed.PRURL == "" {
			pr.err = nil
		}
		return pr.merged && crunchMerged(ctx, dir, pr.commit), pr.err
	}
	return g.crunchInStart(ctx, run, closed.Commit, closed.PRURL), nil
}

// crunchInStart says whether the branch a new worktree of the run starts from has the work of commit, whose pull request is at
// prURL. That branch is the one checked out, or in a run with --pr the base as last fetched, which a squash or a rebase reaches
// without the commit.
func (g *Gateway) crunchInStart(ctx context.Context, run model.CrunchRun, commit, prURL string) bool {
	if !run.Flags.PR {
		if crunchInBase(ctx, run.Checkout, commit) {
			return true
		}
		// A squash or a rebase of its pull request: the person has the work once they have pulled what GitHub made of it.
		pr := g.lookUpCrunchPR(ctx, run, prURL, commit)
		return pr.merged && pr.commit != "" && crunchInBase(ctx, run.Checkout, pr.commit)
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
		return t.Stage == model.CrunchClaiming || t.Stage == model.CrunchWorking || run.Mending(&t) && !run.LeftBehind(&t)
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
	merged, handed, kept, squashed := map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}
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
			if !crunchMerged(ctx, run.Checkout, t.Commit) {
				if squashed[t.UID] = g.lookUpCrunchPR(ctx, run, prURL, t.Commit).commit; squashed[t.UID] == "" {
					continue // GitHub has yet to name the merge commit
				}
			}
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
				done, err := c.closeMergedCrunchIssue(ctx, uid, run.Actor, run.Claimant(), commit, squashed[uid], g.now())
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
	// A prepared Issue may be closed without ever being started, and one closed so may be reopened. Those two are told apart by
	// the list of open Issues, so that a prepared one that is still open costs no request of its own.
	listed := func(t model.CrunchIssue) bool {
		return t.Stage == model.CrunchPrepared || t.Stage == model.CrunchClosed && t.ClosedPrepared
	}
	states, reopened := map[string]CrunchIssueState{}, map[string]bool{}
	if slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return t.Stage.Held() || listed(t) }) {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			var open map[string]bool
			if slices.ContainsFunc(run.Issues, listed) {
				var err error
				if open, err = c.openCrunchUIDs(ctx, run.ProjectID); err != nil {
					return err
				}
			}
			for _, t := range run.Issues {
				switch {
				case listed(t) && open[t.UID]:
					if t.Stage == model.CrunchClosed {
						reopened[t.UID] = true
					}
					continue
				case t.Stage != model.CrunchPrepared && !t.Stage.Held():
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
				// Opened again since the list: the next call sees it in there.
				if t.Stage == model.CrunchPrepared && state.Status == "open" {
					continue
				}
				states[t.UID] = state
				// An Issue another session took leaves the run open, with verify.required as it was.
				if state.Status == "open" && crunchForeign(run, t, state, g.now()) {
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
		if !read || !crunchClosedDone(state) || !t.Stage.Held() && t.Stage != model.CrunchPrepared {
			continue
		}
		if run, _, err = g.judgeClosed(ctx, run, t, state); err != nil {
			return run, err
		}
		delete(states, t.UID)
	}
	if len(states) == 0 && len(reopened) == 0 && len(merged) == 0 && len(closed) == 0 {
		return run, nil
	}
	now := g.now().UTC().Truncate(time.Second)
	return UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
		for id := range reopened {
			if t := r.Issue(id); t != nil && t.Stage == model.CrunchClosed && t.ClosedPrepared {
				if err := r.Unclose(id); err != nil {
					return err
				}
			}
		}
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
			// A close as done was judged above; one that appeared since is judged by the next call.
			if read && t.Stage == model.CrunchPrepared && !crunchClosedDone(state) {
				if err := r.Close(t.UID, "", crunchOwes(*r, *t, state, now), now); err != nil {
					return err
				}
				r.SawClose(t.UID, state.ClosedAt)
				continue
			}
			if !read || !t.Stage.Held() {
				continue
			}
			// Each move checks the stage it leaves, which is the one seen here.
			var err error
			switch {
			// A close as done was judged above; one that appeared since is judged by the next call.
			case crunchClosedDone(state):
			case state.Status != "open":
				if err = r.Close(t.UID, "", crunchOwes(*r, *t, state, now), now); err == nil {
					r.SawClose(t.UID, state.ClosedAt)
				}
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
			case crunchForeign(*r, *t, state, now):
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

// judgeClosed judges a close as done of an Issue the run holds or prepared and does what the verdict says.
func (g *Gateway) judgeClosed(ctx context.Context, run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState) (model.CrunchRun, bool, error) {
	verdict, err := g.judgeCrunchClose(ctx, run, t, state, nil)
	if err != nil {
		return run, false, err
	}
	return g.applyCrunchClose(ctx, run, t, verdict)
}

// judgeClosedAgain judges each entry whose Issue was closed anew since the close recorded on it. errCrunchUnchanged says that
// one changed while it was judged, so it is still to be judged.
func (g *Gateway) judgeClosedAgain(ctx context.Context, run model.CrunchRun) (model.CrunchRun, error) {
	for _, t := range slices.Clone(run.Issues) {
		if t.Stage != model.CrunchClosed || t.ClosedAt == nil {
			continue
		}
		var state CrunchIssueState
		again := false
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			shown, err := c.crunchShow(ctx, t.UID)
			if _, gone := errors.AsType[errNoSuchIssue](err); gone {
				return nil
			}
			if err != nil || shown.Issue.Status == "open" || derefTime(shown.Issue.ClosedAt).Equal(*t.ClosedAt) {
				return err
			}
			state, err = c.ReadCrunchIssue(ctx, t.UID)
			again = err == nil && crunchClosedDone(state)
			return err
		}); err != nil {
			return run, err
		}
		if !again {
			continue
		}
		var stale bool
		var err error
		run, stale, err = g.judgeClosed(ctx, run, t, state)
		if err == nil && stale {
			err = errCrunchUnchanged
		}
		if err != nil {
			return run, err
		}
	}
	return run, nil
}

// openCrunchUIDs are the uids of the open Issues of the Project.
func (c *Client) openCrunchUIDs(ctx context.Context, projectID int64) (map[string]bool, error) {
	open := map[string]bool{}
	err := c.eachOpenIssuePage(ctx, projectID, func(page *gen.ListIssuesResp) error {
		body := page.JSON200
		if body.Truncated && (body.NextCursor == nil || *body.NextCursor == "") {
			return errors.New("kata cut the list of open Issues off")
		}
		for _, issue := range body.Issues {
			open[issue.UID] = true
		}
		return nil
	})
	return open, err
}

// closeMergedCrunchIssue closes uid, whose finished work is merged, with commit as evidence, and takes off what handed it over:
// needs-review and the attention signal. The finished mark stays, as closed, so that a checkout that lacks the work still knows
// to wait for it. squash is what GitHub made of commit when a squash or a rebase left commit itself out of the base, and the mark
// names that from then on. done is false, with nothing written, while the Issue is another actor's, the person has asked for changes, or
// it was closed as something else. Calling it again is harmless.
func (c *Client) closeMergedCrunchIssue(ctx context.Context, uid, actor, claimant, commit, squash string, at time.Time) (done bool, err error) {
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
		// The hand-over released the claim, so one under a teammate is another session's.
		teammate, _ := shown.Issue.Metadata[teammateKey].(string)
		if owner != "" && (owner != claimant || teammate != "") || mark == nil || crunchChangesAsked(shown, mark) {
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
	if mark != nil && (!mark.Closed || squash != "" && mark.Commit != squash) {
		mark.Closed, mark.At, mark.Commit = true, at, cmp.Or(squash, mark.Commit)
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
