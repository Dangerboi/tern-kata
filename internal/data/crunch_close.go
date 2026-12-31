package data

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	gen "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The one judgement of an Issue the run holds that is closed as done, whoever finds it: `finish`, the settling of the record, or
// the end of a stopping run.

// crunchVerdict is what judgeCrunchClose says of a close.
type crunchVerdict struct {
	// ClosedAt is when the judged close was made.
	ClosedAt time.Time
	// Accepted closes the entry; else the Issue is reopened for Missing.
	Accepted bool
	// ByPerson is a close without a teammate name, which is never questioned.
	ByPerson bool
	// Owed is what the lead has to do about an accepted close.
	Owed model.CrunchOwed
	// Commit is the branch's head when the branch holds commits that are not merged, so that what depends on the Issue waits for
	// them, else the commit an accepted close of an agent names.
	Commit string
	// Missing says what a close that is not accepted lacks.
	Missing string
}

// crunchOwes is what the lead has to do about the close state reads. The person's close and another session's are only read,
// and the lead's own of an Issue it was preparing is known to it; any other it accepts.
func crunchOwes(run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState, now time.Time) model.CrunchOwed {
	closedBy := state.ClosedBy
	switch {
	case closedBy == "" || crunchOthersClose(run, t, state, now):
		return model.CrunchOwesReading
	case t.Stage == model.CrunchPrepared && (closedBy == run.LeadTeammate || slices.Contains(run.PastTeammates, closedBy)):
		return ""
	}
	return model.CrunchOwesAccept
}

// judgeCrunchClose judges the close state reads on an Issue the run holds or prepared. A close without a teammate name is the
// person's, any other an agent's: it needs a commit on the Issue's branch past its start and a test, from the close or from
// tests, and under verify.required a confirmed claim that names that commit. Not judged so are the person's close, the lead's own
// of an Issue it was preparing, and that of another session (see crunchOthersClose). It writes nothing.
func (g *Gateway) judgeCrunchClose(ctx context.Context, run model.CrunchRun, issue model.CrunchIssue, state CrunchIssueState, tests []string) (crunchVerdict, error) {
	v := crunchVerdict{ByPerson: state.ClosedBy == "", ClosedAt: state.ClosedAt, Owed: crunchOwes(run, issue, state, g.now())}
	dir := crunchDir(run, issue)
	start := cmp.Or(issue.StartCommit, issue.Base)
	head := ""
	if issue.Branch != "" {
		var err error
		if head, err = crunchResolve(ctx, dir, "refs/heads/"+issue.Branch); err != nil {
			return v, err
		}
	}
	if head != "" && start != "" {
		old, err := crunchReaches(ctx, dir, head, start)
		if err != nil {
			return v, err
		}
		if !old && !crunchInBase(ctx, run.Checkout, head) {
			v.Commit = head
		}
	}
	if v.Owed != model.CrunchOwesAccept {
		// A squash or a rebase leaves the commit out of the base for good, so a merged pull request leaves nothing to wait for.
		if issue.PR != nil && v.Commit != "" && g.crunchPRMerged(ctx, run, issue.PR.URL, v.Commit) {
			v.Commit = ""
		}
		v.Accepted = true
		return v, nil
	}
	if run.Flags.PR {
		v.Missing = "in a run with --pr the work is done when its pull request is merged, which only the run sees: leave the Issue open"
		return v, nil
	}
	sha, why, err := g.crunchCloseCommit(ctx, run, dir, issue.Branch, head, start, state.Evidence)
	if err != nil {
		return v, err
	}
	if sha == "" {
		v.Missing = why
		return v, nil
	}
	tested := len(tests) > 0 || slices.ContainsFunc(state.Evidence, func(e model.CloseEvidence) bool {
		return e.Kind == model.EvidenceTest && e.Value != ""
	})
	if !tested {
		v.Missing = "it names no test that was run (close it with `--test`)"
		return v, nil
	}
	if run.Flags.Verify || state.VerifyRequired != nil && *state.VerifyRequired {
		var claim string
		if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
			shown, err := c.crunchShow(ctx, issue.UID)
			if err == nil {
				claim, why = crunchConfirmed(run, issue, shown, sha)
			}
			return err
		}); err != nil {
			return v, err
		}
		if claim == "" {
			v.Missing = why
			return v, nil
		}
	}
	v.Accepted = true
	if v.Commit == "" {
		v.Commit = sha
	}
	return v, nil
}

