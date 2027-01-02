package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
)

const crunchUsage = "usage: tern-kata crunch [--project <name>] [--label <label>] [--priority <P0-P4>] [--all] [--limit <n>] [--parallel <n>] [--verify] [--pr] [--merge] [--full-agents] [--split|--tab|--background] [--dry-run] | tern-kata crunch pause|stop [--project <name>] | tern-kata crunch status [--project <name>] [--json]"

var crunchWords = []string{"pause", "stop", "status"}

// crunchFlags is the flag table of a `crunch` that starts a run: its parser and both completions read it. A tab is the default
// place, unlike `start`, since the lead is someone to talk to.
var crunchFlags = []tableFlag{
	{"project", true, "the Project to work through, from any folder (default: this folder's)", func(p *LaunchPlan, v string) { p.Crunch.Project = v }},
	{"label", true, "only Issues with this label, and what blocks them", func(p *LaunchPlan, v string) { p.Crunch.Label = v }},
	{"priority", true, "the lowest priority to take, P0 to P4", func(p *LaunchPlan, v string) { p.Crunch.Priority = v }},
	{"all", false, "take every ready Issue, whatever its priority", func(p *LaunchPlan, _ string) { p.Crunch.All = true }},
	{"limit", true, "start at most this many Issues", func(p *LaunchPlan, v string) { p.Crunch.Limit = v }},
	{"parallel", true, "work at most this many Issues at a time", func(p *LaunchPlan, v string) { p.Crunch.Parallel = v }},
	{"verify", false, "have a second agent confirm each Issue's work", func(p *LaunchPlan, _ string) { p.Crunch.Verify = true }},
	{"pr", false, "push each finished Issue's branch and open a pull request", func(p *LaunchPlan, _ string) { p.Crunch.PR = true }},
	{"merge", false, "as --pr, and merge each pull request once it may be", func(p *LaunchPlan, _ string) { p.Crunch.Merge = true }},
	{"full-agents", false, "work each Issue with an agent in a terminal of its own", func(p *LaunchPlan, _ string) { p.Crunch.FullAgents = true }},
	{"split", false, "start the lead split right of this block (TERN_PANE)", func(p *LaunchPlan, _ string) { p.Placements = append(p.Placements, model.AgentSplit) }},
	{"tab", false, "start the lead in a new tab (the default)", func(p *LaunchPlan, _ string) { p.Placements = append(p.Placements, model.AgentTab) }},
	{"background", false, "start the lead in the hidden session", func(p *LaunchPlan, _ string) { p.Placements = append(p.Placements, model.AgentBackground) }},
	{"dry-run", false, "print what a run would do and start nothing", func(p *LaunchPlan, _ string) { p.Crunch.DryRun = true }},
}

// crunchArgs is a `crunch` command line: the word ("" starts or resumes a run), the flags as given and, once planned, as read.
type crunchArgs struct {
	Word                             string
	Project                          string
	Label, Priority, Limit, Parallel string
	All, Verify, DryRun              bool
	PR, Merge, FullAgents            bool
	Flags                            model.CrunchFlags
}

// again is the command line that does word ("" starts or resumes) to the same Project from the same folder, as the texts name it.
func (c crunchArgs) again(word string) string {
	line := strings.TrimSpace("tern-kata crunch " + word)
	if name := c.Project; name != "" {
		if strings.ContainsFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_./", r)
		}) {
			name = data.QuoteArg(name)
		}
		line += " --project " + name
	}
	return "`" + line + "`"
}

