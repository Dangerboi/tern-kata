package data

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/teammate"
)

// crunchRunTitle names the run's Issue to its lead.
const crunchRunTitle = "Crunch run"

func (g *Gateway) crunchRunsPath() (string, error) {
	state, err := g.stateDir()
	if err != nil {
		return "", err
	}
	return CrunchFile(state), nil
}

func findCrunchRun(path, uid string) (model.CrunchRun, bool, error) {
	runs, err := ReadCrunchRuns(path)
	if i := slices.IndexFunc(runs, func(r model.CrunchRun) bool { return r.IssueUID == uid }); i >= 0 {
		return runs[i], true, err
	}
	return model.CrunchRun{}, false, err
}

// crunchRunOf finds the run of the Project on the daemon, as AddCrunchRun counts them.
func crunchRunOf(runs []model.CrunchRun, projectID int64, daemon string) (model.CrunchRun, bool) {
	i := slices.IndexFunc(runs, func(r model.CrunchRun) bool {
		return r.ProjectID == projectID && (daemon == "" || !model.OtherDaemon(r.DaemonUID, daemon))
	})
	if i < 0 {
		return model.CrunchRun{}, false
	}
	return runs[i], true
}

// onCrunchDaemon runs fn against the daemon workspace reaches, within the one-shot budget.
func (g *Gateway) onCrunchDaemon(ctx context.Context, workspace string, fn func(context.Context, *Client) error) error {
	_, err := g.call(ctx, workspace, func(ctx context.Context, c *Client) (model.Msg, error) { return nil, fn(ctx, c) })
	return err
}

// crunchEndedState is the state written on the run's Issue when the run ends; the record is removed then.
const crunchEndedState model.CrunchState = "ended"

// crunchProgressEvery is how often at most the counts of the stages are written while nothing else changes.
const crunchProgressEvery = time.Minute

// crunchProgress is what the run's Issue says about the run: its flags, its state and why it is paused, and how many of its
// Issues stand in each stage.
func crunchProgress(run model.CrunchRun, state model.CrunchState) map[string]any {
	counts := map[model.CrunchStage]int{}
	for _, t := range run.Issues {
		counts[t.Stage]++
	}
	progress := map[string]any{"flags": run.Flags, "state": state, "issues": counts}
	if run.Pause != "" {
		progress["pause"], progress["pause_note"] = run.Pause, run.PauseNote
	}
	if needs := model.CrunchNeeds(run); len(needs) > 0 && state != crunchEndedState {
		progress["waits_for"] = needs
	}
	return progress
}

// publishCrunchState writes the run's progress on its Issue, for people reading Kata, when it changed: at most once a minute, but
// at once when the run is paused or resumed. The record decides, so a write that fails stops nothing and is made by a later call.
func (g *Gateway) publishCrunchState(ctx context.Context, run model.CrunchRun) {
	path, err := g.crunchRunsPath()
	if err != nil {
		return
	}
	run, found, err := findCrunchRun(path, run.IssueUID)
	// An end writes the Issue itself.
	if err != nil || !found || run.EndingAt != nil {
		return
	}
	progress := crunchProgress(run, run.State)
	raw, err := json.Marshal(progress)
	if err != nil {
		return
	}
	now := g.now().UTC().Truncate(time.Second)
	if last := run.Published; last != nil {
		if last.Body == string(raw) || last.State == run.State && last.Pause == run.Pause && !crunchAged(now, last.At, crunchProgressEvery) {
			return
		}
	}
	if err := g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		return c.patchCrunch(ctx, run.IssueUID, run.Actor, map[string]any{crunchRunKey: progress})
	}); err != nil {
		return
	}
	_, _ = UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		r.Published = &model.CrunchPublished{At: now, State: run.State, Pause: run.Pause, Body: string(raw)}
		return nil
	})
}

// The run's own messages to its lead. Each asks for `crunch-lead next` and nothing else, which therefore clears it.
func crunchWorkWaits(run model.CrunchRun) string {
	return fmt.Sprintf("Crunch on %s has work waiting for you. Run `%s next`.", run.IssueRef, crunchLeadCmd)
}

