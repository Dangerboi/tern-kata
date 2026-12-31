package data

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// lookAtCrunch takes the due looks at the Issues being worked and returns the run as saved. An Issue whose worktree cannot be
// read is not looked at: nobody is called stuck on a guess.
func (g *Gateway) lookAtCrunch(ctx context.Context, path string, run model.CrunchRun) (model.CrunchRun, error) {
	now := g.now().UTC().Truncate(time.Second)
	var due []model.CrunchIssue
	for _, t := range run.Issues {
		// An agent with a terminal of its own goes on when its lead is replaced; a subagent does not.
		if run.Work(&t) != model.CrunchAtRest && t.Stage != model.CrunchClaiming && t.Worktree != "" && !run.LeftBehind(&t) && t.LookDue(now) {
			due = append(due, t)
		}
	}
	if len(due) == 0 {
		return run, nil
	}
	work := make(map[string]string, len(due))
	reported := make(map[string]string, len(due))
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		for _, t := range due {
			tree, err := crunchWorkMark(ctx, t)
			if err != nil {
				continue
			}
			shown, err := c.crunchShow(ctx, t.UID)
			if err != nil {
				return err
			}
			if n := len(shown.Comments); n > 0 {
				tree += " " + shown.Comments[n-1].UID
			}
			// Others may have commented on the Issue since the agent reported.
			for _, comment := range slices.Backward(shown.Comments) {
				if crunchReport(run, t, comment) {
					reported[t.UID] = comment.UID
					break
				}
			}
			work[t.UID] = tree
		}
		return nil
	}); err != nil {
		return run, err
	}
	if len(work) == 0 {
		return run, nil
	}
	saved, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		changed := false
		for _, was := range due {
			t, mark := r.Issue(was.UID), work[was.UID]
			// Another drive's look, and work that moved on meanwhile, are left as they are.
			if mark == "" || r.State == model.CrunchPaused || t == nil || t.Stage != was.Stage || t.Worktree != was.Worktree || !t.LookDue(now) {
				continue
			}
			t.Look(mark, now)
			t.Progress.Report = reported[was.UID]
			changed = true
		}
		if !changed {
			return errCrunchUnchanged
		}
		return nil
	})
	if errors.Is(err, errCrunchUnchanged) || errors.Is(err, ErrNoCrunchRun) {
		return run, nil
	}
	if err != nil {
		return run, err
	}
	return saved, nil
}

// crunchReport says whether a comment is one the Issue's agent wrote: made since the work began, under the name of an agent of
// its own in a run with full agents, else under a teammate that is none of a lead's, the confirmer's and the run's own. A
// person's comment names none.
func crunchReport(run model.CrunchRun, t model.CrunchIssue, comment g.CommentOut) bool {
	by := commentTeammate(comment)
	if by == "" || t.StartedAt == nil || comment.CreatedAt.Before(*t.StartedAt) {
		return false
	}
	// What it wrote before the lead was told to mend the pull request says nothing of the mend.
	if p := t.Progress; run.Mending(&t) && p.MendAt != nil && comment.CreatedAt.Before(*p.MendAt) {
		return false
	}
	if run.Flags.FullAgents {
		return slices.Contains(t.Teammates, by)
	}
	return by != crunchTeammate && by != run.LeadTeammate && !slices.Contains(run.PastTeammates, by) && by != t.Confirmer
}

