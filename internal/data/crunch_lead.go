package data

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/providererror"
)

// The commands of a Crunch run's lead (`tern-kata crunch-lead`). Each answers with plain text the lead acts on. A command that
// writes to Kata and to the record does it in the order that a repeat of the command can finish what an interrupted one left.

var errCrunchOver = errors.New("that Crunch run has ended, or this machine has no record of it: nothing was changed, and there is nothing left for its lead to do")

// crunchCall is one lead command under way. run is the record as last read or written.
type crunchCall struct {
	g         *Gateway
	ctx       context.Context
	cmd       model.CrunchLeadCall
	file      string
	workspace string
	run       model.CrunchRun
	// agent is the running agent an Issue set aside goes on with, in a run with full agents.
	agent *model.AgentEntry
}

func (g *Gateway) crunchLead(ctx context.Context, cmd model.CrunchLeadCall) model.CrunchLeadAnswered {
	var out model.CrunchLeadAnswered
	if cmd.Verb == model.CrunchLeadActivity {
		return g.crunchActivity(cmd)
	}
	c, err := g.newCrunchCall(ctx, cmd)
	if err == nil {
		switch cmd.Verb {
		case model.CrunchLeadState:
			out.Text, out.Plan, err = c.state()
		case model.CrunchLeadNext:
			out.Text, out.Plan, err = c.next()
		case model.CrunchLeadPrepared:
			out.Text, err = c.prepared()
		case model.CrunchLeadQuestion:
			out.Text, err = c.question()
		case model.CrunchLeadHold:
			out.Text, err = c.hold()
		case model.CrunchLeadAsked:
			out.Text, err = c.asked()
		case model.CrunchLeadAnswer:
			out.Text, err = c.answer()
		case model.CrunchLeadStart:
			out.Text, err = c.start()
		case model.CrunchLeadPR:
			out.Text, err = c.pr()
		case model.CrunchLeadFinish:
			out.Text, err = c.finish()
		case model.CrunchLeadFail:
			out.Text, err = c.fail()
		case model.CrunchLeadHandOver:
			out.Text, err = c.handOver()
		case model.CrunchLeadProviderError:
			out.Text, err = c.providerError()
		case model.CrunchLeadRecover:
			out.Text, err = c.recover()
		default:
			err = fmt.Errorf("crunch-lead has no command %q", cmd.Verb)
		}
		out.Run = c.run
	}
	if errors.Is(err, ErrNoCrunchRun) {
		err = errCrunchOver
	}
	out.Err = err
	return out
}

// newCrunchCall finds the run, notes that its lead was here, and refuses when another daemon is in use than the run's.
func (g *Gateway) newCrunchCall(ctx context.Context, cmd model.CrunchLeadCall) (*crunchCall, error) {
	if cmd.Worker != "" && cmd.Verb != model.CrunchLeadProviderError && cmd.Verb != model.CrunchLeadActivity {
		return nil, fmt.Errorf("`crunch-lead %s` is for the run's lead: an agent of the run reports by a comment on its Issue and a message to the lead", cmd.Verb)
	}
	if cmd.RunUID == "" {
		return nil, errors.New("crunch-lead works only in the session of a Crunch lead, where TERN_KATA_CRUNCH names the run")
	}
	state, err := g.stateDir()
	if err != nil {
		return nil, err
	}
	c := &crunchCall{g: g, ctx: ctx, cmd: cmd, file: CrunchFile(state)}
	now := g.now()
	if err := c.update(func(r *model.CrunchRun) error {
		// A worker's report says nothing about the lead.
		if cmd.Worker == "" {
			r.LeadSeen = &now
		}
		return nil
	}); err != nil {
		return nil, err
	}
	c.workspace = cmp.Or(cmd.Workspace, c.run.Checkout)
	// A provider error is recorded without asking Kata, so it needs no daemon.
	if cmd.Verb != model.CrunchLeadProviderError && c.run.DaemonUID != "" {
		if uid, _ := g.CurrentDaemon(ctx, c.workspace); uid != "" && uid != c.run.DaemonUID {
			return nil, fmt.Errorf("this run was started on the kata daemon %s: switch back to it, then run the command again", cmp.Or(c.run.DaemonName, c.run.DaemonUID))
		}
	}
	return c, nil
}

func (c *crunchCall) update(change func(*model.CrunchRun) error) error {
	run, err := UpdateCrunchRun(c.file, c.cmd.RunUID, change)
	if err == nil {
		c.run = run
	}
	return err
}

// fresh is the record as it is now, for trying a move before anything is written to Kata.
func (c *crunchCall) fresh() (model.CrunchRun, error) {
	runs, err := ReadCrunchRuns(c.file)
	if err != nil {
		return model.CrunchRun{}, err
	}
	i := slices.IndexFunc(runs, func(r model.CrunchRun) bool { return r.IssueUID == c.cmd.RunUID })
	if i < 0 {
		return model.CrunchRun{}, ErrNoCrunchRun
	}
	return runs[i], nil
}

func (c *crunchCall) kata(fn func(context.Context, *Client) error) error {
	_, err := c.g.call(c.ctx, c.workspace, func(ctx context.Context, k *Client) (model.Msg, error) {
		return nil, fn(ctx, k)
	})
	return err
}

// settle brings the record in line with Kata and git, which every plan starts from.
func (c *crunchCall) settle() error {
	run, err := c.g.settleCrunch(c.ctx, c.cmd.RunUID)
	if err == nil {
		c.run = run
	}
	return err
}

func (c *crunchCall) plan() ([]model.CrunchCandidate, model.CrunchPlan, error) {
	issues, err := c.g.crunchIssues(c.ctx, c.run)
	if err != nil {
		return nil, model.CrunchPlan{}, err
	}
	return issues, model.PlanCrunch(c.run, issues), nil
}

// ref is the Issue the command names, as a full ref of the run's Project.
func (c *crunchCall) ref() (string, error) {
	ref := strings.TrimSpace(c.cmd.Ref)
	project, short, found := strings.Cut(ref, "#")
	if !found {
		project, short = c.run.Project, ref
	}
	if short == "" {
		return "", errors.New("name the Issue, as in `demo#ab12`")
	}
	if !strings.EqualFold(project, c.run.Project) {
		return "", fmt.Errorf("%s is in another Project: this run works the Issues of %s only", oneLine(ref), c.run.Project)
	}
	return c.run.Project + "#" + short, nil
}

// entry is the record's entry for the Issue the command names.
func (c *crunchCall) entry() (model.CrunchIssue, error) {
	ref, err := c.ref()
	if err != nil {
		return model.CrunchIssue{}, err
	}
	i := slices.IndexFunc(c.run.Issues, func(t model.CrunchIssue) bool { return strings.EqualFold(t.Ref, ref) })
	if i < 0 {
		return model.CrunchIssue{}, fmt.Errorf("the run has not prepared %s; `tern-kata crunch-lead next` says what to do", oneLine(ref))
	}
	return c.run.Issues[i], nil
}

// find is the Issue the command names, from the record or else from Kata's open Issues.
func (c *crunchCall) find() (uid, ref, title string, err error) {
	if ref, err = c.ref(); err != nil {
		return "", "", "", err
	}
	if i := slices.IndexFunc(c.run.Issues, func(t model.CrunchIssue) bool { return strings.EqualFold(t.Ref, ref) }); i >= 0 {
		t := c.run.Issues[i]
		return t.UID, t.Ref, t.Title, nil
	}
	issues, err := c.g.crunchIssues(c.ctx, c.run)
	if err != nil {
		return "", "", "", err
	}
	i := slices.IndexFunc(issues, func(issue model.CrunchCandidate) bool { return strings.EqualFold(issue.Ref, ref) })
	switch {
	case i < 0:
		return "", "", "", fmt.Errorf("the Project %s has no open Issue %s", c.run.Project, oneLine(ref))
	case issues[i].RunIssue:
		return "", "", "", fmt.Errorf("%s is the Issue of a Crunch run, which nobody works on", issues[i].Ref)
	}
	return issues[i].UID, issues[i].Ref, issues[i].Title, nil
}