func crunchRunsAgain(run model.CrunchRun) string {
	return fmt.Sprintf("Crunch on %s is running again. Run `%s next`.", run.IssueRef, crunchLeadCmd)
}

const crunchAnsweredStart = "Answered on the Crunch page: "

func crunchAnswered(ids []string) string {
	return fmt.Sprintf("%s%s. Run `%s next` and go on.", crunchAnsweredStart, strings.Join(ids, ", "), crunchLeadCmd)
}

func crunchOwnMessage(run model.CrunchRun, text string) bool {
	return text == crunchWorkWaits(run) || text == crunchRunsAgain(run) || strings.HasPrefix(text, crunchAnsweredStart)
}

// tellCrunchLead writes message to the lead's address on the run's Issue from the person, as Team's end message is written.
func (g *Gateway) tellCrunchLead(ctx context.Context, workspace string, run model.CrunchRun, message string) (model.AgentMessageSent, error) {
	var sent model.AgentMessageSent
	err := g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) (err error) {
		sent, err = c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: run.IssueUID, Actor: run.Actor,
			Address: run.LeadAddress, Message: message})
		return err
	})
	return sent, err
}

// crunchRefusal is why the agent settings cannot make a Crunch run, "" when they can: the lead is driven by message and names
// its comments, so it needs what a Team's coordinator needs.
func crunchRefusal(settings AgentSettings, project, actor string, flags model.CrunchFlags) string {
	agent := program.Of(settings.Command)
	if reason := agent.Missing(program.LeadsCrunch); reason != "" {
		return reason
	}
	if reason := agent.Missing(program.OwnSubagents); reason != "" {
		switch {
		case !flags.FullAgents:
			return reason + " Start it with " + CrunchCmd(project, "--full-agents") + "; a paused run keeps its flags, so change the agent command back to go on with it, or end it with " + CrunchCmd(project, "stop") + " first."
		case flags.Verify:
			return reason + " `--verify` has a second subagent check each design, so it is not offered."
		}
	}
	if actor == "" {
		return "Crunch needs an actor: agents have no address without one."
	}
	// A block id has up to 20 digits.
	if settings.Name == "" || !teammate.Valid(settings.Name+"-"+strings.Repeat("9", 20)) {
		return fmt.Sprintf("The agent name %q cannot be a teammate: <name>-<block id> must be at most 64 bytes.", settings.Name)
	}
	return ""
}

// crunchLeadActor is the actor the lead of a new run writes as. A daemon that verifies actors takes no agent's word for one.
func (g *Gateway) crunchLeadActor(ctx context.Context, cmd model.StartCrunch, settings AgentSettings) string {
	if settings.Actor == "" || settings.Actor == cmd.Actor {
		return cmd.Actor
	}
	if g.locate != nil {
		if verified, err := ReadVerifiedSenders(ctx, g.locate, cmd.Workspace); err == nil && verified {
			return cmd.Actor
		}
	}
	return settings.Actor
}

// startCrunch starts a run in the Project, or resumes its paused one (see model.StartCrunch).
func (g *Gateway) startCrunch(ctx context.Context, cmd model.StartCrunch) model.CrunchStarted {
	failed := func(err error) model.CrunchStarted { return model.CrunchStarted{Err: err} }
	dirs, err := g.workerDirs()
	if dirs.Config == "" || dirs.State == "" {
		return failed(cmp.Or(err, errors.New("tern-kata's folders are not known")))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return failed(err)
	}
	if cmd.Placement == model.AgentSplit && cmd.PaneBlock == "" {
		return failed(errors.New("A split needs a Pane to split: use --tab or --background."))
	}
	if err := g.checkConnection(ctx); err != nil {
		return failed(err)
	}
	if readOnly, err := g.readOnlyConnection(ctx, cmd.Workspace); err == nil && readOnly {
		return failed(model.ErrReadOnly)
	}
	daemonUID, daemonName, err := g.daemonOf(ctx, cmd.Workspace)
	if err != nil {
		return failed(err)
	}
	path := CrunchFile(dirs.State)
	runs, err := ReadCrunchRuns(path)
	if err != nil {
		return failed(err)
	}
	have, found := crunchRunOf(runs, cmd.ProjectID, daemonUID)
	// A resume keeps the run's flags.
	flags := cmd.Flags
	if cmd.Resume {
		flags = have.Flags
	}
	if reason := crunchRefusal(cfg.For(cmd.ProjectName), cmd.ProjectName, cmd.Actor, flags); reason != "" {
		return failed(errors.New(reason))
	}
	var out model.CrunchStarted
	switch {
	case cmd.Resume && !found:
		return failed(fmt.Errorf("There is no paused Crunch run in %s.", cmd.ProjectName))
	case cmd.Resume:
		out = g.resumeCrunch(ctx, cmd, path, have)
	case found:
		out.Existing = &have
	default:
		out = g.newCrunch(ctx, cmd, path, daemonUID, daemonName, g.crunchLeadActor(ctx, cmd, cfg.For(cmd.ProjectName)))
	}
	runs, err = ReadCrunchRuns(path)
	out.Runs, out.Err = runs, cmp.Or(out.Err, err)
	return out
}