// crunchCloseCommit is the commit the close names that is the Issue's work: the first of its commit evidence that passes. A
// branch deleted after its merge cannot be asked, so there a merged commit newer than the start passes.
func (g *Gateway) crunchCloseCommit(ctx context.Context, run model.CrunchRun, dir, branch, head, start string, evidence []model.CloseEvidence) (sha, why string, err error) {
	why = "the close names no commit (close it with `--commit`)"
	for _, e := range evidence {
		if e.Kind != model.EvidenceCommit {
			continue
		}
		if head == "" {
			found, err := crunchResolve(ctx, dir, e.Value+"^{commit}")
			if err != nil {
				return "", "", err
			}
			if found != "" && crunchMerged(ctx, run.Checkout, found) && crunchNewer(ctx, run.Checkout, found, start) {
				return found, "", nil
			}
			why = fmt.Sprintf("commit %s is not merged", oneLine(e.Value))
			if branch != "" {
				why = "the branch " + branch + " is gone and " + why
			}
			continue
		}
		if sha, why, err = crunchCheckCommit(ctx, dir, branch, start, e.Value); err != nil || sha != "" {
			return sha, why, err
		}
	}
	return "", why, nil
}

// crunchNewer says whether commit was made after start: not start or one before it, and not older by its date.
func crunchNewer(ctx context.Context, dir, commit, start string) bool {
	if start == "" {
		return true
	}
	old, err := crunchReaches(ctx, dir, commit, start)
	if err != nil || old {
		return false
	}
	at := func(rev string) int64 {
		out, err := crunchGit(ctx, dir, "show", "-s", "--format=%ct", rev, "--")
		if err != nil {
			return 0
		}
		sec, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		if err != nil {
			return 0
		}
		return sec
	}
	since := at(start)
	return since != 0 && at(commit) >= since
}

// crunchOthersClose says whether the close is another session's, whose work is not the run's to question: of an Issue another
// session claims, or of one the run does not hold made under a teammate the run does not know.
func crunchOthersClose(run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState, now time.Time) bool {
	return crunchForeign(run, t, state, now) || !t.Stage.Held() && !crunchKnownCloser(run, t, state)
}

// crunchKnownCloser says whether the teammate that closed the Issue is one of the run's.
func crunchKnownCloser(run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState) bool {
	return run.OwnTeammate(t, state.ClosedBy) || state.ClosedBy == state.Teammate && crunchDelegated(run, state)
}

// crunchDelegated says whether the claim is one kata-plugin made for a subagent of a lead of the run: its marks name that lead's
// session and the subagent, and the teammate is the name the plugin gives that subagent, which is the subagent's own, lower-cased,
// with a suffix. A session mark alone may be left over from before another session took the Issue over.
func crunchDelegated(run model.CrunchRun, state CrunchIssueState) bool {
	return run.OwnSession(state.Session) && crunchMadeOf(state.Teammate, state.Subagent)
}

// crunchMadeOf says whether teammate is the name kata-plugin makes for the subagent called subagent.
func crunchMadeOf(teammate, subagent string) bool {
	i := strings.LastIndex(teammate, "-")
	name := crunchTeammateOf(subagent)
	// The plugin cuts a long name so that the teammate, with its suffix, has 64 characters at most: a shorter beginning is another's.
	return i > 0 && strings.ToLower(teammate[:i]) == name[:min(len(name), 57)]
}

// crunchOutsideTeammate matches what kata-plugin does not keep of a subagent's id in its teammate name.
var crunchOutsideTeammate = regexp.MustCompile(`[^a-z0-9._-]`)