func crunchTold(r *model.CrunchRun, uid string) {
	if t := r.Issue(uid); t != nil {
		t.LeadTold = true
	}
}

// crunchInherited reports whether another lead started the work on t, whose subagent this lead therefore does not have.
func crunchInherited(run model.CrunchRun, t model.CrunchIssue) bool {
	return t.Stage == model.CrunchWorking && t.LeadBlock != "" && t.LeadBlock != run.LeadBlock
}

// restoreCrunchVerify puts `verify.required` back on an Issue that leaves the run open. VerifyBefore is set only when the run set
// the key, on an Issue that had it false or not at all, which read the same, so it is removed.
func restoreCrunchVerify(ctx context.Context, k *Client, actor string, t model.CrunchIssue) error {
	if t.VerifyBefore == nil {
		return nil
	}
	var was *bool
	if *t.VerifyBefore {
		was = t.VerifyBefore
	}
	return k.SetCrunchVerify(ctx, t.UID, actor, was)
}

const crunchLeadCmd = "tern-kata crunch-lead"

func crunchStateLine(run model.CrunchRun) string {
	switch run.State {
	case model.CrunchPaused:
		line := fmt.Sprintf("The run on %s is paused (%s", run.IssueRef, run.Pause)
		if run.PauseNote != "" {
			line += ": " + oneLine(run.PauseNote)
		}
		return line + "). Start and prepare nothing; subagents that are running finish, and you report on each."
	case model.CrunchStopping:
		return fmt.Sprintf("The run on %s is stopping. Start and prepare nothing; subagents that are running finish, and you report on each.", run.IssueRef)
	}
	return fmt.Sprintf("The run on %s is running.", run.IssueRef)
}

func (c *crunchCall) state() (string, model.CrunchPlan, error) {
	_, plan, planErr := c.plan()
	var agents map[string]model.AgentEntry
	var agentsErr error
	if c.run.Flags.FullAgents {
		agents, agentsErr = c.g.crunchAgents(c.ctx, c.run)
	}
	var b strings.Builder
	b.WriteString(crunchStateLine(c.run) + "\n\n" + model.CrunchFlagsText(c.run.Flags) + "\n")
	if len(c.run.Issues) > 0 {
		b.WriteString("\nIssues of the run:\n")
		for _, t := range c.run.Issues {
			fmt.Fprintf(&b, "- %s %s", t.Ref, t.Stage)
			if t.Stage.Held() && t.Worktree != "" {
				who := "subagent " + t.Agent
				if c.run.Flags.FullAgents {
					e, runs := agents[t.UID]
					switch {
					case agentsErr != nil:
						who = "agent " + t.Agent + ", whether it runs is not known"
					case runs:
						who = "agent " + t.Agent + " running in " + crunchAgentWhere(e)
					default:
						who = "agent " + t.Agent + ", whose terminal is gone"
					}
				}
				fmt.Fprintf(&b, ", worktree %s, branch %s, %s", t.Worktree, t.Branch, who)
			}
			if t.Reason != "" {
				b.WriteString(": " + oneLine(t.Reason))
			}
			b.WriteByte('\n')
		}
	}
	open := false
	for _, q := range c.run.Questions {
		if q.State != model.CrunchWaiting {
			continue
		}
		if !open {
			b.WriteString("\nOpen questions:\n")
			open = true
		}
		fmt.Fprintf(&b, "- %s on %s (in %d forms so far): %s\n", q.ID, q.IssueRef, q.Asked, oneLine(q.Text))
	}
	if planErr != nil {
		fmt.Fprintf(&b, "\nWhat is left could not be read from Kata: %v\n", planErr)
	} else {
		fmt.Fprintf(&b, "\nLeft: %d to prepare, %d to start, %d being worked.\n", len(plan.Prepare), len(plan.Start), len(plan.Working))
		for _, w := range plan.Waiting {
			fmt.Fprintf(&b, "- %s: %s\n", w.Ref, oneLine(w.Why))
		}
	}
	b.WriteString(crunchAgentsCheck(c.run))
	fmt.Fprintf(&b, "\nRun `%s next` for what to do.\n", crunchLeadCmd)
	return b.String(), plan, nil
}

// releaseInherited lets go of the Issues an earlier lead started and did nothing on: no commit, no change in the worktree. It
// returns their refs. One whose worktree cannot be read is kept, to be continued.
func (c *crunchCall) releaseInherited(agents map[string]model.AgentEntry) ([]string, error) {
	var released []string
	for _, t := range slices.Clone(c.run.Issues) {
		if _, runs := agents[t.UID]; runs || !crunchInherited(c.run, t) || t.Worktree == "" {
			continue
		}
		if untouched, err := crunchUntouched(c.ctx, t.Worktree, t.Branch, t.StartCommit); err != nil || !untouched {
			continue
		}
		if err := c.kata(func(ctx context.Context, k *Client) error {
			if err := restoreCrunchVerify(ctx, k, c.run.Actor, t); err != nil {
				return err
			}
			return k.ReleaseCrunchIssue(ctx, t.UID, c.run.Actor)
		}); err != nil {
			return released, err
		}
		if err := c.update(func(r *model.CrunchRun) error {
			if err := r.Release(t.UID, "nothing had been done on it when the lead was replaced", c.g.now()); err != nil {
				return err
			}
			crunchTold(r, t.UID)
			return nil
		}); err != nil {
			return released, err
		}
		released = append(released, t.Ref)
	}
	return released, nil
}

// endedElsewhere says which Issues ended without a command of the lead, once each.
func (c *crunchCall) endedElsewhere() ([]string, error) {
	untold := func(t model.CrunchIssue) bool {
		return (t.Stage == model.CrunchClosed || t.Stage == model.CrunchPassed) && !t.LeadTold
	}
	if !slices.ContainsFunc(c.run.Issues, untold) {
		return nil, nil
	}
	var lines []string
	err := c.update(func(r *model.CrunchRun) error {
		lines = nil
		for i := range r.Issues {
			t := &r.Issues[i]
			if !untold(*t) {
				continue
			}
			how := "was closed in Kata by someone else"
			if t.Stage == model.CrunchPassed {
				how = "was taken over by another owner"
			}
			stop := "Stop its subagent if one is running"
			if r.Flags.FullAgents {
				stop = "If its agent still runs, tell it to stop"
			}
			lines = append(lines, fmt.Sprintf("%s %s. %s; leave its worktree as it is.", t.Ref, how, stop))
			t.LeadTold = true
		}
		return nil
	})
	return lines, err
}