// CrunchFolder is the folder a Crunch command for the Project named project works from, whatever folder it was run in: that folder,
// when it is the Project's, else the one a run of the Project works in, else the checkout agent.toml or worker.toml names, else the
// one tern-kata knows from its use (folders.json). It is always bound to the Project, so the daemon found from it is the Project's too.
func (g *Gateway) CrunchFolder(ctx context.Context, workspace, project string) (string, error) {
	if bound, _, err := ResolveBinding(workspace); err == nil && bound == project {
		return workspace, nil
	}
	path, err := g.crunchRunsPath()
	if err != nil {
		return "", err
	}
	runs, err := ReadCrunchRuns(path)
	if err != nil {
		return "", err
	}
	var working []string
	for _, run := range runs {
		if run.Project == project && boundTo(run.Checkout, project) {
			working = append(working, run.Checkout)
		}
	}
	switch len(working) {
	case 0:
	case 1:
		return working[0], nil
	default:
		// One per daemon: nothing but the folder tells them apart.
		return "", fmt.Errorf("Crunch works in %d Projects named %q; run this in the folder of the one you mean: %s", len(working), project, strings.Join(working, " or "))
	}
	site, err := g.crunchCheckout(ctx, "", project, "")
	if err == nil && boundTo(site.dir, project) {
		return site.dir, nil
	}
	if err != nil && !errors.Is(err, model.ErrNoProjectFolder) {
		return "", err
	}
	// A recorded run of that name had a folder: that one is gone or bound to another Project now, and the daemon asked here may not be the run's.
	hasRun := slices.ContainsFunc(runs, func(run model.CrunchRun) bool { return run.Project == project })
	if !hasRun && g.lacksProject(ctx, workspace, project) {
		remedy := "for a Project on another daemon, name its folder as checkout in " + AgentConfigFile
		if site.dir != "" {
			remedy = unusableFolder(site.dir, project)
		}
		return "", fmt.Errorf("kata has no active Project %q on the daemon this folder uses (`kata projects list` shows the names); %s", project, remedy)
	}
	if err != nil {
		return "", err
	}
	return "", fmt.Errorf("no folder serves Project %q: %s", project, unusableFolder(site.dir, project))
}

// unusableFolder says why dir, which a settings file names for the Project, is not its folder, and what to do. kata init
// refuses a folder bound to another Project, so it is offered only for one bound to none.
func unusableFolder(dir, project string) string {
	correct := "set its checkout in " + AgentConfigFile
	if _, err := os.Stat(dir); err != nil {
		return fmt.Sprintf("the folder named for it cannot be opened (%v); %s", err, correct)
	}
	bound, _, err := ResolveBinding(dir)
	switch {
	case err != nil:
		return fmt.Sprintf("the Binding of the folder named for it, %s, cannot be read (%v); repair that file, or %s", dir, err, correct)
	case bound != "":
		return fmt.Sprintf("the folder named for it, %s, is bound to Project %q; %s", dir, bound, correct)
	default:
		return fmt.Sprintf("the folder named for it, %s, is bound to no Project; run `kata init --project %s` there, or %s", dir, QuoteArg(project), correct)
	}
}