// crunchWorkMark stands for what the worktree of t shows: its branch's head and each changed file with its time and size.
func crunchWorkMark(ctx context.Context, t model.CrunchIssue) (string, error) {
	head, err := crunchResolve(ctx, t.Worktree, "refs/heads/"+t.Branch)
	if err != nil {
		return "", err
	}
	out, err := crunchGit(ctx, t.Worktree, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, _ = io.WriteString(hash, head)
	for entry := range strings.SplitSeq(out, "\x00") {
		// Two letters of status, a space, the path.
		if len(entry) < 4 {
			continue
		}
		info, err := os.Lstat(filepath.Join(t.Worktree, filepath.FromSlash(entry[3:])))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(hash, "\x00%s", entry)
		case err != nil:
			return "", err
		default:
			fmt.Fprintf(hash, "\x00%s %d %d", entry, info.ModTime().UnixNano(), info.Size())
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// crunchActivity records that an agent did something. It comes from the omp extension, often: it asks no daemon, does not count as
// the lead being here, and writes the record at most once a minute for each agent. An agent the run does not know changes nothing.
func (g *Gateway) crunchActivity(cmd model.CrunchLeadCall) model.CrunchLeadAnswered {
	var out model.CrunchLeadAnswered
	path, err := g.crunchRunsPath()
	if err == nil {
		now := g.now().UTC().Truncate(time.Second)
		_, err = UpdateCrunchRun(path, cmd.RunUID, func(r *model.CrunchRun) error {
			// An agent with a terminal of its own learns here who leads now: its environment names the lead that started it.
			if r.Flags.FullAgents {
				out.Text = r.LeadAddress
			}
			if t := r.AgentIssue(cmd.Agent); t == nil || !t.Active(cmd.Running, now) {
				return errCrunchUnchanged
			}
			return nil
		})
	}
	if !errors.Is(err, errCrunchUnchanged) && !errors.Is(err, ErrNoCrunchRun) {
		out.Err = err
	}
	return out
}

// recover uses up the one recovery of the agent on an Issue and says how to go about it.
func (c *crunchCall) recover() (string, error) {
	if err := c.settle(); err != nil {
		return "", err
	}
	t, err := c.entry()
	if err != nil {
		return "", err
	}
	switch {
	case t.Stage != model.CrunchWorking && !c.run.Mending(&t) || t.Worktree == "" || t.AwaitsPR():
		return "", fmt.Errorf("%s is %s with no agent at work, so there is nothing to recover", t.Ref, t.Stage)
	case c.run.LeftBehind(&t):
		again := ""
		if t.Stage == model.CrunchMerging {
			again = " --again"
		}
		return "", fmt.Errorf("the agent on %s stopped with the earlier lead: run `%s start %s%s`", t.Ref, crunchLeadCmd, t.Ref, again)
	case c.run.State == model.CrunchPaused:
		return "", fmt.Errorf("the run is paused, so it starts nothing; recover %s after it is resumed", t.Ref)
	case c.run.Work(&t) != model.CrunchStuck:
		return "", fmt.Errorf("%s shows progress, or its agent has reported, so it is not stuck: its one recovery is kept", t.Ref)
	case t.Recovered():
		return "", fmt.Errorf("%s had its one recovery: stop its agent and run `%s hand-over %s --message \"<why>\"`", t.Ref, crunchLeadCmd, t.Ref)
	}
	var running map[string]model.AgentEntry
	if c.run.Flags.FullAgents {
		if running, err = c.g.crunchAgents(c.ctx, c.run); err != nil {
			return "", err
		}
	}
	if e, ok := running[t.UID]; ok {
		if held := c.g.crunchHeldAtStart(c.ctx, e); held != "" {
			return "", fmt.Errorf("%s is not stuck: %s. Its one recovery is kept", t.Ref, held)
		}
	}
	if err := c.update(func(r *model.CrunchRun) error { return r.Recover(t.UID) }); err != nil {
		return "", err
	}
	if c.run.Flags.FullAgents {
		again := ""
		if t.Stage == model.CrunchMerging {
			again = " --again"
		}
		anew := fmt.Sprintf("`%s start %s%s --brief-file F`, which goes on from the commits and changes in its worktree", crunchLeadCmd, t.Ref, again)
		if e, ok := running[t.UID]; ok {
			return fmt.Sprintf("This is the one recovery of %s. Tell its agent to go on (%s). If it does not answer, ask the person to close its terminal; once it is gone, run %s.\n",
				t.Ref, crunchAgentWhere(e), anew), nil
		}
		return fmt.Sprintf("This is the one recovery of %s. Its agent no longer runs: run %s.\n", t.Ref, anew), nil
	}
	// `verify.required` may be from before the run, which the brief has to tell all the same.
	var state CrunchIssueState
	if err := c.kata(func(ctx context.Context, k *Client) (err error) {
		state, err = k.ReadCrunchIssue(ctx, t.UID)
		return err
	}); err != nil {
		return "", err
	}
	verify := c.run.Flags.Verify || state.VerifyRequired != nil && *state.VerifyRequired
	_, brief, _ := strings.Cut(crunchBrief(c.run, t, t.Worktree, verify, t.Reopened), "\n")
	words := crunchWordsFor(c.run)
	if words.anew != "" {
		brief = words.anew + "\n\n" + brief
	}
	return fmt.Sprintf("This is the one recovery of %s. If "+words.seen+" shows its subagent alive, tell it to go on ("+words.write+"). "+
		"If it is gone or does not answer, stop it and start a new background subagent in the same worktree, which goes on from the commits and changes there:\n\n%s",
		t.Ref, t.Agent, t.Agent, brief), nil
}

// stuckStep prints what to do about the agents that show no progress.
func (c *crunchCall) stuckStep(stuck []model.CrunchLeft, number func(string, ...any), b *strings.Builder) {
	if c.run.Flags.FullAgents {
		c.stuckAgentsStep(stuck, number, b)
		return
	}
	number("Look at these, which show no progress. A subagent started again under the same name has `-2` after it:")
	for _, s := range stuck {
		t := c.run.Issue(s.UID)
		if t == nil {
			continue
		}
		if t.Recovered() {
			fmt.Fprintf(b, "   - %s: %s. "+crunchWordsFor(c.run).stop+", then `%s hand-over %s --message \"<why>\"`; its branch %s is kept.\n",
				t.Ref, s.Why, t.Agent, crunchLeadCmd, t.Ref, codeSpan(t.Branch))
			continue
		}
		fmt.Fprintf(b, "   - %s: %s. See what it does with "+crunchWordsFor(c.run).seen+". If it is stuck, run `%s recover %s`.\n",
			t.Ref, s.Why, t.Agent, crunchLeadCmd, t.Ref)
	}
}

// stuckAgentsStep is stuckStep for agents with terminals of their own. One whose terminal is gone is not stuck but gone,
// which `next` says by itself.
func (c *crunchCall) stuckAgentsStep(stuck []model.CrunchLeft, number func(string, ...any), b *strings.Builder) {
	running, err := c.g.crunchAgents(c.ctx, c.run)
	number("Look at these, which show no progress:")
	if err != nil {
		fmt.Fprintf(b, "   Whether their agents still run is not known: %v\n", err)
	}
	for _, s := range stuck {
		t := c.run.Issue(s.UID)
		if t == nil {
			continue
		}
		where := "see its terminal"
		if e, ok := running[s.UID]; ok {
			where = crunchAgentWhere(e)
			if held := c.g.crunchHeldAtStart(c.ctx, e); held != "" {
				fmt.Fprintf(b, "   - %s: %s, %s. Ask the person to answer it in that terminal. No recovery is used up; if they will not, have them close it, then run `%s hand-over %s --message \"<why>\"`.\n",
					t.Ref, held, where, crunchLeadCmd, t.Ref)
				continue
			}
		}
		if t.Recovered() {
			fmt.Fprintf(b, "   - %s: %s. Tell its agent to stop (%s), then `%s hand-over %s --message \"<why>\"`; its branch %s is kept.\n",
				t.Ref, s.Why, where, crunchLeadCmd, t.Ref, codeSpan(t.Branch))
			continue
		}
		fmt.Fprintf(b, "   - %s: %s. Ask its agent what it does (%s). If it is stuck, run `%s recover %s`.\n", t.Ref, s.Why, where, crunchLeadCmd, t.Ref)
	}
}

// crunchAgentsCheck is what `state` says about the subagents, which a lead reads after a compaction. Agents with terminals
// of their own are listed with where they are instead.
func crunchAgentsCheck(run model.CrunchRun) string {
	if run.Flags.FullAgents {
		return ""
	}
	var here []string
	for _, t := range run.Issues {
		if t.Stage == model.CrunchWorking && t.Worktree != "" && !t.AwaitsPR() && !crunchInherited(run, t) {
			here = append(here, t.Agent)
		}
	}
	gone := slices.ContainsFunc(run.Issues, func(t model.CrunchIssue) bool { return crunchInherited(run, t) })
	var b strings.Builder
	if len(here) > 0 {
		fmt.Fprintf(&b, "\nBefore you start anything, check which of these subagents still run (%s): %s. Start none a second time. For one that stopped without a report, `%s start <ref> --again` prints its brief again.\n",
			fmt.Sprintf(crunchWordsFor(run).seen, "<name>"), strings.Join(here, ", "), crunchLeadCmd)
	}
	if gone {
		fmt.Fprintf(&b, "\nSubagents of the earlier lead stopped with it; `%s next` says how their work goes on.\n", crunchLeadCmd)
	}
	return b.String()
}