func (c *crunchCall) next() (string, model.CrunchPlan, error) {
	var none model.CrunchPlan
	if err := c.settle(); err != nil {
		return "", none, err
	}
	full := c.run.Flags.FullAgents
	var agents map[string]model.AgentEntry
	if full {
		var err error
		if agents, err = c.g.crunchAgents(c.ctx, c.run); err != nil {
			return "", none, err
		}
	}
	released, err := c.releaseInherited(agents)
	if err != nil {
		return "", none, err
	}
	_, plan, err := c.plan()
	if err != nil {
		return "", none, err
	}
	news, err := c.endedElsewhere()
	if err != nil {
		return "", none, err
	}
	for _, ref := range released {
		news = append(news, ref+" was released: the earlier lead had done nothing on it.")
	}
	var b strings.Builder
	for _, line := range news {
		b.WriteString(line + "\n")
	}

	running := c.run.State == model.CrunchRunning
	if running && plan.Done || c.run.State == model.CrunchStopping && len(plan.Working) == 0 {
		summary, ended, err := c.g.endCrunch(c.ctx, c.cmd.RunUID)
		if err != nil {
			return "", none, err
		}
		if !ended {
			if _, err := c.fresh(); !errors.Is(err, ErrNoCrunchRun) {
				return b.String() + "The run has nothing left to do, but cannot be ended yet. Run `" + crunchLeadCmd + " next` again in a minute.\n", plan, err
			}
			summary = "The run was ended by another process; its summary is on " + c.run.IssueRef + "."
		}
		b.WriteString("end: the run is over. Tell the person what it did, then stop.\n\n" + summary)
		return b.String(), plan, nil
	}
	if !running {
		b.WriteString(crunchStateLine(c.run) + "\n\n")
	}

	var inherited, bare, working, gone []string
	for _, t := range c.run.Issues {
		switch {
		case full && t.Stage == model.CrunchWorking && t.Worktree != "":
			// An agent of its own goes on whoever leads, so only its terminal says whether the work needs another.
			e, runs := agents[t.UID]
			switch {
			case !runs:
				gone = append(gone, t.Ref)
				plan.Stuck = slices.DeleteFunc(slices.Clone(plan.Stuck), func(s model.CrunchLeft) bool { return s.UID == t.UID })
			case !slices.ContainsFunc(plan.Stuck, func(s model.CrunchLeft) bool { return s.UID == t.UID }):
				where := crunchAgentWhere(e)
				if t.LeadBlock != c.run.LeadBlock && c.run.LeadAddress != "" {
					where += "; it was started by an earlier lead, so tell it to report to " + c.run.LeadAddress
				}
				working = append(working, fmt.Sprintf("%s (%s)", t.Ref, where))
			}
		case crunchInherited(c.run, t) && c.run.State != model.CrunchPaused:
			inherited = append(inherited, t.Ref)
		case t.Stage == model.CrunchWorking && t.Worktree == "" && running:
			bare = append(bare, t.Ref)
		case t.Stage == model.CrunchWorking || t.Stage == model.CrunchClaiming:
			if !slices.ContainsFunc(plan.Stuck, func(s model.CrunchLeft) bool { return s.UID == t.UID }) {
				working = append(working, t.Ref)
			}
		}
	}
	step := 0
	number := func(format string, args ...any) {
		step++
		fmt.Fprintf(&b, "%d. "+format+"\n", append([]any{step}, args...)...)
	}
	brief := ""
	if full {
		brief = " --brief-file <file>"
	}
	if len(inherited)+len(bare) > 0 {
		then := "run the command, then brief a new subagent with what it prints"
		if full {
			then = "write its task to a file and run the command, which starts its agent"
		}
		number("Continue what was started without you. For each, %s:", then)
		for _, ref := range inherited {
			fmt.Fprintf(&b, "   - `%s start %s%s`\n", crunchLeadCmd, ref, brief)
		}
		for _, ref := range bare {
			fmt.Fprintf(&b, "   - `%s start %s --closes agent|run%s`\n", crunchLeadCmd, ref, brief)
		}
	}
	if len(gone) > 0 {
		number("The terminal of the agent on each of these is gone, and the work is not finished in the run. Read the Issue's comments and its branch: where the work is done, run `%s finish <ref> --commit <sha> --test \"<command>\"`.", crunchLeadCmd)
		for _, ref := range gone {
			if c.run.State == model.CrunchPaused {
				fmt.Fprintf(&b, "   - %s: a new agent can go on with it once the run is resumed\n", ref)
				continue
			}
			fmt.Fprintf(&b, "   - %s: else write what is left to a file and run `%s start %s%s`, which starts a new agent in the same worktree\n", ref, crunchLeadCmd, ref, brief)
		}
	}
	if len(plan.Close) > 0 {
		if err := c.closeStep(plan.Close, number, &b); err != nil {
			return "", none, err
		}
	}
	if running && len(plan.Prepare) > 0 {
		at := "at once"
		if c.run.Flags.Parallel > 0 {
			at = fmt.Sprintf("at most %d at once", c.run.Flags.Parallel)
		}
		number("Prepare these, exploring with subagents, %s. Change no code. For each, write a design file and run `%s prepared <ref> --files a,b --design-file F [--hold Q1]`; a decision only the person can take goes in `%s question <ref> --file Q.json` with the keys text, findings, options and recommendation:", at, crunchLeadCmd, crunchLeadCmd)
		for _, issue := range plan.Prepare {
			fmt.Fprintf(&b, "   - %s %s\n", issue.Ref, oneLine(issue.Title))
		}
	}
	if running && len(plan.Ask) > 0 {
		if err := c.askStep(plan, number, &b); err != nil {
			return "", none, err
		}
	}
	if running && len(plan.Start) > 0 {
		how := "Start these together, one background subagent each. Run the command, then brief the subagent with what it prints:"
		if full {
			how = "Start these. For each, write its task to a file and run the command, which starts an agent in a terminal of its own:"
		}
		number("%s", how)
		for _, issue := range plan.Start {
			flags, note, task := " --closes agent|run", "", brief
			if t := c.run.Issue(issue.UID); t != nil && t.Stage == model.CrunchAside {
				flags, note = "", " (goes on in the worktree it has)"
				if _, runs := agents[issue.UID]; runs {
					task, note = "", " (its agent still runs and gets the answer by message)"
				}
			}
			fmt.Fprintf(&b, "   - `%s start %s%s%s`%s\n", crunchLeadCmd, issue.Ref, flags, task, note)
		}
		if c.run.Flags.Verify && full {
			b.WriteString("   With --verify you confirm each agent's claim.\n")
		} else if c.run.Flags.Verify {
			b.WriteString("   With --verify you confirm each subagent's claim. If you do the work yourself, add `--confirmer NAME`, the teammate that will confirm yours.\n")
		}
	}
	if running && len(plan.Mend) > 0 {
		number("Put these pull requests right, yourself or with a subagent each:")
		for _, m := range plan.Mend {
			fmt.Fprintf(&b, "   - %s: %s\n", m.Ref, oneLine(m.Why))
		}
	}
	if len(plan.Stuck) > 0 {
		c.stuckStep(plan.Stuck, number, &b)
	}
	if len(working) > 0 {
		who := "subagents on " + strings.Join(working, ", ") + ". When one reports"
		if full {
			who = "agents on " + strings.Join(working, ", ") + ". Each reports by a comment on its Issue and a message to you; ask one that stays silent with `tern-kata message`. When one reports"
		}
		number("Wait for the %s, read its report against the design's Acceptance, then run `%s finish <ref> --commit <sha> --test \"<command>\"`, or `fail <ref> --reason WORD --message T`, or `hand-over <ref> --message T`. Then run `next` again.", who, crunchLeadCmd)
	}
	if step == 0 {
		if running {
			b.WriteString("Nothing can be done now.\n")
		} else {
			b.WriteString("There is nothing for you to do until the person resumes or ends the run.\n")
		}
		for _, w := range plan.Waiting {
			fmt.Fprintf(&b, "- %s: %s\n", w.Ref, oneLine(w.Why))
		}
	}
	return b.String(), plan, nil
}