// lacksProject says the daemon of workspace answered and has no active Project of that name. It is false when the daemon cannot be
// asked, answers with an error or not in time.
func (g *Gateway) lacksProject(ctx context.Context, workspace, project string) bool {
	var names map[int64]string
	_, err := g.call(ctx, workspace, func(ctx context.Context, c *Client) (_ model.Msg, err error) {
		names, err = c.projectNames(ctx)
		return nil, err
	})
	return err == nil && !slices.Contains(slices.Collect(maps.Values(names)), project)
}

// crunchCheckout is issueCheckout, with the folder tern-kata knows from its use when nothing else names one. daemonUID, when known, is
// the daemon the Project is on: a folder that reaches another one belongs to that daemon's Project of the same name.
func (g *Gateway) crunchCheckout(ctx context.Context, workspace, project, daemonUID string) (issueSite, error) {
	site, err := g.issueCheckout(workspace, project)
	if !errors.Is(err, model.ErrNoProjectFolder) {
		return site, err
	}
	state, stateErr := g.stateDir()
	if stateErr != nil {
		return site, err
	}
	if dir := knownFolder(state, project); dir != "" {
		if of, _ := g.CurrentDaemon(ctx, dir); daemonUID != "" && model.OtherDaemon(of, daemonUID) {
			return site, fmt.Errorf("%w; the folder known for it, %s, is on another daemon", err, dir)
		}
		site.dir = dir
		return site, nil
	}
	return site, fmt.Errorf("%w, or open tern-kata once in its main checkout", err)
}

func (g *Gateway) newCrunch(ctx context.Context, cmd model.StartCrunch, path, daemonUID, daemonName, leadActor string) model.CrunchStarted {
	failed := func(err error) model.CrunchStarted { return model.CrunchStarted{Err: err} }
	site, err := g.crunchCheckout(ctx, cmd.Workspace, cmd.ProjectName, daemonUID)
	if err != nil {
		return failed(err)
	}
	run := model.CrunchRun{LeadActor: leadActor, ProjectID: cmd.ProjectID, Project: cmd.ProjectName, Actor: cmd.Actor, Flags: cmd.Flags,
		State: model.CrunchRunning, Checkout: site.dir, DaemonUID: daemonUID, DaemonName: daemonName, Inbox: cmd.Inbox}
	// Asked before anything is made or claimed: a run that cannot open its pull requests is refused.
	if cmd.Flags.PR {
		if err := g.prepareCrunchPR(ctx, site.dir, &run); err != nil {
			return failed(err)
		}
	}
	// A run with nothing to work on would end at once, after it made an Issue and opened a terminal.
	issues, err := g.crunchIssues(ctx, run)
	if err != nil {
		return failed(err)
	}
	if plan := model.PlanCrunch(run, issues); plan.Refused() {
		// The Issues may be taken because another start was faster.
		if runs, err := ReadCrunchRuns(path); err == nil {
			if other, found := crunchRunOf(runs, cmd.ProjectID, daemonUID); found {
				return model.CrunchStarted{Existing: &other}
			}
		}
		return failed(&model.CrunchNoWorkError{Why: plan.Nothing(cmd.Flags), Unlabelled: plan.Unlabelled})
	}
	// Read before the lead starts, so that nothing it does counts as having been there.
	before, changesErr := crunchChanges(ctx, site.dir)
	var uid, ref string
	if err := g.onCrunchDaemon(ctx, cmd.Workspace, func(ctx context.Context, c *Client) (err error) {
		uid, ref, err = c.createCrunchRunIssue(ctx, filepath.Dir(path), cmd.ProjectID, cmd.Actor, cmd.Flags)
		return err
	}); err != nil {
		return failed(err)
	}
	// A failure from here on left an Issue behind, so a connection that changed meanwhile must not read as "not sent".
	begun := func(err error) model.CrunchStarted {
		if errors.Is(err, errStaleConnection) {
			err = errors.New("The Issue " + ref + " was made, but no run started on it: " + err.Error())
		}
		return failed(err)
	}
	now := g.now().UTC().Truncate(time.Second)
	run.IssueUID, run.IssueRef, run.StartedAt, run.LeadSeen, run.LeadStarting = uid, ref, now, &now, &now
	run.CheckoutBefore, run.CheckoutUnread = before, changesErr != nil
	if err := AddCrunchRun(path, run); err != nil {
		if exists, ok := errors.AsType[*CrunchRunExistsError](err); ok {
			// Two starts at once get the same Issue from kata; then it is the other's run and stays open.
			if exists.Run.IssueUID != uid {
				if err := g.closeUnusedCrunchIssue(ctx, run); err != nil {
					return model.CrunchStarted{Existing: &exists.Run, Note: "The Issue " + ref + " was made for nothing and could not be closed: " + model.Reason(err) + "."}
				}
			}
			return model.CrunchStarted{Existing: &exists.Run}
		}
		return begun(errors.Join(err, g.closeUnusedCrunchIssue(ctx, run)))
	}
	// Only a hint for later commands: a run does not fail over it.
	_ = RememberFolder(filepath.Dir(path), site.dir)
	saved, entry, note, err := g.startCrunchLead(ctx, cmd, path, run)
	if err != nil {
		closeErr := g.closeUnusedCrunchIssue(ctx, run)
		_, _, removeErr := RemoveCrunchRun(path, uid)
		return begun(errors.Join(err, closeErr, removeErr))
	}
	if changesErr != nil {
		note = joinNotes(note, "The checkout's changed files could not be read, so the run cannot tell which change later: "+model.Reason(changesErr)+".")
	}
	if saved.MergeNote != "" {
		note = joinNotes(note, saved.MergeNote)
	}
	return model.CrunchStarted{Run: saved, Lead: entry, Note: note}
}

