package data

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The one judgement of an Issue the run holds that is closed as done, whoever finds it: `finish`, the settling of the record, or
// the end of a stopping run.

// crunchVerdict is what judgeCrunchClose says of a close.
type crunchVerdict struct {
	// Accepted closes the entry; else the Issue is reopened for Missing.
	Accepted bool
	// ByPerson is a close without a teammate name, which is never questioned.
	ByPerson bool
	// Commit is the branch's head when the branch holds commits that are not merged, so that what depends on the Issue waits for
	// them, else the commit an accepted close of an agent names.
	Commit string
	// Missing says what a close that is not accepted lacks.
	Missing string
}

// judgeCrunchClose judges the close state reads on an Issue the run holds. A close without a teammate name is the person's. An
// agent's needs a commit on the Issue's branch past its start and a test, from the close or from tests, and under
// verify.required a confirmed claim that names that commit. It writes nothing.
func (g *Gateway) judgeCrunchClose(ctx context.Context, run model.CrunchRun, issue model.CrunchIssue, state CrunchIssueState, tests []string) (crunchVerdict, error) {
	v := crunchVerdict{ByPerson: state.ClosedBy == ""}
	// Another actor that took the Issue closed it as its own work, which is not the run's to question.
	v.ByPerson = v.ByPerson || state.Owner != "" && state.Owner != run.Claimant()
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
	if v.ByPerson {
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
			if found != "" && crunchMerged(ctx, run.Checkout, found) && !strings.HasPrefix(start, found) {
				return found, "", nil
			}
			why = fmt.Sprintf("the branch %s is gone and commit %s is not merged", branch, oneLine(e.Value))
			continue
		}
		if sha, why, err = crunchCheckCommit(ctx, dir, branch, start, e.Value); err != nil || sha != "" {
			return sha, why, err
		}
	}
	return "", why, nil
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

// applyCrunchClose does what a verdict says, in Kata first and then in the record: an accepted close ends the entry, with the
// finished mark when the close leaves a commit, and puts verify.required back; one that is not accepted reopens and claims the
// Issue again and leaves it being worked, with the reason for `next`. A repeat finishes what an interrupted call left.
func (g *Gateway) applyCrunchClose(ctx context.Context, run model.CrunchRun, issue model.CrunchIssue, v crunchVerdict) (model.CrunchRun, error) {
	path, err := g.crunchRunsPath()
	if err != nil {
		return run, err
	}
	now := g.now().UTC().Truncate(time.Second)
	taken := false
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		if v.Accepted {
			if v.Commit != "" {
				mark := CrunchMark{Commit: v.Commit, Branch: issue.Branch, Checkout: issue.Checkout, At: now, Closed: true}
				if err := c.MarkCrunchFinished(ctx, issue.UID, run.Actor, mark); err != nil {
					return err
				}
			}
			return restoreCrunchVerify(ctx, c, run.Actor, issue)
		}
		// The mark goes first: an open Issue that keeps it would read as finished.
		if err := c.ClearCrunchFinished(ctx, issue.UID, run.Actor); err != nil {
			return err
		}
		if err := c.ReopenCrunchIssue(ctx, issue.UID, run.Actor); err != nil {
			return err
		}
		// The close may have dropped the claim.
		claimed, owner, err := c.ClaimCrunchIssue(ctx, issue.UID, run.Claimant())
		if err != nil {
			return err
		}
		taken = !claimed && owner != "" && owner != run.Claimant()
		if taken {
			return restoreCrunchVerify(ctx, c, run.Actor, issue)
		}
		return c.SetCrunchTeammate(ctx, issue.UID, run.Claimant(), run.LeadTeammate)
	}); err != nil {
		return run, err
	}
	updated, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		switch t := r.Issue(issue.UID); {
		case t == nil || !t.Stage.Held():
			// Another caller applied it already.
			return nil
		case v.Accepted:
			return r.Close(issue.UID, v.Commit, now)
		case taken:
			return r.Pass(issue.UID, now)
		default:
			// The branch's commits stay on the entry, so that what comes after still waits for them.
			t.Commit = cmp.Or(v.Commit, t.Commit)
			return r.Reopen(issue.UID, v.Missing)
		}
	})
	if err != nil {
		return run, err
	}
	return updated, nil
}