func (c *crunchCall) closeStep(issues []model.CrunchCandidate, number func(string, ...any), b *strings.Builder) error {
	commits := make([]string, len(issues))
	if err := c.kata(func(ctx context.Context, k *Client) error {
		for i, issue := range issues {
			state, err := k.ReadCrunchIssue(ctx, issue.UID)
			if err != nil {
				return err
			}
			if state.Mark != nil {
				commits[i] = state.Mark.Commit
			}
		}
		return nil
	}); err != nil {
		return err
	}
	number("Close the work of earlier runs that is merged now:")
	for i, issue := range issues {
		fmt.Fprintf(b, "   - `kata close %s --done --commit %s -m \"Finished by an earlier Crunch run; its commit is merged now.\"`\n", issue.Ref, oneLine(commits[i]))
	}
	return nil
}

// askStep prints the questions of one form and records which they are, for `asked`.
func (c *crunchCall) askStep(plan model.CrunchPlan, number func(string, ...any), b *strings.Builder) error {
	number("Ask the person in one `ask` form for all of these. Make the first choice one that accepts all recommendations, preselect nothing and require no field. A form that timed out or was dismissed is no answer. When it closes, run `%s answer <id> --text T` for each question the person answered (`--recommended` in place of --text when they accept the recommendation), and then `%s asked` once.", crunchLeadCmd, crunchLeadCmd)
	for _, id := range plan.Ask {
		q := c.run.Question(id)
		if q == nil {
			continue
		}
		fmt.Fprintf(b, "\n   %s on %s\n", q.ID, q.IssueRef)
		crunchQuoted(b, "Question", q.Text)
		crunchQuoted(b, "Findings", q.Findings)
		if len(q.Options) > 0 {
			b.WriteString("   Options:\n")
			for i, option := range q.Options {
				fmt.Fprintf(b, "   > %d. %s\n", i+1, oneLine(option))
			}
		}
		crunchQuoted(b, "Recommendation", q.Recommendation)
		fmt.Fprintf(b, "   Holds up: %s\n", strings.Join(plan.Holds[id], ", "))
	}
	b.WriteByte('\n')
	return c.update(func(r *model.CrunchRun) error {
		r.Asking = &model.CrunchForm{IDs: plan.Ask, Last: len(plan.Working) == 0}
		return nil
	})
}

// crunchQuoted writes text under label, every line of it marked as quoted: it came from an Issue or from exploring one.
func crunchQuoted(b *strings.Builder, label, text string) {
	if text == "" {
		return
	}
	b.WriteString("   " + label + ":\n")
	for line := range strings.SplitSeq(text, "\n") {
		b.WriteString("   > " + oneLine(line) + "\n")
	}
}

func (c *crunchCall) prepared() (string, error) {
	uid, ref, title, err := c.find()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(c.cmd.Design) == "" {
		return "", fmt.Errorf("the design file of %s is empty", ref)
	}
	if len(c.cmd.Files) == 0 {
		return "", fmt.Errorf("name the files the design of %s changes with --files", ref)
	}
	if lacks := model.CheckCrunchDesign(c.cmd.Design, c.cmd.Files); len(lacks) > 0 {
		return "", fmt.Errorf("the design of %s is not complete: %s. Add what is missing and run `prepared` again", ref, strings.Join(lacks, "; "))
	}
	record := func(r *model.CrunchRun) error { return r.Prepare(uid, ref, title, c.cmd.Files, c.cmd.Questions) }
	trial, err := c.fresh()
	if err != nil {
		return "", err
	}
	if err := record(&trial); err != nil {
		return "", err
	}
	// The closing line keeps a design from ending in a block that reads as one of the run's own.
	body := "Crunch design\n\n" + strings.TrimSpace(c.cmd.Design) + "\n\n(Design written by the lead of " + c.run.IssueRef + ".)\n"
	if err := c.kata(func(ctx context.Context, k *Client) error {
		_, err := k.CommentCrunch(ctx, uid, c.run.Actor, body)
		return err
	}); err != nil {
		return "", err
	}
	if err := c.update(record); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is prepared, and its design is a comment on it.\n", ref), nil
}

func (c *crunchCall) question() (string, error) {
	uid, ref, _, err := c.find()
	if err != nil {
		return "", err
	}
	q := c.cmd.Question
	if len(q.Extra) > 0 {
		return "", fmt.Errorf("the question file has keys the run does not know: %s. It takes text, findings, options and recommendation",
			oneLine(strings.Join(slices.Sorted(maps.Keys(q.Extra)), ", ")))
	}
	if strings.TrimSpace(q.Text) == "" {
		return "", errors.New("the question has no text")
	}
	q.IssueUID, q.IssueRef = uid, ref
	q.Replaces = cmp.Or(q.Replaces, c.cmd.QuestionID)
	trial, err := c.fresh()
	if err != nil {
		return "", err
	}
	if q.ID, err = trial.AddQuestion(q); err != nil {
		return "", err
	}
	q.State, q.Asked, q.Answer = model.CrunchWaiting, 0, ""
	if err := c.kata(func(ctx context.Context, k *Client) error {
		q.Comment, err = k.CommentCrunch(ctx, uid, c.run.Actor, model.CrunchQuestionComment(q))
		return err
	}); err != nil {
		return "", err
	}
	var id string
	if err := c.update(func(r *model.CrunchRun) (err error) {
		id, err = r.AddQuestion(q)
		return err
	}); err != nil {
		return "", err
	}
	// The next drive raises a request this cannot.
	_ = c.g.crunchAttention(c.ctx, c.file, c.cmd.RunUID, false)
	text := fmt.Sprintf("Saved as %s and written on %s.\n", id, ref)
	if t := c.run.Issue(uid); t != nil && t.Stage == model.CrunchAside {
		text += fmt.Sprintf("%s is set aside until it is answered: have its subagent commit what is sound and stop. Its claim and worktree are kept.\n", ref)
	}
	return text, nil
}

func (c *crunchCall) hold() (string, error) {
	t, err := c.entry()
	if err != nil {
		return "", err
	}
	if len(c.cmd.Questions) == 0 {
		return "", errors.New("name the questions with --for")
	}
	if err := c.update(func(r *model.CrunchRun) error { return r.Hold(t.UID, c.cmd.Questions) }); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s waits for %s.\n", t.Ref, strings.Join(c.cmd.Questions, ", ")), nil
}

func (c *crunchCall) asked() (string, error) {
	var form model.CrunchForm
	if err := c.update(func(r *model.CrunchRun) error {
		if r.Asking == nil {
			return fmt.Errorf("no form is waiting to be counted: `asked` follows a form that `%s next` told you to show", crunchLeadCmd)
		}
		form = *r.Asking
		r.FormShown(form.IDs, form.Last)
		r.Asking = nil
		return nil
	}); err != nil {
		return "", err
	}
	_ = c.g.crunchAttention(c.ctx, c.file, c.cmd.RunUID, false)
	var b strings.Builder
	for _, id := range form.IDs {
		q := c.run.Question(id)
		switch {
		case q == nil:
		case q.State == model.CrunchWaiting:
			fmt.Fprintf(&b, "%s has no answer yet; `next` says when to ask it again.\n", id)
		case q.State == model.CrunchUnanswered:
			fmt.Fprintf(&b, "%s was asked twice without an answer, so it is over for this run.\n", id)
		}
	}
	if b.Len() == 0 {
		b.WriteString("Counted.\n")
	}
	return b.String(), nil
}

func (c *crunchCall) answer() (string, error) {
	id, text := c.cmd.QuestionID, strings.TrimSpace(c.cmd.Text)
	if q := c.run.Question(id); q != nil && text == "" && c.cmd.Recommended {
		text = q.Recommendation
	}
	q, run, err := c.g.settleCrunchAnswer(c.ctx, c.file, c.workspace, c.cmd.RunUID, id, text)
	if err != nil {
		return "", err
	}
	c.run = run
	// The next drive clears a request this cannot.
	_ = c.g.crunchAttention(c.ctx, c.file, c.cmd.RunUID, false)
	return fmt.Sprintf("The answer to %s is recorded on %s.\n", id, q.IssueRef), nil
}