// closeUnusedCrunchIssue closes the Issue of a run that never began.
func (g *Gateway) closeUnusedCrunchIssue(ctx context.Context, run model.CrunchRun) error {
	ctx = context.WithoutCancel(ctx)
	return g.onCrunchDaemon(ctx, run.Checkout, func(ctx context.Context, c *Client) error {
		_, err := c.closeRaw(ctx, model.CloseIssueCmd{UID: run.IssueUID, ProjectID: run.ProjectID, Actor: run.Actor, Reason: model.ReasonWontfix,
			Message: "Closed by tern-kata: the Crunch run on this Issue did not start.", Key: "tern-kata-crunch-unused-" + run.IssueUID})
		return closeError(err)
	})
}

// recordCrunchProgram records the program the run's next lead starts with, which its texts and its questions follow from.
func (g *Gateway) recordCrunchProgram(path string, run model.CrunchRun) (program.Program, error) {
	dirs, err := g.workerDirs()
	if dirs.Config == "" {
		return "", cmp.Or(err, errors.New("tern-kata's folders are not known"))
	}
	cfg, err := ReadAgentConfig(filepath.Join(dirs.Config, AgentConfigFile))
	if err != nil {
		return "", err
	}
	agent := program.Of(cfg.For(run.Project).Command)
	stored := agent
	if agent == program.Omp {
		stored = ""
	}
	_, err = UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		r.LeadProgram = stored
		return nil
	})
	return agent, err
}

// startCrunchLead starts the lead of the recorded run and saves where it is.
func (g *Gateway) startCrunchLead(ctx context.Context, cmd model.StartCrunch, path string, run model.CrunchRun) (model.CrunchRun, model.AgentEntry, string, error) {
	lead, err := g.recordCrunchProgram(path, run)
	if err != nil {
		return run, model.AgentEntry{}, "", err
	}
	started := g.startAgent(ctx, model.StartAgent{Placement: cmd.Placement, IssueUID: run.IssueUID, IssueRef: run.IssueRef, IssueTitle: crunchRunTitle,
		ProjectID: run.ProjectID, ProjectName: run.Project, Workspace: run.Checkout, PaneBlock: cmd.PaneBlock, Actor: run.Actor,
		Lead: &model.CrunchLead{RunUID: run.IssueUID, PR: run.Flags.PR, Merge: run.Flags.Merge && run.MayMerge}})
	if started.Err != nil {
		return run, model.AgentEntry{}, "", started.Err
	}
	entry := started.Entry
	saved, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		r.LeadBlock, r.LeadAddress, r.LeadTeammate = entry.Block, entry.Address, entry.Teammate+"-"+entry.Block
		r.LeadStarting = nil
		return nil
	})
	if err != nil {
		state, stateErr := g.stateDir()
		var closeErr error
		if stateErr == nil {
			_, closeErr = g.closeAndForget(context.WithoutCancel(ctx), filepath.Join(state, AgentsFile), entry.Block)
		}
		return run, model.AgentEntry{}, "", closeStartError("Crunch lead", entry.Block, "the run could not be recorded", err, cmp.Or(stateErr, closeErr))
	}
	note := joinNotes(started.Note, strings.Join(program.CrunchNotes(lead), " "))
	if saved.Flags.FullAgents {
		note = joinNotes(note, program.TrustNote(lead))
	}
	if started.Problem != "" {
		note = joinNotes(note, "The lead started, but "+started.Problem+".")
	}
	return saved, entry, note, nil
}