// planCrunch parses `tern-kata crunch`, its words and flags in any order. Every refusal shows the usage.
func planCrunch(args []string, lookup func(string) (string, bool)) (LaunchPlan, error) {
	plan := LaunchPlan{Subcommand: "crunch"}
	refuse := func(format string, a ...any) (LaunchPlan, error) {
		return LaunchPlan{}, fmt.Errorf("crunch: "+format+"; %s", append(a, crunchUsage)...)
	}
	var given []string
	read := flagReader("crunch", args, &plan)
	operands, err := scanOperands(args, func(i *int) error {
		name, _, _ := strings.Cut(args[*i], "=")
		if slices.Contains(given, name) {
			return fmt.Errorf("crunch: %s is given twice", name)
		}
		given = append(given, name)
		return read(i)
	})
	if err != nil {
		if strings.Contains(err.Error(), crunchUsage) {
			return LaunchPlan{}, err
		}
		return LaunchPlan{}, fmt.Errorf("%w; %s", err, crunchUsage)
	}
	c := &plan.Crunch
	if len(operands) > 0 {
		if !slices.Contains(crunchWords, operands[0]) {
			return refuse("unexpected argument %q", operands[0])
		}
		if len(operands) > 1 {
			return refuse("unexpected argument %q", operands[1])
		}
		c.Word = operands[0]
	}
	switch {
	case c.Word == "status" && slices.ContainsFunc(given, func(f string) bool { return f != "--json" && f != "--project" }):
		return refuse("status takes --project and --json only")
	case (c.Word == "pause" || c.Word == "stop") && slices.ContainsFunc(given, func(f string) bool { return f != "--project" }):
		return refuse("%s takes --project only", c.Word)
	case slices.Contains(given, "--project") && strings.TrimSpace(c.Project) == "":
		return refuse("--project takes a Project's name")
	case c.Word != "status" && plan.JSON:
		return refuse("--json applies to `tern-kata crunch status` only")
	case c.All && c.Priority != "":
		return refuse("give one of --all and --priority")
	case len(plan.Placements) > 1:
		return refuse("give one of --split, --tab and --background")
	}
	c.Flags = model.CrunchFlags{Label: c.Label, All: c.All, Verify: c.Verify, PR: c.PR || c.Merge, Merge: c.Merge, FullAgents: c.FullAgents}
	if c.Priority != "" {
		digit := c.Priority
		if digit[0] == 'p' || digit[0] == 'P' {
			digit = digit[1:]
		}
		if len(digit) != 1 || digit[0] < '0' || digit[0] > '4' {
			return refuse("--priority takes P0 to P4, not %q", c.Priority)
		}
		priority := int(digit[0] - '0')
		c.Flags.Priority = &priority
	}
	for _, n := range []struct {
		flag, value string
		into        *int
	}{{"--limit", c.Limit, &c.Flags.Limit}, {"--parallel", c.Parallel, &c.Flags.Parallel}} {
		if n.value == "" {
			continue
		}
		number, err := strconv.Atoi(n.value)
		if err != nil || number < 1 {
			return refuse("%s takes a whole number of 1 or more, not %q", n.flag, n.value)
		}
		*n.into = number
	}
	plan.StartPlacement = model.AgentTab
	if len(plan.Placements) == 1 {
		plan.StartPlacement = plan.Placements[0]
	}
	if plan.StartPlacement == model.AgentSplit {
		block, _ := lookup("TERN_PANE")
		if plan.PaneBlock = strings.TrimSpace(block); plan.PaneBlock == "" {
			return refuse("--split splits beside the block named by TERN_PANE, which is not set: run it from a Tern terminal, or use --tab or --background")
		}
	}
	plan.Actor, plan.InboxUser = callerActor("", lookup)
	return plan, nil
}

// crunchStatusRead reads the run of a Project on this daemon and what it can do now; it writes nothing. The run is good even when
// the error is that the plan could not be read from kata.
type crunchStatusRead func(projectID int64) (run model.CrunchRun, found bool, plan model.CrunchPlan, err error)

// crunchProject is the Project the folder is bound to, as the daemon knows it.
func crunchProject(workspace string, send func(model.Cmd) model.Msg) (model.Project, error) {
	bound, err := folderProject(workspace)
	if err != nil {
		return model.Project{}, err
	}
	if bound == "" {
		return model.Project{}, errors.New("tern-kata crunch works in a folder bound to a kata Project (a .kata.toml here or above); this one is not. Name one with --project <name>")
	}
	switch msg := send(model.LoadProject{Workspace: workspace}).(type) {
	case model.ProjectLoaded:
		return msg.Project, nil
	case model.Failed:
		return model.Project{}, msg.Err
	default:
		return model.Project{}, errors.New("the Project was not read")
	}
}