// crunchTeammateOf is the teammate name kata-plugin makes of a subagent's id, without its suffix.
func crunchTeammateOf(subagent string) string {
	name := crunchOutsideTeammate.ReplaceAllString(strings.ToLower(subagent), "-")
	return strings.TrimLeft(name, "._-")
}

// crunchTheirs says whether the claim on an Issue the run closed and that is open again is not the run's to take back: another
// session's, or the person's, which has no teammate.
func crunchTheirs(run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState, now time.Time) bool {
	return crunchForeign(run, t, state, now) || state.Owner != "" && state.Teammate == ""
}

// crunchForeign says whether the Issue is claimed by a session that is not the run's: another actor, or the run's actor under a
// teammate that is neither a lead of the run nor the Issue's subagent, on a claim no lead of the run delegated to it. Such a claim is
// left alone. It answers this for every reader of a claim or a close. While an agent of its own is being launched its name is not
// known, so no teammate of the run's actor counts as another session then. A launch counts only while its `start` shows a
// sign of life: one that died left Launching set.
func crunchForeign(run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState, now time.Time) bool {
	return state.Owner != "" && (state.Owner != run.Claimant() || !(t.Launching && crunchStarting(t, now)) && !run.OwnTeammate(t, state.Teammate) && !crunchDelegated(run, state))
}

// crunchNotOurs says whether the claim on an Issue with a pull request is not the run's: as crunchForeign while the run holds
// the claim, and as crunchTheirs once it has released it, when a claim under no teammate is the person's.
func crunchNotOurs(run model.CrunchRun, t model.CrunchIssue, state CrunchIssueState, now time.Time) bool {
	if t.Stage.Held() {
		return crunchForeign(run, t, state, now)
	}
	return crunchTheirs(run, t, state, now)
}

// crunchDir is where the Issue's branch can be read: its worktree while it is there, else the checkout it was made from.
func crunchDir(run model.CrunchRun, t model.CrunchIssue) string {
	if t.Worktree != "" {
		if info, err := os.Stat(t.Worktree); err == nil && info.IsDir() {
			return t.Worktree
		}
	}
	if t.Checkout != "" {
		return t.Checkout
	}
	return run.Checkout
}

// crunchClosedAt reports whether the run has t recorded as closed by the close made at closed.
func crunchClosedAt(t model.CrunchIssue, closed time.Time) bool {
	return t.Stage == model.CrunchClosed && t.ClosedAt != nil && t.ClosedAt.Equal(closed)
}