// crunchLeadEntry is the entry of the run's lead when its block is open and its program has not exited. A run whose lead has no
// entry asks Tern nothing.
func (g *Gateway) crunchLeadEntry(ctx context.Context, run model.CrunchRun) (model.AgentEntry, bool, error) {
	state, err := g.stateDir()
	if err != nil {
		return model.AgentEntry{}, false, err
	}
	entries, err := ReadAgents(filepath.Join(state, AgentsFile))
	if err != nil {
		return model.AgentEntry{}, false, err
	}
	i := slices.IndexFunc(entries, func(e model.AgentEntry) bool { return e.Block == run.LeadBlock && e.IssueUID == run.IssueUID })
	if run.LeadBlock == "" || i < 0 {
		return model.AgentEntry{}, false, nil
	}
	listed, _, err := g.blockListing(ctx, true)
	if err != nil {
		return model.AgentEntry{}, false, fmt.Errorf("cannot ask Tern which blocks are open: %w", err)
	}
	if len(listed.live) == 0 {
		return model.AgentEntry{}, false, errNoBlocksListed
	}
	return entries[i], listed.live[run.LeadBlock] && !listed.exited[run.LeadBlock], nil
}

// runAgain resumes r at now: what its lead was last told counts no more, and the lead is given its two minutes before it is
// nudged.
func runAgain(r *model.CrunchRun, now time.Time) error {
	if err := r.Resume(); err != nil {
		return err
	}
	tellAnew(r, now)
	return nil
}

func tellAnew(r *model.CrunchRun, now time.Time) { r.Nudged, r.NudgedAt, r.LeadSeen = "", nil, &now }

