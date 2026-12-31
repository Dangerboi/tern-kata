package data

import (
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
	var blockers map[string][]crunchBlocker
	err = g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		found, open, err := c.crunchCandidates(ctx, run.ProjectID, teams)
		if err != nil {
			return err
		}
		if blockers, err = c.crunchClosedBlockers(ctx, run.ProjectID, open); err != nil {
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
			if !merged(blocker.Commit, blocker.PRURL) {
				candidates[i].Unmerged = append(candidates[i].Unmerged, blocker.Ref)
			}
		}
	}
	return candidates, nil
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

	// merged are closed entries whose commit no longer holds dependents up, handed finished work that is now to be closed.
	merged, handed := map[string]string{}, map[string]string{}
	for _, t := range run.Issues {
		done := t.Stage == model.CrunchClosed || t.Stage == model.CrunchHanded && t.Finished
		if !done || t.Commit == "" {
			continue
		}
		var prURL string
		if t.PR != nil {
			prURL = t.PR.URL
		}
		if !crunchMerged(ctx, run.Checkout, t.Commit) && !g.crunchPRMerged(ctx, run, prURL, t.Commit) {
			continue
		}
		if t.Stage == model.CrunchClosed {
			merged[t.UID] = t.Commit
		} else {
			handed[t.UID] = t.Commit
		}
	}
	closed := map[string]bool{}
	if len(handed) > 0 {
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			for uid, commit := range handed {
				done, err := c.closeMergedCrunchIssue(ctx, uid, run.Actor, commit)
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
				if state.Status == "open" && state.Owner != "" && state.Owner != run.Actor {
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
	if len(states) == 0 && len(merged) == 0 && len(closed) == 0 {
		return run, nil
	}
	now := g.now().UTC().Truncate(time.Second)
	return UpdateCrunchRun(path, uid, func(r *model.CrunchRun) error {
		// A lead that has just been at work may be between its record of a claim and the claim itself.
		claiming := r.LeadSeen != nil && now.Sub(*r.LeadSeen) < model.TeamPendingMaxAge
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
				continue
			}
			state, read := states[t.UID]
			if !read || !t.Stage.Held() {
				continue
			}
			// Each move checks the stage it leaves, which is the one seen here.
			var err error
			switch {
			case state.Status != "open":
				// Its own agent closes an Issue before `finish` checks the close, and may have to reopen it.
				if t.Stage != model.CrunchWorking || t.Closer != model.CrunchAgentCloses || state.ClosedReason != string(model.ReasonDone) {
					err = r.Close(t.UID, "", now)
				}
			case t.Stage == model.CrunchClaiming:
				switch {
				case claiming:
				case state.Owner == r.Actor:
					err = r.Begin(t.UID, model.CrunchBegin{}, now)
				default:
					err = r.Unclaim(t.UID)
				}
			case state.Owner != "" && state.Owner != r.Actor:
				err = r.Pass(t.UID, now)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// closeMergedCrunchIssue closes uid, whose finished work is merged, with commit as evidence, and takes off what handed it over:
// the finished mark, needs-review and the attention signal. done is false, with nothing written, while the Issue is another
// actor's, the person has asked for changes, or it was closed as something else. Calling it again is harmless.
func (c *Client) closeMergedCrunchIssue(ctx context.Context, uid, actor, commit string) (done bool, err error) {
	shown, err := c.crunchShow(ctx, uid)
	if _, gone := errors.AsType[errNoSuchIssue](err); gone {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if shown.Issue.Status == "open" {
		mark := crunchMark(shown.Issue.Metadata)
		owner := derefString(shown.Issue.Owner)
		if owner != "" && owner != actor || mark == nil || crunchChangesAsked(shown, mark) {
			return false, nil
		}
		if err := c.CloseCrunchIssue(ctx, uid, actor, []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: commit}}); err != nil {
			return false, err
		}
	} else if derefString(shown.Issue.ClosedReason) != string(model.ReasonDone) {
		return false, nil
	}
	patch := map[string]any{crunchFinishedKey: nil, model.WorkAttentionKey: nil, model.WorkAttentionMsgKey: nil}
	if url, _ := shown.Issue.Metadata[model.WorkPRURLKey].(string); url != "" {
		patch[model.WorkPRStateKey] = "merged"
	}
	if err := c.patchCrunch(ctx, uid, actor, patch); err != nil {
		return false, err
	}
	if _, _, err := c.updateLabels(ctx, shown.Issue.ProjectID, uid, actor, nil, []string{needsReviewLabel}); err != nil {
		return false, daemonError(err)
	}
	return true, nil
}