// applyCrunchClose does what a verdict says, in Kata first and then in the record: an accepted close ends the entry, with the
// finished mark when the close leaves a commit, and puts verify.required back; one that is not accepted reopens the Issue, claims
// one the run held again, and leaves the reason for `next`. A repeat finishes what an interrupted call left. stale says that the
// close that was judged does not stand any more, so that nothing was done.
func (g *Gateway) applyCrunchClose(ctx context.Context, run model.CrunchRun, issue model.CrunchIssue, v crunchVerdict) (updated model.CrunchRun, stale bool, err error) {
	path, err := g.crunchRunsPath()
	if err != nil {
		return run, false, err
	}
	now := g.now().UTC().Truncate(time.Second)
	taken := false
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		if v.Accepted {
			// Another drive may have refused this close, and reopened the Issue, while it was judged.
			shown, err := c.crunchShow(ctx, issue.UID)
			if err != nil {
				return err
			}
			if stale = shown.Issue.Status == "open" || !derefTime(shown.Issue.ClosedAt).Equal(v.ClosedAt); stale {
				return nil
			}
			if v.Commit != "" {
				mark := CrunchMark{Commit: v.Commit, Branch: issue.Branch, Checkout: issue.Checkout, At: now, Closed: true}
				if err := c.MarkCrunchFinished(ctx, issue.UID, run.Actor, mark); err != nil {
					return err
				}
			}
			return restoreCrunchVerify(ctx, c, run.Actor, issue)
		}
		// Only the close that was judged is reopened: a later one, such as the person's, stands. An open Issue is what an
		// interrupted call left.
		judged := func() (*gen.ShowIssueResponseBody, error) {
			shown, err := c.crunchShow(ctx, issue.UID)
			if err != nil || shown.Issue.Status == "open" {
				return shown, err
			}
			// Nor is one that was accepted while it was judged here: `finish --test` names tests that this verdict had not.
			recorded, _, err := findCrunchRun(path, run.IssueUID)
			t := recorded.Issue(issue.UID)
			stale = !derefTime(shown.Issue.ClosedAt).Equal(v.ClosedAt) ||
				t != nil && crunchClosedAt(*t, v.ClosedAt) && !crunchClosedAt(issue, v.ClosedAt)
			return shown, err
		}
		if _, err := judged(); err != nil || stale {
			return err
		}
		// The mark goes first: an open Issue that keeps it would read as finished. An open pull request keeps it.
		if issue.Stage != model.CrunchMerging {
			if err := c.ClearCrunchFinished(ctx, issue.UID, run.Actor); err != nil {
				return err
			}
		}
		shown, err := judged()
		if err != nil || stale {
			return err
		}
		if shown.Issue.Status != "open" {
			if err := c.ReopenCrunchIssue(ctx, shown, run.Actor); err != nil {
				return err
			}
		}
		// Nobody holds a prepared Issue: the claim its closer may have left goes, or the plan would leave it out as owned.
		if issue.Stage == model.CrunchPrepared || issue.ClosedPrepared {
			return c.ReleaseCrunchIssue(ctx, issue.UID, run.Claimant())
		}
		// The close may have dropped the claim.
		claimed, owner, err := c.ClaimCrunchIssue(ctx, issue.UID, run.Claimant())
		if err != nil {
			return err
		}
		taken = !claimed && owner != "" && owner != run.Claimant()
		if !claimed && owner == run.Claimant() {
			state, err := c.ReadCrunchIssue(ctx, issue.UID)
			if err != nil {
				return err
			}
			taken = crunchForeign(run, issue, state, g.now())
		}
		if taken {
			return restoreCrunchVerify(ctx, c, run.Actor, issue)
		}
		return c.SetCrunchTeammate(ctx, issue.UID, run.Claimant(), run.LeadTeammate)
	}); err != nil {
		return run, false, err
	}
	if stale {
		return run, true, nil
	}
	updated, err = UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		t := r.Issue(issue.UID)
		// A closed entry is judged again for another close, and refused when its lead does not accept the work.
		closedAgain := t != nil && t.Stage == model.CrunchClosed && (!v.Accepted || t.ClosedAt == nil || !t.ClosedAt.Equal(v.ClosedAt))
		switch {
		case t == nil || t.Stage != model.CrunchPrepared && !t.Stage.Held() && !closedAgain:
			// Another caller applied it already.
			return nil
		case v.Accepted && closedAgain:
			return r.CloseAgain(issue.UID, v.Commit, v.Owed, v.ClosedAt)
		case v.Accepted:
			if err := r.Close(issue.UID, v.Commit, v.Owed, now); err != nil {
				return err
			}
			r.SawClose(issue.UID, v.ClosedAt)
			return nil
		case taken:
			return r.Pass(issue.UID, now)
		case t.Stage == model.CrunchClosed && t.ClosedPrepared:
			if err := r.Unclose(issue.UID); err != nil || r.Issue(issue.UID) == nil {
				return err
			}
			return r.RefusePrepared(issue.UID, v.Missing, v.ClosedAt)
		case t.Stage == model.CrunchPrepared:
			return r.RefusePrepared(issue.UID, v.Missing, v.ClosedAt)
		default:
			// The branch's commits stay on the entry, so that what comes after still waits for them. One with a pull request
			// keeps the commit it pushed.
			if t.Stage != model.CrunchMerging {
				t.Commit = cmp.Or(v.Commit, t.Commit)
			}
			return r.Reopen(issue.UID, v.Missing, v.ClosedAt)
		}
	})
	if err != nil {
		return run, false, err
	}
	return updated, false, nil
}