// resumeCrunch runs a paused run again. It does not look whether an outage or a provider error that paused it is over: the next
// call that fails says so again.
func (g *Gateway) resumeCrunch(ctx context.Context, cmd model.StartCrunch, path string, run model.CrunchRun) model.CrunchStarted {
	failed := func(err error) model.CrunchStarted { return model.CrunchStarted{Err: err} }
	switch run.State {
	case model.CrunchRunning:
		return model.CrunchStarted{Existing: &run}
	case model.CrunchStopping:
		return failed(fmt.Errorf("The Crunch run on %s is stopping, so it cannot be resumed.", run.IssueRef))
	}
	if run.Actor != cmd.Actor {
		return failed(fmt.Errorf("The Crunch run on %s was started by %s; resume it under that actor.", run.IssueRef, run.Actor))
	}
	entry, alive, err := g.crunchLeadEntry(ctx, run)
	if err != nil {
		return failed(err)
	}
	var pause model.CrunchPause
	var note string
	var starting, replace bool
	// One guarded write leaves the paused state and marks a lead start, so that of two resumes only one starts a lead, also when
	// the run is paused again while that lead is still being started.
	resumed, err := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
		pause, note = r.Pause, r.PauseNote
		now := g.now().UTC().Truncate(time.Second)
		if err := runAgain(r, now); err != nil {
			return err
		}
		r.Inbox = cmp.Or(cmd.Inbox, r.Inbox)
		starting = r.LeadStarting != nil && !crunchAged(now, *r.LeadStarting, model.TeamPendingMaxAge)
		replace = !alive && !starting && r.LeadBlock == run.LeadBlock
		if replace {
			// Work started before the lost lead's block was recorded is as much that lead's as the rest.
			for i := range r.Issues {
				if t := &r.Issues[i]; t.Stage == model.CrunchWorking && t.LeadBlock == "" {
					t.LeadBlock = cmp.Or(r.LeadBlock, "unrecorded")
				}
			}
			if r.LeadTeammate != "" {
				r.PastTeammates = append(r.PastTeammates, r.LeadTeammate)
			}
			r.LeadBlock, r.LeadAddress, r.LeadTeammate, r.LeadStarting = "", "", "", &now
			r.LeadWait = nil
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	out := model.CrunchStarted{Run: resumed, Resumed: true, Lead: entry}
	switch {
	case starting:
		out.Note = "A lead is being started already, so no other one was."
	case !replace:
		sent, err := g.tellCrunchLead(ctx, cmd.Workspace, resumed, crunchRunsAgain(resumed))
		switch {
		case err != nil:
			out.Note = "The lead could not be told: " + model.Reason(err) + "."
		case sent.Held != "":
			out.Note = "The lead has not read an earlier message, so it was not told again."
		}
	default:
		saved, lead, leadNote, err := g.startCrunchLead(ctx, cmd, path, resumed)
		if err != nil {
			_, pauseErr := UpdateCrunchRun(path, run.IssueUID, func(r *model.CrunchRun) error {
				r.PauseFor(pause, note)
				r.LeadStarting = nil
				return nil
			})
			return failed(errors.Join(err, pauseErr))
		}
		out.Run, out.Lead, out.Note = saved, lead, leadNote
	}
	// The base may have moved while the run was paused. A fetch that fails leaves it as it was, and the next one says why.
	if out.Run.Flags.PR {
		if err := g.fetchCrunchBase(ctx, out.Run.Checkout, out.Run.BaseRemote, out.Run.BaseBranch); err != nil {
			out.Note = joinNotes(out.Note, "The base could not be fetched: "+model.Reason(err)+".")
		}
	}
	switch pause {
	case model.CrunchPauseQuota, model.CrunchPauseLogin, model.CrunchPauseModel:
		if note := g.wakeCrunchAgents(ctx, cmd.Workspace, out.Run); note != "" {
			out.Note = joinNotes(out.Note, note)
		}
	}
	g.publishCrunchState(ctx, out.Run)
	return out
}

// wakeCrunchAgents tells the agents of a run with full agents to go on after a provider error, which ended the turn of those it
// hit. It returns what could not be told, "" when all was.
func (g *Gateway) wakeCrunchAgents(ctx context.Context, workspace string, run model.CrunchRun) string {
	if !run.Flags.FullAgents {
		return ""
	}
	running, err := g.crunchAgents(ctx, run)
	if err != nil {
		return "The agents could not be told to go on: " + model.Reason(err) + "."
	}
	var notes []string
	for _, t := range run.Issues {
		e, ok := running[t.UID]
		if !ok || t.Stage != model.CrunchWorking || e.Address == "" {
			continue
		}
		var sent model.AgentMessageSent
		err := g.onCrunchDaemon(ctx, workspace, func(ctx context.Context, c *Client) (err error) {
			sent, err = c.SendAgentMessage(ctx, model.SendAgentMessage{ProjectID: run.ProjectID, UID: t.UID, Actor: run.Actor, Address: e.Address,
				Message: "The Crunch run is running again. If a provider error stopped your work, go on with it."})
			return err
		})
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("The agent on %s could not be told: %s.", t.Ref, model.Reason(err)))
		case sent.Held != "":
			notes = append(notes, fmt.Sprintf("The agent on %s has an unread message, so it was not told.", t.Ref))
		}
	}
	return strings.Join(notes, " ")
}