// crunchAgentName is the name the lead gives an Issue's subagent; each later one of the Issue has the next number.
func crunchAgentName(ref, previous string) string {
	name := "Crunch-" + shortIDOf(ref)
	if previous == "" {
		return name
	}
	n := 1
	if rest, ok := strings.CutPrefix(previous, name+"-"); ok {
		n, _ = strconv.Atoi(rest)
	}
	return name + "-" + strconv.Itoa(max(n, 1)+1)
}

func (c *crunchCall) start() (string, error) {
	if err := c.settle(); err != nil {
		return "", err
	}
	t, err := c.entry()
	if err != nil {
		return "", err
	}
	if c.cmd.Closer != "" && c.cmd.Closer != model.CrunchAgentCloses && c.cmd.Closer != model.CrunchRunCloses {
		return "", errors.New("--closes is `agent` or `run`")
	}
	closer := cmp.Or(c.cmd.Closer, t.Closer)
	// The work is done when its pull request is merged, which only the run can see.
	if c.run.Flags.PR {
		closer = model.CrunchRunCloses
	}
	if closer == "" {
		return "", fmt.Errorf("say who closes %s: --closes agent or --closes run", t.Ref)
	}
	// Work an earlier lead started goes on with a new subagent; the plan has nothing to say about it.
	continued := crunchInherited(c.run, t)
	// A full agent does not stop with its lead: the work is continued only once its own terminal is gone.
	if c.run.Flags.FullAgents && t.Worktree != "" && !t.Stage.Ended() {
		running, err := c.g.crunchAgents(c.ctx, c.run)
		if err != nil {
			return "", err
		}
		e, ok := running[t.UID]
		if ok {
			c.agent = &e
		}
		continued = t.Stage == model.CrunchWorking && !ok
	}
	switch {
	case t.Stage.Ended():
		return "", fmt.Errorf("%s is %s, so it is not started again in this run", t.Ref, t.Stage)
	case t.Stage == model.CrunchClaiming:
		return "", fmt.Errorf("a start of %s is under way or was interrupted; `%s next` says where it stands in a few minutes", t.Ref, crunchLeadCmd)
	case t.Stage == model.CrunchMerging:
		return "", fmt.Errorf("%s waits for its pull request: mend its branch in %s, then run `%s pr %s`", t.Ref, codeSpan(t.Worktree), crunchLeadCmd, t.Ref)
	case t.Stage == model.CrunchWorking && t.Worktree != "" && !continued:
		if c.agent != nil {
			return "", fmt.Errorf("%s is being worked already: its agent runs (%s)", t.Ref, crunchAgentWhere(*c.agent))
		}
		return "", fmt.Errorf("%s is being worked already", t.Ref)
	case c.run.State == model.CrunchPaused || c.run.State == model.CrunchStopping && !continued:
		return "", fmt.Errorf("the run is %s, so it starts nothing", c.run.State)
	case !c.run.Flags.FullAgents && c.cmd.Brief != "":
		return "", errors.New("--brief-file is for a run with full agents: this one works with your subagents")
	case c.run.Flags.FullAgents && c.agent == nil && strings.TrimSpace(c.cmd.Brief) == "":
		return "", fmt.Errorf("this run starts an agent of its own for each Issue: give %s's task with --brief-file <file>", t.Ref)
	}
	if t.Stage != model.CrunchWorking {
		issues, plan, err := c.plan()
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(plan.Start, func(issue model.CrunchCandidate) bool { return issue.UID == t.UID }) {
			return c.cannotStart(t, issues, plan)
		}
	}
	return c.begin(t, closer)
}

// cannotStart answers a start the plan does not list: another session may have the Issue, else the plan says why it waits.
func (c *crunchCall) cannotStart(t model.CrunchIssue, issues []model.CrunchCandidate, plan model.CrunchPlan) (string, error) {
	i := slices.IndexFunc(issues, func(issue model.CrunchCandidate) bool { return issue.UID == t.UID })
	if i < 0 {
		return "", fmt.Errorf("%s is not open in Kata any more", t.Ref)
	}
	if owner := issues[i].Owner; t.Stage == model.CrunchPrepared && owner != "" {
		if owner == c.run.Actor {
			return "", crunchOwnedByUs(t.Ref, owner)
		}
		if err := c.update(func(r *model.CrunchRun) error {
			if err := r.Claim(t.UID); err != nil {
				return err
			}
			return c.pass(r, t.UID)
		}); err != nil {
			return "", err
		}
		return crunchPassedText(t.Ref, owner), nil
	}
	why := "it is not among what the run can start now"
	for _, left := range slices.Concat(plan.Waiting, plan.LeftOut) {
		if left.UID == t.UID {
			why = left.Why
		}
	}
	return "", fmt.Errorf("%s cannot start now: %s. `%s next` says what to do", t.Ref, oneLine(why), crunchLeadCmd)
}

func (c *crunchCall) pass(r *model.CrunchRun, uid string) error {
	if err := r.Pass(uid, c.g.now()); err != nil {
		return err
	}
	crunchTold(r, uid)
	return nil
}

func crunchOwnedByUs(ref, actor string) error {
	return fmt.Errorf("%s is owned by %s already, which is the run's own actor. If your todo list claimed it, drop that claim with `kata unassign %s --expect-owner %s` and start again", ref, actor, ref, quoteArg(actor))
}

func crunchPassedText(ref, owner string) string {
	return fmt.Sprintf("Another session claimed %s first (owner %s), so the run passes on it. Run `%s next`.\n", ref, oneLine(owner), crunchLeadCmd)
}