// runCrunch is `crunch`. It reads which run the Project has before it sends anything that changes one.
func runCrunch(plan LaunchPlan, workspace string, status crunchStatusRead, send func(model.Cmd) model.Msg, out io.Writer) error {
	project, err := crunchProject(workspace, send)
	if err != nil {
		return subcommandError{err}
	}
	c := plan.Crunch
	if c.DryRun {
		return previewCrunch(c.Flags, project, workspace, send, out)
	}
	run, found, now, err := status(project.ID)
	if err != nil && !found {
		return subcommandError{errors.New(model.Cannot("read", "the Crunch run of "+project.Name, err))}
	}
	switch c.Word {
	case "status":
		return printCrunchStatus(c, plan.JSON, project.Name, run, found, now, err, out)
	case "pause", "stop":
		if !found {
			return subcommandError{fmt.Errorf("there is no Crunch run in %s", project.Name)}
		}
		return setCrunchState(c, run, workspace, send, out)
	}
	if found {
		// A run keeps the flags it was started with, so only a placement may stand beside resuming it.
		flagged := c.Label != "" || c.Priority != "" || c.All || c.Limit != "" || c.Parallel != "" || c.Verify || c.PR || c.Merge || c.FullAgents
		restart := "; " + c.again("stop") + " ends it, then start again with the flags you want"
		switch {
		case run.State == model.CrunchStopping:
			return subcommandError{fmt.Errorf("Crunch in %s is stopping, on %s: it ends once the Issues being worked are finished", project.Name, run.IssueRef)}
		case run.State == model.CrunchPaused && flagged:
			return subcommandError{fmt.Errorf("Crunch in %s is paused on %s and resumes with the flags it was started with%s", project.Name, run.IssueRef, restart)}
		case run.State == model.CrunchRunning:
			running := fmt.Sprintf("Crunch is already running in %s, on %s", project.Name, run.IssueRef)
			if run.LeadBlock != "" {
				running += "; its lead is in block " + run.LeadBlock
			}
			if flagged {
				return subcommandError{errors.New(running + restart)}
			}
			_, err := fmt.Fprintf(out, "%s.\nFollow it with %s; stop it with %s.\n", running, c.again("status"), c.again("stop"))
			return err
		}
	}
	return startCrunch(plan, project, found, workspace, send, out)
}

// crunchFinishedWork says what a run just started does with the work its agents finish.
func crunchFinishedWork(run model.CrunchRun) string {
	switch {
	case !run.Flags.PR:
		return "It pushes nothing and opens no pull request: finished work stays on its branch, and Issues that wait for it do not start until it is merged.\n" +
			"Where this repository's rules do not count a local commit as done, the work is handed to you with its branch, and the run closes only Issues that need no new work.\n"
	case !run.Flags.Merge || !run.MayMerge:
		return "It pushes each finished branch and opens its pull request, which you merge: Issues that wait for it do not start until then.\n"
	}
	return "It pushes each finished branch, opens its pull request and merges it once its checks pass. A pull request that needs you is left open.\n"
}