// setCrunchState pauses or stops a run. A stop that finds no Issue being worked ends it at once.
func (g *Gateway) setCrunchState(ctx context.Context, cmd model.SetCrunchState) model.CrunchStateSet {
	out := model.CrunchStateSet{IssueRef: cmd.IssueRef, Stop: cmd.Stop}
	if out.Err = g.checkConnection(ctx); out.Err != nil {
		return out
	}
	path, err := g.crunchRunsPath()
	if err != nil {
		out.Err = err
		return out
	}
	run, err := UpdateCrunchRun(path, cmd.IssueUID, func(r *model.CrunchRun) error {
		switch {
		case cmd.Stop && r.State == model.CrunchStopping:
			return nil
		case cmd.Stop:
			return r.Stop()
		case r.State == model.CrunchStopping:
			return &model.CrunchMoveError{Reason: "The run is stopping, so it cannot be paused."}
		}
		r.PauseFor(model.CrunchPauseAsked, "")
		return nil
	})
	if errors.Is(err, ErrNoCrunchRun) {
		err = fmt.Errorf("There is no Crunch run on %s.", cmd.IssueRef)
	}
	if err == nil {
		// A merge whose call is out cannot be held back any more, and the answer says so.
		for _, t := range run.Issues {
			if t.PR != nil && crunchCallOut(t.PR, g.now()) {
				out.Merging = append(out.Merging, t.Ref)
			}
		}
		g.publishCrunchState(ctx, run)
		if cmd.Stop && !crunchBusy(run) {
			if out.Summary, out.Ended, err = g.endCrunch(ctx, run.IssueUID, crunchEnd{holdUntold: true}); err != nil {
				// Not wrapped: the run is recorded as stopping, so a connection changed meanwhile must not read as "not sent".
				err = errors.New("The run is stopping, but could not be ended now: " + err.Error())
			}
		}
	}
	out.Err = err
	runs, err := ReadCrunchRuns(path)
	out.Runs, out.Err = runs, cmp.Or(out.Err, err)
	return out
}

// previewCrunch says what a run with these flags would do. It writes nothing.
func (g *Gateway) previewCrunch(ctx context.Context, cmd model.PreviewCrunch) model.CrunchPreviewed {
	run := model.CrunchRun{ProjectID: cmd.ProjectID, Flags: cmd.Flags, State: model.CrunchRunning, Checkout: cmd.Workspace}
	out := model.CrunchPreviewed{ProjectID: cmd.ProjectID, Flags: cmd.Flags}
	// A run works in the Project's own checkout, which is not the Pane's folder for another Project: merges are looked up there.
	if err := g.onCrunchDaemon(ctx, cmd.Workspace, func(ctx context.Context, c *Client) error {
		names, err := c.projectNames(ctx)
		run.Project = names[cmd.ProjectID]
		return err
	}); err != nil {
		out.Err = err
		return out
	}
	daemonUID, _ := g.CurrentDaemon(ctx, cmd.Workspace)
	site, err := g.crunchCheckout(ctx, cmd.Workspace, run.Project, daemonUID)
	if err != nil {
		out.Err = err
		return out
	}
	run.Checkout = site.dir
	// A start with --pr is refused without GitHub, so its preview is too.
	if cmd.Flags.PR {
		pulls, err := g.readCrunchPulls(ctx, run.Checkout, cmd.Flags.Merge)
		if err != nil {
			out.Err = err
			return out
		}
		run.MergeRepo, run.BaseRemote, run.BaseBranch = pulls.repo.Name, pulls.target.Remote, pulls.repo.DefaultBranch
		if cmd.Flags.Merge {
			out.Merging = cmp.Or(pulls.mergeNote, fmt.Sprintf("You may merge in %s.", pulls.repo.Name))
		}
	}
	issues, err := g.crunchIssues(ctx, run)
	if err != nil {
		out.Err = err
		return out
	}
	out.Plan = model.PlanCrunch(run, issues)
	return out
}

// CrunchStatus is the Project's run on the daemon workspace reaches and what it can do now; found is false without one. It writes
// nothing. When only Kata cannot answer, the run is still returned with the error.
func (g *Gateway) CrunchStatus(ctx context.Context, workspace string, projectID int64) (run model.CrunchRun, found bool, plan model.CrunchPlan, err error) {
	path, err := g.crunchRunsPath()
	if err != nil {
		return run, false, plan, err
	}
	runs, err := ReadCrunchRuns(path)
	if err != nil || len(runs) == 0 {
		return run, false, plan, err
	}
	daemon, _, err := g.daemonOf(ctx, workspace)
	if err != nil {
		return run, false, plan, err
	}
	if run, found = crunchRunOf(runs, projectID, daemon); !found {
		return run, false, plan, nil
	}
	issues, err := g.crunchIssues(ctx, run)
	if err != nil {
		return run, true, plan, err
	}
	return run, true, model.PlanCrunch(run, issues), nil
}