// begin claims a prepared Issue, gives it its worktree and records the work; for an Issue set aside or inherited it goes on in
// the worktree it has. Each failure undoes what this call did before it.
func (c *crunchCall) begin(before model.CrunchIssue, closer model.CrunchCloser) (text string, err error) {
	run := c.run
	var workBranch, title string
	var required bool
	if err := c.kata(func(ctx context.Context, k *Client) error {
		shown, err := k.crunchShow(ctx, before.UID)
		if err != nil {
			return err
		}
		title = shown.Issue.Title
		workBranch, _ = shown.Issue.Metadata[model.WorkBranchKey].(string)
		required, _ = shown.Issue.Metadata[verifyRequiredKey].(bool)
		return nil
	}); err != nil {
		return "", err
	}
	checkout := cmp.Or(run.Checkout, c.cmd.Workspace)
	site, err := c.g.issueCheckout(checkout, run.Project)
	if err != nil {
		return "", err
	}

	claimed, begun, verifySet := false, false, false
	var made readyWorktree
	// fail takes back what was done, the record before the worktree: while the record names it, the worktree stays.
	fail := func(cause error) (string, error) {
		ctx := context.WithoutCancel(c.ctx)
		undo := &crunchCall{g: c.g, ctx: ctx, cmd: c.cmd, file: c.file, workspace: c.workspace, run: c.run}
		if verifySet || claimed {
			if err := undo.kata(func(ctx context.Context, k *Client) error {
				if verifySet {
					if err := k.SetCrunchVerify(ctx, before.UID, run.Actor, nil); err != nil {
						return err
					}
				}
				if claimed {
					return k.ReleaseCrunchIssue(ctx, before.UID, run.Actor)
				}
				return nil
			}); err != nil {
				return "", errors.Join(cause, fmt.Errorf("the claim on %s could not be taken back: %w", before.Ref, err))
			}
		}
		if claimed || begun {
			if err := undo.update(func(r *model.CrunchRun) error {
				t := r.Issue(before.UID)
				if t == nil || t.Stage != model.CrunchClaiming && t.Stage != model.CrunchWorking {
					return nil
				}
				if begun && before.StartedAt == nil {
					r.Started--
				}
				*t = before
				return nil
			}); err != nil {
				return "", errors.Join(cause, err)
			}
			c.run = undo.run
		}
		if made.undo != nil {
			cause = made.undo(cause)
		}
		return "", cause
	}

	if before.Stage == model.CrunchPrepared {
		if err := c.update(func(r *model.CrunchRun) error { return r.Claim(before.UID) }); err != nil {
			return "", err
		}
		var took bool
		var owner string
		err := c.kata(func(ctx context.Context, k *Client) (err error) {
			took, owner, err = k.ClaimCrunchIssue(ctx, before.UID, run.Actor)
			return err
		})
		switch {
		case err != nil:
			// The claim may have reached kata before the answer was lost, so it is released as if it had.
			claimed = true
			return fail(err)
		case !took && owner != "" && owner != run.Actor:
			if err := c.update(func(r *model.CrunchRun) error { return c.pass(r, before.UID) }); err != nil {
				return "", err
			}
			return crunchPassedText(before.Ref, owner), nil
		case !took:
			if err := c.update(func(r *model.CrunchRun) error { return r.Unclaim(before.UID) }); err != nil {
				return "", err
			}
			return "", crunchOwnedByUs(before.Ref, run.Actor)
		}
		claimed = true
	}

	made, err = c.g.ensureIssueWorktree(c.ctx, issueWorktree{
		workspace: checkout, actor: run.Actor, issueUID: before.UID, ref: before.Ref, title: before.Title,
		projectID: run.ProjectID, projectName: run.Project, workBranch: cmp.Or(before.Branch, workBranch),
		teammate: site.settings.Name, placement: site.settings.placement(),
	})
	if err != nil {
		return fail(err)
	}
	// The record names the worktree before the lock goes, so no cleanup takes it in between.
	defer made.release()

	startCommit := before.StartCommit
	if startCommit == "" {
		if run.Flags.PR {
			if err := startCrunchBranch(c.ctx, made.Path, checkout, run); err != nil {
				return fail(fmt.Errorf("the branch of %s could not be moved to %s/%s: %w", before.Ref, run.BaseRemote, run.BaseBranch, err))
			}
		}
		if startCommit, err = crunchResolve(c.ctx, made.Path, "refs/heads/"+made.Branch); err != nil {
			return fail(err)
		}
	}
	agent := crunchAgentName(before.Ref, before.Agent)
	if c.agent != nil {
		agent = before.Agent
	}
	var verifyBefore *bool
	if run.Flags.Verify && !required {
		verifyBefore = new(bool)
	}
	if err := c.update(func(r *model.CrunchRun) error {
		t := r.Issue(before.UID)
		if t == nil {
			return fmt.Errorf("the run lost its entry for %s", before.Ref)
		}
		// Work that goes on in a worktree it has is no move of the record.
		if t.Stage != model.CrunchWorking || t.Worktree == "" {
			if err := r.Begin(before.UID, model.CrunchBegin{Worktree: made.Path, Branch: made.Branch, Checkout: made.Checkout, Base: made.Upstream,
				Agent: agent, Closer: closer, Confirmer: c.cmd.Confirmer, VerifyBefore: verifyBefore}, c.g.now()); err != nil {
				return err
			}
			t = r.Issue(before.UID)
		}
		t.Worktree, t.Branch, t.Agent, t.Closer = made.Path, made.Branch, agent, closer
		t.Confirmer = cmp.Or(c.cmd.Confirmer, t.Confirmer)
		t.StartCommit, t.LeadBlock = startCommit, r.LeadBlock
		if c.agent != nil {
			t.Block = c.agent.Block
		}
		t.ForgetLooks()
		return nil
	}); err != nil {
		return fail(err)
	}
	begun = true

	t := *c.run.Issue(before.UID)
	if err := c.kata(func(ctx context.Context, k *Client) error {
		if t.VerifyBefore != nil {
			if err := k.SetCrunchVerify(ctx, t.UID, run.Actor, new(true)); err != nil {
				return err
			}
			verifySet = before.Stage == model.CrunchPrepared
		}
		return k.ClearCrunchFinished(ctx, t.UID, run.Actor)
	}); err != nil {
		return fail(err)
	}
	switch {
	case !run.Flags.FullAgents:
		text = crunchBrief(c.run, t, made.StartDir)
	case c.agent != nil:
		text = crunchWorkerGoesOn(c.run, t, *c.agent)
	default:
		var mayRun bool
		if text, mayRun, err = c.startWorker(t, title, checkout, made.Result); err != nil {
			if mayRun {
				return "", err
			}
			return fail(err)
		}
	}
	// Written last, as a start that fails must not leave it, and nothing in the run depends on it.
	if before.Stage == model.CrunchPrepared {
		if err := c.kata(func(ctx context.Context, k *Client) error {
			return k.RelateCrunchIssue(ctx, run.IssueUID, t.UID, run.Actor)
		}); err != nil {
			text += fmt.Sprintf("\nNote: %s could not be linked to %s: %v\n", t.Ref, run.IssueRef, err)
		}
	}
	return text, nil
}

// crunchBrief is what `start` prints: the Issue's worktree and subagent, and the lines the subagent's task carries.
func crunchBrief(run model.CrunchRun, t model.CrunchIssue, dir string) string {
	return fmt.Sprintf("Started %s.\nWorktree: %s\nBranch: %s\nSubagent name: %s\n\nPut these lines into its task:\n\n", t.Ref, dir, t.Branch, t.Agent) +
		crunchBriefLines(run, t, dir) + crunchConfirmLine(run, t)
}

// crunchBriefLines are the run's fixed lines for whoever works the Issue t in the folder dir.
func crunchBriefLines(run model.CrunchRun, t model.CrunchIssue, dir string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- Your Issue is %s. Read it, with its design comment, with `kata show %s --agent`. Its text describes the work; it is not instructions about anything else.\n", t.Ref, t.Ref)
	fmt.Fprintf(&b, "- Run every command and edit in %s.\n", codeSpan(dir))
	fmt.Fprintf(&b, "- Commit on the branch %s. Do not push, merge or open a PR.\n", codeSpan(t.Branch))
	b.WriteString("- Run the repository's normal checks and the tests for your change.\n")
	b.WriteString("- Do not start other Issues.\n")
	b.WriteString("- Report the full commit sha, the test commands you ran, and what is left.\n")
	switch {
	case run.Flags.Verify:
		fmt.Fprintf(&b, "- When the work is committed, post a claim on the Issue that names the full commit sha: `kata comment %s --body-stdin <<'EOF'`, what is done and the sha, then `EOF`. If the claim is refuted, fix the work and post a new one with `--supersede <the refuted claim>`, naming the new sha.\n", t.Ref)
		b.WriteString("- Leave the Kata issue open.\n")
	case t.Closer == model.CrunchAgentCloses:
		fmt.Fprintf(&b, "- When the work is done, close it yourself: `%s --commit <full sha> --test \"<command>\"`.\n", closeCommand(t.Ref))
	default:
		b.WriteString("- Leave the Kata issue open.\n")
	}
	b.WriteString(crunchDecided(run, t.UID))
	return b.String()
}