func startCrunch(plan LaunchPlan, project model.Project, resume bool, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	verb := "start"
	if resume {
		verb = "resume"
	}
	cmd := model.StartCrunch{Workspace: workspace, PaneBlock: plan.PaneBlock, Actor: verifiedActor(plan.Actor, daemonVerified(workspace, send)),
		ProjectID: project.ID, ProjectName: project.Name, Placement: plan.StartPlacement, Resume: resume, Inbox: plan.InboxUser}
	if !resume {
		cmd.Flags = plan.Crunch.Flags
	}
	started, ok := send(cmd).(model.CrunchStarted)
	switch {
	case !ok:
		return subcommandError{errors.New("the start was not answered")}
	case started.Existing != nil:
		return subcommandError{fmt.Errorf("Crunch is already %s in %s, on %s", started.Existing.State, project.Name, started.Existing.IssueRef)}
	case started.Err != nil:
		return subcommandError{errors.New(model.Cannot(verb, "a Crunch run in "+project.Name, started.Err))}
	}
	var b strings.Builder
	if started.Resumed {
		fmt.Fprintf(&b, "Resumed Crunch on %s", started.Run.IssueRef)
		// A lead that was still there is kept, and then nothing was placed.
		if block := cmp.Or(started.Lead.Block, started.Run.LeadBlock); block != "" {
			fmt.Fprintf(&b, ": its lead is in block %s", block)
		}
	} else {
		place := map[model.AgentPlacement]string{model.AgentTab: "in a new tab", model.AgentSplit: "in a split beside this block", model.AgentBackground: "in the background"}[plan.StartPlacement]
		fmt.Fprintf(&b, "Started Crunch on %s: its lead is %s", started.Run.IssueRef, place)
		if started.Lead.Block != "" {
			fmt.Fprintf(&b, " (block %s)", started.Lead.Block)
		}
	}
	b.WriteString(".\n")
	b.WriteString(crunchFinishedWork(started.Run))
	fmt.Fprintf(&b, "Follow it with %s; %s or %s holds or ends it.\n", plan.Crunch.again("status"), plan.Crunch.again("pause"), plan.Crunch.again("stop"))
	if started.Note != "" {
		fmt.Fprintf(&b, "Note: %s\n", model.NoteSentence(started.Note))
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func setCrunchState(c crunchArgs, run model.CrunchRun, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	verb, stop := "pause", c.Word == "stop"
	if stop {
		verb = "stop"
	}
	set, ok := send(model.SetCrunchState{Workspace: workspace, IssueUID: run.IssueUID, IssueRef: run.IssueRef, Stop: stop}).(model.CrunchStateSet)
	if !ok {
		return subcommandError{fmt.Errorf("the %s was not answered", verb)}
	}
	if set.Err != nil {
		return subcommandError{errors.New(model.Cannot(verb, "the Crunch run on "+run.IssueRef, set.Err))}
	}
	var line string
	switch {
	case !stop:
		line = fmt.Sprintf("Paused Crunch on %s: it starts nothing more, and agents at work finish. %s resumes it.", run.IssueRef, c.again(""))
	case set.Ended:
		line = fmt.Sprintf("Stopped Crunch on %s; it has ended.", run.IssueRef)
		if set.Summary != "" {
			line += "\n" + strings.TrimRight(set.Summary, "\n")
		}
	case run.Pause == model.CrunchPauseLeadGone:
		line = fmt.Sprintf("Crunch on %s is stopping: its lead is gone, so it ends shortly, handing you the Issues that have work in them and releasing the others.", run.IssueRef)
		if run.Flags.FullAgents {
			line = fmt.Sprintf("Crunch on %s is stopping: its lead is gone. It waits for the agents still at work, then ends, handing you the Issues that have work in them and releasing the others.", run.IssueRef)
		}
	default:
		line = fmt.Sprintf("Crunch on %s is stopping: it starts nothing more and ends once the Issues being worked are finished and its lead has accepted every closed one. Without its lead it ends shortly: close the lead's terminal if you do not want to wait.", run.IssueRef)
		if run.Flags.FullAgents {
			line += " Agents still at work are waited for."
		}
	}
	// An ended run has nothing under way.
	if !set.Ended {
		line += set.MergeUnderWay()
	}
	_, err := fmt.Fprintln(out, line)
	return err
}

func previewCrunch(flags model.CrunchFlags, project model.Project, workspace string, send func(model.Cmd) model.Msg, out io.Writer) error {
	previewed, ok := send(model.PreviewCrunch{Workspace: workspace, ProjectID: project.ID, Flags: flags}).(model.CrunchPreviewed)
	if !ok {
		return subcommandError{errors.New("the preview was not answered")}
	}
	if previewed.Err != nil {
		return subcommandError{errors.New(model.Cannot("preview", "a Crunch run in "+project.Name, previewed.Err))}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Dry run in %s: nothing was started.\n", project.Name)
	if previewed.Merging != "" {
		fmt.Fprintln(&b, previewed.Merging)
	}
	plan := previewed.Plan
	if plan.Refused() {
		fmt.Fprintf(&b, "Nothing to work on: %s.\n", plan.Nothing(flags))
		// The reason counts these.
		plan.BelowFloor = 0
	}
	if !plan.Refused() || !plan.Unlabelled && len(plan.Waiting)+len(plan.LeftOut) > 0 {
		writeCrunchPlan(&b, plan, nil)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// crunchPauseWords says why a run is paused.
var crunchPauseWords = map[model.CrunchPause]string{
	model.CrunchPauseAsked:         "you paused it",
	model.CrunchPauseLeadGone:      "its lead's block is gone",
	model.CrunchPauseLeadSilent:    "its lead does not answer",
	model.CrunchPauseLeadUnreached: "its lead cannot be reached",
	model.CrunchPauseQuota:         "the agent's usage limit is reached",
	model.CrunchPauseLogin:         "the agent is not signed in",
	model.CrunchPauseModel:         "the agent's model is not available",
	model.CrunchPauseKata:          "kata could not be reached",
	model.CrunchPauseGitHub:        "GitHub could not be reached",
	model.CrunchPauseCheckout:      "no worktree can be made from the checkout",
	model.CrunchPauseSameFailure:   "several Issues in a row failed for the same reason",
}

// crunchLine is text from an Issue or an agent on one line, so it cannot pass for a line of the command's own.
func crunchLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func printCrunchStatus(c crunchArgs, asJSON bool, project string, run model.CrunchRun, found bool, plan model.CrunchPlan, planErr error, out io.Writer) error {
	var failed error
	if planErr != nil {
		failed = subcommandError{errors.New(model.Cannot("read", "the Issues of "+project, planErr))}
	}
	if asJSON {
		if failed != nil {
			return failed
		}
		var shown *model.CrunchRun
		if found {
			shown = &run
		}
		return writeCrunchJSON(out, shown, plan)
	}
	if !found {
		_, err := fmt.Fprintf(out, "No Crunch run in %s. %s shows what one would do.\n", project, c.again("--dry-run"))
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Crunch on %s in %s: %s, %d started.\n", run.IssueRef, project, run.State, run.Started)
	if run.State == model.CrunchPaused {
		fmt.Fprintf(&b, "Paused because %s", cmp.Or(crunchPauseWords[run.Pause], string(run.Pause)))
		if note := strings.TrimSuffix(crunchLine(run.PauseNote), "."); note != "" {
			fmt.Fprintf(&b, " (%s)", note)
		}
		b.WriteString(". " + c.again("") + " resumes it")
		if run.Pause == model.CrunchPauseLeadSilent {
			b.WriteString(", and so does the lead's next command")
		}
		b.WriteString(".\n")
	}
	for _, line := range model.CrunchNeeds(run) {
		b.WriteString(line + "\n")
	}
	var ended []string
	for _, t := range run.Issues {
		if !t.Stage.Ended() {
			continue
		}
		line := crunchLine(fmt.Sprintf("%s %s", t.Ref, t.Stage))
		if t.Reason != "" {
			line += ": " + crunchLine(t.Reason)
		}
		ended = append(ended, line)
	}
	writeCrunchList(&b, "Ended in this run", ended)
	if failed == nil {
		writeCrunchPlan(&b, plan, run.Questions)
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	return failed
}

func writeCrunchList(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", title)
	for _, line := range lines {
		fmt.Fprintf(b, "  %s\n", line)
	}
}

// writeCrunchPlan writes the plan in short lines, Issues in run order.
func writeCrunchPlan(b *strings.Builder, plan model.CrunchPlan, questions []model.CrunchQuestion) {
	before := b.Len()
	candidates := func(list []model.CrunchCandidate) []string {
		lines := make([]string, len(list))
		for i, c := range list {
			priority := "--"
			if c.Priority != nil {
				priority = "P" + strconv.Itoa(*c.Priority)
			}
			lines[i] = crunchLine(c.Ref + " " + priority + " " + c.Title)
			if settle := model.CrunchToSettle(c.Labels); settle != "" {
				lines[i] += " (" + settle + ")"
			}
		}
		return lines
	}
	left := func(list []model.CrunchLeft) []string {
		lines := make([]string, len(list))
		for i, l := range list {
			lines[i] = crunchLine(l.Ref + ": " + l.Why)
		}
		return lines
	}
	ask := make([]string, len(plan.Ask))
	for i, id := range plan.Ask {
		ask[i] = id
		if at := slices.IndexFunc(questions, func(q model.CrunchQuestion) bool { return q.ID == id }); at >= 0 {
			ask[i] += " " + crunchLine(questions[at].Text)
		}
		if held := plan.Holds[id]; len(held) > 0 {
			ask[i] += " (holds up " + strings.Join(held, ", ") + ")"
		}
	}
	writeCrunchList(b, "Working", plan.Working)
	writeCrunchList(b, "To mend", left(plan.Mend))
	writeCrunchList(b, "To start", candidates(plan.Start))
	writeCrunchList(b, "To prepare", candidates(plan.Prepare))
	writeCrunchList(b, "Designs to check", candidates(plan.Check))
	writeCrunchList(b, "To ask you", ask)
	writeCrunchList(b, "Merged, to close", candidates(plan.Close))
	writeCrunchList(b, "Waiting", left(plan.Waiting))
	writeCrunchList(b, "Left out", left(plan.LeftOut))
	if plan.BelowFloor > 0 {
		fmt.Fprintf(b, "%d below the priority floor.\n", plan.BelowFloor)
	}
	if b.Len() == before {
		b.WriteString("Nothing to work on.\n")
	}
}

// crunchCandidateJSON and crunchPlanJSON are the plan as --json prints it: every list is there, empty or not.
type crunchCandidateJSON struct {
	UID      string `json:"uid"`
	Ref      string `json:"ref"`
	Title    string `json:"title"`
	Priority *int   `json:"priority"`
}

type crunchPlanJSON struct {
	Prepare    []crunchCandidateJSON `json:"prepare"`
	Check      []crunchCandidateJSON `json:"check"`
	Start      []crunchCandidateJSON `json:"start"`
	Ask        []string              `json:"ask"`
	Holds      map[string][]string   `json:"holds"`
	Close      []crunchCandidateJSON `json:"close"`
	Working    []string              `json:"working"`
	Waiting    []model.CrunchLeft    `json:"waiting"`
	LeftOut    []model.CrunchLeft    `json:"left_out"`
	BelowFloor int                   `json:"below_floor"`
	Done       bool                  `json:"done"`
	Message    string                `json:"message,omitempty"`
}

// writeCrunchJSON prints {"run": ..., "plan": ...}; run is null when the Project has none.
func writeCrunchJSON(out io.Writer, run *model.CrunchRun, plan model.CrunchPlan) error {
	candidates := func(list []model.CrunchCandidate) []crunchCandidateJSON {
		shown := make([]crunchCandidateJSON, len(list))
		for i, c := range list {
			shown[i] = crunchCandidateJSON{UID: c.UID, Ref: c.Ref, Title: c.Title, Priority: c.Priority}
		}
		return shown
	}
	holds := plan.Holds
	if holds == nil {
		holds = map[string][]string{}
	}
	line, err := json.Marshal(struct {
		Run  *model.CrunchRun `json:"run"`
		Plan crunchPlanJSON   `json:"plan"`
	}{run, crunchPlanJSON{
		Prepare: candidates(plan.Prepare), Check: candidates(plan.Check), Start: candidates(plan.Start), Ask: append([]string{}, plan.Ask...), Holds: holds,
		Close: candidates(plan.Close), Working: append([]string{}, plan.Working...), Waiting: append([]model.CrunchLeft{}, plan.Waiting...),
		LeftOut: append([]model.CrunchLeft{}, plan.LeftOut...), BelowFloor: plan.BelowFloor, Done: plan.Done, Message: plan.Message,
	}})
	if err != nil {
		return subcommandError{err}
	}
	_, err = fmt.Fprintln(out, string(line))
	return err
}