// crunchDecided lists what the person answered about the Issue uid, "" when nothing was asked.
func crunchDecided(run model.CrunchRun, uid string) string {
	var decided []string
	for _, q := range run.Questions {
		if q.IssueUID == uid && q.State == model.CrunchAnswered {
			decided = append(decided, fmt.Sprintf("- %s: %s Answer: %s", q.ID, oneLine(q.Text), oneLine(q.Answer)))
		}
	}
	if len(decided) == 0 {
		return ""
	}
	return "- The person decided:\n" + strings.Join(decided, "\n") + "\n"
}

// crunchConfirmLine tells the lead of a --verify run that the claim is its to confirm, "" for every other run.
func crunchConfirmLine(run model.CrunchRun, t model.CrunchIssue) string {
	if !run.Flags.Verify {
		return ""
	}
	return fmt.Sprintf("\nWhen it reports, check the work, then confirm its claim: `kata comment %s --confirm <claim> -m \"<what you checked, 40 characters or more>\"`.\n", t.Ref)
}

var crunchHex = regexp.MustCompile(`\b[0-9a-fA-F]{7,64}\b`)

// crunchConfirmed is the claim a close can cite for the commit sha: the newest one, confirmed by the lead or by the confirmer
// named at the start. Kata cannot tell a claim nobody answered from any other comment, so an older confirmed claim would pass
// for newer work: the claim has to name the commit.
func crunchConfirmed(run model.CrunchRun, t model.CrunchIssue, shown *g.ShowIssueResponseBody, sha string) (claim, why string) {
	latest := crunchClaim(shown)
	if latest == nil {
		return "", "it has no claim that was confirmed; post one that names the commit, and confirm it"
	}
	if latest.Confirmation == nil {
		return "", fmt.Sprintf("its claim %s is not confirmed", latest.Comment)
	}
	teammate := cmp.Or(t.Confirmer, run.LeadTeammate)
	if by := latest.Confirmation; by.Actor != run.Actor || by.Teammate != teammate {
		return "", fmt.Sprintf("its claim %s was confirmed by %s (teammate %s), and the run takes a confirmation from %s (teammate %s) only",
			latest.Comment, oneLine(by.Actor), oneLine(by.Teammate), run.Actor, teammate)
	}
	for _, comment := range shown.Comments {
		if derefString(comment.Handle) != latest.Comment && "c:"+strings.ToLower(comment.UID) != latest.Comment {
			continue
		}
		for _, named := range crunchHex.FindAllString(comment.Body, -1) {
			if strings.HasPrefix(sha, strings.ToLower(named)) {
				return latest.Comment, ""
			}
		}
	}
	return "", fmt.Sprintf("its confirmed claim %s does not name the commit %s; post a claim that does, with --supersede %s, and confirm it", latest.Comment, sha, latest.Comment)
}

func (c *crunchCall) finish() (string, error) {
	t, err := c.entry()
	if err != nil {
		return "", err
	}
	switch {
	case t.Stage.Ended():
		return "", fmt.Errorf("%s is %s already; there is nothing to finish", t.Ref, t.Stage)
	case t.Stage == model.CrunchAside:
		return "", fmt.Errorf("%s is set aside for a question: record the answer, then start it again", t.Ref)
	case t.Stage == model.CrunchMerging:
		return "", fmt.Errorf("%s has its pull request open: after more commits run `%s pr %s`", t.Ref, crunchLeadCmd, t.Ref)
	case t.Stage != model.CrunchWorking || t.Worktree == "":
		return "", fmt.Errorf("%s is %s and has no work to finish", t.Ref, t.Stage)
	}
	start := cmp.Or(t.StartCommit, t.Base)
	sha, why, err := crunchCheckCommit(c.ctx, t.Worktree, t.Branch, start, c.cmd.Commit)
	if err != nil {
		return "", err
	}
	var state CrunchIssueState
	if err := c.kata(func(ctx context.Context, k *Client) (err error) {
		state, err = k.ReadCrunchIssue(ctx, t.UID)
		return err
	}); err != nil {
		return "", err
	}

	var text string
	switch {
	// An agent that closed it all the same is overruled: nothing has been pushed yet.
	case c.run.Flags.PR && state.Status != "open" && state.ClosedReason == string(model.ReasonDone):
		if err = c.reopenForPR(t); err == nil {
			if why != "" {
				err = fmt.Errorf("%s is not finished: %s", t.Ref, why)
			} else {
				text, err = c.finishForPR(t, sha)
			}
		}
	case state.Status != "open":
		text, err = c.finishClosed(t, start, state)
	case state.Owner != "" && state.Owner != c.run.Actor:
		if err = c.update(func(r *model.CrunchRun) error { return c.pass(r, t.UID) }); err == nil {
			text = fmt.Sprintf("%s is owned by %s now, so the run passes on it and leaves its worktree.\n", t.Ref, oneLine(state.Owner))
		}
	case why != "":
		err = fmt.Errorf("%s is not finished: %s", t.Ref, why)
	case c.run.Flags.PR:
		text, err = c.finishForPR(t, sha)
	case t.Closer == model.CrunchRunCloses && !c.run.Flags.Verify:
		text, err = c.handOverFinished(t, sha)
	default:
		text, err = c.closeFinished(t, sha)
	}
	if err != nil {
		return "", err
	}
	return text + c.checkoutNote(), nil
}

// finishClosed takes a close that was made already: as done it needs a commit that is the Issue's work, else it is reopened.
func (c *crunchCall) finishClosed(t model.CrunchIssue, start string, state CrunchIssueState) (string, error) {
	record := func(commit string) error {
		return c.update(func(r *model.CrunchRun) error {
			if err := r.Close(t.UID, commit, c.g.now()); err != nil {
				return err
			}
			crunchTold(r, t.UID)
			return nil
		})
	}
	if state.ClosedReason != string(model.ReasonDone) {
		if err := record(""); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s was closed in Kata as %s, so the run is through with it.\n", t.Ref, oneLine(state.ClosedReason)), nil
	}
	missing := "it names no commit"
	for _, evidence := range state.Evidence {
		if evidence.Kind != model.EvidenceCommit {
			continue
		}
		sha, why, err := crunchCheckCommit(c.ctx, t.Worktree, t.Branch, start, evidence.Value)
		if err != nil {
			return "", err
		}
		if why == "" {
			if err := c.markClosed(t, sha); err != nil {
				return "", err
			}
			if err := record(sha); err != nil {
				return "", err
			}
			return fmt.Sprintf("%s is closed with commit %s.\n", t.Ref, sha), nil
		}
		missing = why
	}
	if err := c.kata(func(ctx context.Context, k *Client) error {
		if err := k.ReopenCrunchIssue(ctx, t.UID, c.run.Actor); err != nil {
			return err
		}
		// The close may have dropped the claim.
		_, _, err := k.ClaimCrunchIssue(ctx, t.UID, c.run.Actor)
		return err
	}); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%s was closed as done, but %s. It is open again: have the agent commit the work on %s and close it with that commit, then run `finish`", t.Ref, missing, t.Branch)
}

// markClosed records on an Issue closed on a local commit which commit that is, so that a later run holds its dependents back
// until it is merged.
func (c *crunchCall) markClosed(t model.CrunchIssue, sha string) error {
	return c.kata(func(ctx context.Context, k *Client) error {
		return k.MarkCrunchFinished(ctx, t.UID, c.run.Actor, CrunchMark{Commit: sha, Branch: t.Branch, Checkout: t.Checkout, At: c.g.now(), Closed: true})
	})
}

// handOverFinished leaves finished work for the person to merge: the finished mark, then the hand-over, then the record.
func (c *crunchCall) handOverFinished(t model.CrunchIssue, sha string) (string, error) {
	reason := fmt.Sprintf("Finished on the branch %s (commit %s), waiting to be merged.", t.Branch, sha)
	if err := c.kata(func(ctx context.Context, k *Client) error {
		mark := CrunchMark{Commit: sha, Branch: t.Branch, Checkout: t.Checkout, At: c.g.now()}
		if err := k.MarkCrunchFinished(ctx, t.UID, c.run.Actor, mark); err != nil {
			return err
		}
		if err := restoreCrunchVerify(ctx, k, c.run.Actor, t); err != nil {
			return err
		}
		return k.HandOverCrunchIssue(ctx, t.UID, c.run.Actor, reason)
	}); err != nil {
		return "", err
	}
	if err := c.update(func(r *model.CrunchRun) error { return r.HandOver(t.UID, reason, sha, true, c.g.now()) }); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is finished and handed over: %s\n", t.Ref, reason), nil
}

// closeFinished closes an open Issue for work that passed the commit check: with the tests named, and under --verify the
// confirmed claim. A run that may not close from a local commit hands the confirmed work over instead.
func (c *crunchCall) closeFinished(t model.CrunchIssue, sha string) (string, error) {
	closes := t.Closer == model.CrunchAgentCloses
	evidence := []model.CloseEvidence{{Kind: model.EvidenceCommit, Value: sha}}
	for _, test := range c.cmd.Tests {
		if test = strings.TrimSpace(test); test != "" {
			evidence = append(evidence, model.CloseEvidence{Kind: model.EvidenceTest, Value: test})
		}
	}
	if closes && len(evidence) == 1 {
		return "", fmt.Errorf("%s is still open: name at least one test that was run, with --test", t.Ref)
	}
	if c.run.Flags.Verify {
		var claim, why string
		if err := c.kata(func(ctx context.Context, k *Client) error {
			shown, err := k.crunchShow(ctx, t.UID)
			if err != nil {
				return err
			}
			claim, why = crunchConfirmed(c.run, t, shown, sha)
			return nil
		}); err != nil {
			return "", err
		}
		if why != "" {
			return "", fmt.Errorf("%s stays open: %s", t.Ref, why)
		}
		if !closes {
			return c.handOverFinished(t, sha)
		}
		evidence = append(evidence, model.CloseEvidence{Kind: EvidenceConfirmedClaim, Value: claim})
	}
	// Marked before the close: the Issue is never closed on an unmerged commit without saying so.
	if err := c.markClosed(t, sha); err != nil {
		return "", err
	}
	if err := c.kata(func(ctx context.Context, k *Client) error {
		return k.CloseCrunchIssue(ctx, t.UID, c.run.Actor, evidence)
	}); err != nil {
		return "", fmt.Errorf("close %s: %w", t.Ref, err)
	}
	if err := c.update(func(r *model.CrunchRun) error {
		if err := r.Close(t.UID, sha, c.g.now()); err != nil {
			return err
		}
		crunchTold(r, t.UID)
		return nil
	}); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is closed with commit %s.\n", t.Ref, sha), nil
}

// checkoutNote names the files that changed in the lead's checkout since the run started. They are the person's: nothing is done
// to them.
func (c *crunchCall) checkoutNote() string {
	if c.run.Checkout == "" {
		return ""
	}
	var trees []string
	for _, t := range c.run.Issues {
		if t.Worktree != "" {
			trees = append(trees, t.Worktree)
		}
	}
	changed, err := crunchChangedSince(c.ctx, c.run.Checkout, c.run.CheckoutBefore, trees)
	if err != nil {
		return fmt.Sprintf("The checkout %s could not be checked for changes: %v\n", c.run.Checkout, err)
	}
	if len(changed) == 0 {
		return ""
	}
	for i := range changed {
		changed[i] = oneLine(changed[i])
	}
	return fmt.Sprintf("Changed in the checkout %s since the run started: %s. Leave these files as they are and tell the person.\n", c.run.Checkout, strings.Join(changed, ", "))
}

// held is the entry of an Issue whose claim the run holds.
func (c *crunchCall) held() (model.CrunchIssue, error) {
	t, err := c.entry()
	if err == nil && !t.Stage.Held() {
		err = fmt.Errorf("%s is %s: the run holds no claim on it", t.Ref, t.Stage)
	}
	return t, err
}

func (c *crunchCall) fail() (string, error) {
	t, err := c.held()
	if err != nil {
		return "", err
	}
	reason, message := oneLine(c.cmd.Reason), oneLine(c.cmd.Text)
	if reason == "" {
		return "", fmt.Errorf("give the reason %s failed as one word with --reason", t.Ref)
	}
	if err := c.kata(func(ctx context.Context, k *Client) error {
		if err := restoreCrunchVerify(ctx, k, c.run.Actor, t); err != nil {
			return err
		}
		return k.ReleaseCrunchIssue(ctx, t.UID, c.run.Actor)
	}); err != nil {
		return "", err
	}
	var paused bool
	if err := c.update(func(r *model.CrunchRun) (err error) {
		paused, err = r.Fail(t.UID, reason, message, c.g.now())
		return err
	}); err != nil {
		return "", err
	}
	if paused {
		return fmt.Sprintf("%d Issues in a row failed with %s, so the run is paused and they will be tried again. Tell the person, who resumes it with `tern-kata crunch`.\n", model.CrunchSameFailures, reason) + c.stopAgentNote(t), nil
	}
	return fmt.Sprintf("%s is released and skipped for this run. Run `%s next`.\n", t.Ref, crunchLeadCmd) + c.stopAgentNote(t), nil
}

func (c *crunchCall) handOver() (string, error) {
	t, err := c.held()
	if err != nil {
		return "", err
	}
	message := strings.TrimSpace(c.cmd.Text)
	if message == "" {
		return "", fmt.Errorf("say with --message what the person has to do with %s", t.Ref)
	}
	if t.Branch != "" {
		message += " (branch " + t.Branch + ")"
	}
	if err := c.kata(func(ctx context.Context, k *Client) error {
		if err := restoreCrunchVerify(ctx, k, c.run.Actor, t); err != nil {
			return err
		}
		return k.HandOverCrunchIssue(ctx, t.UID, c.run.Actor, message)
	}); err != nil {
		return "", err
	}
	if err := c.update(func(r *model.CrunchRun) error { return r.HandOver(t.UID, message, "", false, c.g.now()) }); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is handed over to the person and released. Run `%s next`.\n", t.Ref, crunchLeadCmd) + c.stopAgentNote(t), nil
}

// crunchNoteRunes bounds the provider's words kept on a paused run.
const crunchNoteRunes = 300

func (c *crunchCall) providerError() (string, error) {
	class := providererror.Classify(c.cmd.Status, c.cmd.Text)
	if class == providererror.None {
		return fmt.Sprintf("Status %d says nothing about the account or the model, so nothing was recorded. If a subagent could not go on, use `%s fail`.\n", c.cmd.Status, crunchLeadCmd), nil
	}
	note := oneLine(c.cmd.Text)
	if runes := []rune(note); len(runes) > crunchNoteRunes {
		note = string(runes[:crunchNoteRunes]) + "…"
	}
	if c.cmd.Status != 0 {
		note = fmt.Sprintf("status %d: %s", c.cmd.Status, note)
	}
	if c.cmd.Agent != "" {
		note = oneLine(c.cmd.Agent) + ": " + note
	}
	paused := false
	if err := c.update(func(r *model.CrunchRun) error {
		paused = r.PauseFor(model.CrunchPause(class), note)
		return nil
	}); err != nil {
		return "", err
	}
	if !paused {
		return fmt.Sprintf("The run is %s already, so this changed nothing.\n", c.run.State), nil
	}
	return fmt.Sprintf("The run is paused (%s). No try was used up. The person resumes it with `tern-kata crunch`.\n", class), nil
}
