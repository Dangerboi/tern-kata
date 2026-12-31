package data

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// agentsFixture is a run with full agents on a lead fixture, with a Tern that opens a block for each start and lists the open ones.
type agentsFixture struct {
	leadFixture
	tern   *blockTern
	agents string
}

type blockTern struct {
	mu     sync.Mutex
	block  int
	open   []string
	starts []string
	closed []string
	// startErr fails every start; answer replaces what a start that runs answers.
	startErr error
	answer   string
	// onStart runs as an agent is launched.
	onStart func()
}

func (b *blockTern) run(_ context.Context, args []string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch args[0] {
	case "ls":
		return []byte(lsListing(b.open...)), nil
	case "inspect":
		return []byte(`{"clients":[]}`), nil
	case "rename", "keep-awake":
		return nil, nil
	case "close":
		b.closed = append(b.closed, args[1])
		b.open = slices.DeleteFunc(b.open, func(id string) bool { return id == args[1] })
		return nil, nil
	}
	if b.startErr != nil {
		return nil, b.startErr
	}
	b.starts = append(b.starts, strings.Join(args, " "))
	if b.onStart != nil {
		b.onStart()
	}
	b.block++
	b.open = append(b.open, strconv.Itoa(b.block))
	if b.answer != "" {
		return []byte(b.answer), nil
	}
	return []byte(`{"session":3,"tab":9,"block":` + strconv.Itoa(b.block) + `}`), nil
}

// end closes a block as a person closing its terminal does.
func (b *blockTern) end(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.open = slices.DeleteFunc(b.open, func(open string) bool { return open == id })
}

func (b *blockTern) started() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.starts)
}

// gone closes the block and retires its entry as the drive of the host half does: a minute after the first miss.
func (f agentsFixture) gone(block string) {
	f.t.Helper()
	f.tern.end(block)
	real := f.gateway.now
	defer func() { f.gateway.now = real }()
	start := time.Now()
	for _, after := range []time.Duration{0, model.HeadlessRetireAfter} {
		f.gateway.now = func() time.Time { return start.Add(after) }
		entries, err := ReadAgents(f.agents)
		f.must(err)
		_, err = f.gateway.headlessExited(f.ctx, f.agents, start.Add(-time.Hour), entries)
		f.must(err)
	}
}

// report comments on the Issue as its agent does, under the agent's own teammate.
func (f agentsFixture) report(uid, teammate, body string) {
	f.t.Helper()
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	actor := "tester"
	_, err = f.client.CreateCommentWithResponse(f.ctx, &g.CreateCommentRequestOptions{
		PathParams: &g.CreateCommentPath{ProjectID: strconv.FormatInt(shown.Issue.ProjectID, 10), Ref: uid},
		Body:       &g.CreateCommentBody{Actor: &actor, Body: body, Teammate: &teammate}})
	f.must(err)
}

// handedOver is what the person is told on a handed-over Issue.
func (f agentsFixture) handedOver(uid string) string {
	f.t.Helper()
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	return fmt.Sprint(shown.Issue.Metadata[model.WorkAttentionMsgKey])
}

func newAgentsFixture(t *testing.T, flags model.CrunchFlags) agentsFixture {
	t.Helper()
	f := agentsFixture{leadFixture: newLeadFixture(t, flags), tern: &blockTern{block: 100, open: []string{"7"}}}
	f.gateway.runTern = f.tern.run
	dirs, err := f.gateway.workerDirs()
	f.must(err)
	f.agents = filepath.Join(dirs.State, AgentsFile)
	f.change(func(r *model.CrunchRun) { r.LeadAddress = "tester/omp-7" })
	return f
}

func (f agentsFixture) start(ref string) model.CrunchLeadAnswered {
	return f.call(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Closer: model.CrunchAgentCloses, Brief: "Change the file as designed."})
}

// working prepares and starts an Issue with an agent of its own.
func (f agentsFixture) working(title string) (uid, ref string, t model.CrunchIssue) {
	f.t.Helper()
	uid, ref = f.prepared(title, title+".txt")
	if got := f.start(ref); got.Err != nil {
		f.t.Fatal(got.Err)
	}
	return uid, ref, f.entry(uid)
}

func (f agentsFixture) record() model.CrunchRun {
	f.t.Helper()
	runs, err := ReadCrunchRuns(f.file)
	f.must(err)
	if len(runs) != 1 {
		f.t.Fatalf("crunch.json %+v", runs)
	}
	return runs[0]
}

func (f agentsFixture) entries() []model.AgentEntry {
	f.t.Helper()
	entries, err := ReadAgents(f.agents)
	f.must(err)
	return entries
}

func (f agentsFixture) worktrees() int {
	f.t.Helper()
	return strings.Count(gitOutput(f.t, f.repo, "worktree", "list"), "\n") + 1
}

func (f agentsFixture) drive(exited ...string) {
	f.t.Helper()
	got := f.gateway.driveCrunch(f.ctx, model.DriveCrunch{Workspace: f.repo, Actor: "tester", Exited: exited})
	if got.Err != nil || len(got.Failures) != 0 {
		f.t.Fatalf("drive %+v", got)
	}
}

func TestACrunchWithFullAgentsStartsAnAgentInTheIssueWorktree(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref := f.prepared("One", "a.txt")
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Closer: model.CrunchAgentCloses}, "--brief-file")

	got := f.start(ref)
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	entry, starts := f.entry(uid), f.tern.started()
	if entry.Stage != model.CrunchWorking || entry.Block != "101" || len(starts) != 1 {
		t.Fatalf("entry %+v, starts %q", entry, starts)
	}
	for _, want := range []string{entry.Worktree, "--crunch-worker=" + f.run + ":" + entry.Agent, "--coordinator=tester/omp-7"} {
		if !strings.Contains(starts[0], want) {
			t.Errorf("the start lacks %q: %s", want, starts[0])
		}
	}
	if strings.Contains(starts[0], "--crunch="+f.run) {
		t.Errorf("the agent was started as a lead: %s", starts[0])
	}
	if f.worktrees() != 2 {
		t.Errorf("%d worktrees, want the checkout and the Issue's", f.worktrees())
	}
	agents := f.entries()
	if len(agents) != 1 || agents[0].Worktree != entry.Worktree || agents[0].IssueUID != uid {
		t.Fatalf("agents.json %+v", agents)
	}
	prompt, err := os.ReadFile(agents[0].PromptFile)
	f.must(err)
	for _, want := range []string{"Change the file as designed.", "tern-kata message tester/omp-7", "Do not push", entry.Branch} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(got.Text, "101") || strings.Contains(got.Text, "Subagent name") {
		t.Errorf("the lead was told %q", got.Text)
	}
}

func TestACrunchWithoutFullAgentsStartsNoTerminal(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{})
	_, ref := f.prepared("One", "a.txt")
	f.refused(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Closer: model.CrunchAgentCloses, Brief: "x"}, "full agents")
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Closer: model.CrunchAgentCloses})
	if starts := f.tern.started(); len(starts) != 0 || !strings.Contains(text, "Subagent name") {
		t.Fatalf("starts %q, text %q", starts, text)
	}
}

func TestACrunchAgentThatCannotStartIsUndone(t *testing.T) {
	for name, breakIt := range map[string]func(agentsFixture){
		"tern refuses the start": func(f agentsFixture) { f.tern.startErr = errors.New("no room") },
		"agents.json cannot be written": func(f agentsFixture) {
			f.must(os.MkdirAll(f.agents, 0o700))
		},
		"the agent gets no messages": func(f agentsFixture) {
			dirs, err := f.gateway.workerDirs()
			f.must(err)
			f.must(os.MkdirAll(dirs.Config, 0o700))
			f.must(os.WriteFile(filepath.Join(dirs.Config, AgentConfigFile), []byte("command = [\"aider\"]\n"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
			uid, ref := f.prepared("One", "a.txt")
			breakIt(f)
			if got := f.start(ref); got.Err == nil {
				t.Fatalf("started: %q", got.Text)
			}
			if got := f.entry(uid); got.Stage != model.CrunchPrepared || got.Worktree != "" || got.Block != "" || f.record().Started != 0 {
				t.Errorf("entry %+v, %d started", got, f.record().Started)
			}
			if owner := f.state(uid).Owner; owner != "" {
				t.Errorf("still owned by %q", owner)
			}
			if f.worktrees() != 1 {
				t.Errorf("the worktree stayed")
			}
			if started := f.tern.started(); len(started) != len(f.tern.closed) {
				t.Errorf("started %q, closed %q", started, f.tern.closed)
			}
		})
	}
}

func TestACrunchAgentThatMayRunKeepsItsClaimAndWorktree(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref := f.prepared("One", "a.txt")
	f.tern.answer = "not json"
	got := f.start(ref)
	if got.Err == nil || !strings.Contains(got.Err.Error(), "may run") {
		t.Fatalf("answer %+v", got)
	}
	if entry := f.entry(uid); entry.Stage != model.CrunchWorking || entry.Worktree == "" || f.state(uid).Owner != "tester" || f.worktrees() != 2 {
		t.Fatalf("entry %+v, owner %q", entry, f.state(uid).Owner)
	}

	f.tern.answer = ""
	if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); !strings.Contains(text, "not recorded") || strings.Contains(text, "is gone") {
		t.Errorf("next:\n%s", text)
	}
	if got := f.start(ref); got.Err == nil || len(f.tern.started()) != 1 {
		t.Fatalf("a second agent: %+v, starts %q", got, f.tern.started())
	}
	again := model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref, Again: true, Closer: model.CrunchAgentCloses, Brief: "Go on."}
	f.ok(again)
	if entry := f.entry(uid); entry.Block == "" || entry.Launching {
		t.Errorf("entry %+v", entry)
	}
}

func TestANewCrunchLeadStartsNoRunningAgentAgain(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	_, one, _ := f.working("One")
	_, two, _ := f.working("Two")
	// The lead is gone: the drive pauses the run and the agents go on.
	f.drive()
	if run := f.record(); run.State != model.CrunchPaused || run.Pause != model.CrunchPauseLeadGone || len(f.entries()) != 2 {
		t.Fatalf("run %+v", run)
	}
	f.change(func(r *model.CrunchRun) {
		f.must(r.Resume())
		r.LeadBlock = "8"
	})

	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	for _, want := range []string{one + " (block 101", two + " (block 102"} {
		if !strings.Contains(text, want) {
			t.Errorf("next lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "crunch-lead start") || strings.Contains(text, "released") {
		t.Errorf("next starts or releases a running agent's Issue:\n%s", text)
	}
	for _, ref := range []string{one, two} {
		if got := f.start(ref); got.Err == nil || !strings.Contains(got.Err.Error(), "being worked already") {
			t.Errorf("start of %s: %+v", ref, got)
		}
	}
	if starts := f.tern.started(); len(starts) != 2 {
		t.Fatalf("%d starts", len(starts))
	}
}

func TestAClosedCrunchAgentTerminalIsContinuedByANewAgent(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref, entry := f.working("One")
	f.work(entry, "one.txt")
	f.gone(entry.Block)

	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if !strings.Contains(text, "is gone") || !strings.Contains(text, "crunch-lead start "+ref) {
		t.Fatalf("next:\n%s", text)
	}
	if state := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadState}); !strings.Contains(state, "terminal is gone") {
		t.Errorf("state:\n%s", state)
	}
	if got := f.start(ref); got.Err != nil {
		t.Fatal(got.Err)
	}
	again := f.entry(uid)
	if again.Worktree != entry.Worktree || again.Agent == entry.Agent || again.Block != "102" || f.record().Started != 1 || f.worktrees() != 2 {
		t.Fatalf("first %+v, again %+v", entry, again)
	}
}

func TestACrunchIssueSetAsideGoesOnWithItsRunningAgent(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref, entry := f.working("One")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "Which?", Recommendation: "The first."}})
	id := f.record().Questions[0].ID
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadAnswer, QuestionID: id, Recommended: true})
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadStart, Ref: ref})
	if got := f.entry(uid); got.Stage != model.CrunchWorking || got.Agent != entry.Agent || got.Block != entry.Block || len(f.tern.started()) != 1 {
		t.Fatalf("entry %+v, starts %q", got, f.tern.started())
	}
	if !strings.Contains(text, "The first.") {
		t.Errorf("the lead is not told what to send:\n%s", text)
	}
}

func TestStoppingACrunchWaitsForARunningAgent(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, entry := f.working("One")
	f.change(func(r *model.CrunchRun) { f.must(r.Stop()) })

	// No entry for the lead's block: it is gone.
	f.drive()
	if got := f.entry(uid); got.Stage != model.CrunchWorking || f.state(uid).Owner != "tester" {
		t.Fatalf("the run let go of a running agent's Issue: %+v", got)
	}

	f.drive(entry.Block)
	if runs, err := ReadCrunchRuns(f.file); err != nil || len(runs) != 0 {
		t.Fatalf("the run did not end: %+v, %v", runs, err)
	}
	if owner := f.state(uid).Owner; owner != "" {
		t.Errorf("still owned by %q", owner)
	}
}

func TestACrunchAgentIsNoLead(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	_, ref, entry := f.working("One")
	seen := f.record().LeadSeen
	for _, verb := range []model.CrunchLeadVerb{model.CrunchLeadState, model.CrunchLeadNext, model.CrunchLeadStart, model.CrunchLeadFinish, model.CrunchLeadFail, model.CrunchLeadHandOver} {
		f.refused(model.CrunchLeadCall{Verb: verb, Ref: ref, Worker: entry.Agent}, "for the run's lead")
	}
	if f.record().State != model.CrunchRunning {
		t.Fatal("a refused call changed the run")
	}
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadProviderError, Worker: entry.Agent, Agent: entry.Agent, Status: 429, Text: "usage limit"})
	run := f.record()
	if run.State != model.CrunchPaused || !strings.Contains(run.PauseNote, entry.Agent) {
		t.Fatalf("run %+v", run)
	}
	if (run.LeadSeen == nil) != (seen == nil) || seen != nil && !run.LeadSeen.Equal(*seen) {
		t.Errorf("an agent's report counted as the lead's: %v, was %v", run.LeadSeen, seen)
	}
}

func TestAMissingCrunchAgentTerminalIsNotGoneAtOnce(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	_, ref, entry := f.working("One")
	f.tern.end(entry.Block)

	if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); strings.Contains(text, "is gone") || strings.Contains(text, "crunch-lead start") {
		t.Errorf("next right after a miss:\n%s", text)
	}
	if got := f.start(ref); got.Err == nil || !strings.Contains(got.Err.Error(), "being worked already") {
		t.Errorf("start: %+v", got)
	}
	f.gone(entry.Block)
	if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); !strings.Contains(text, "is gone") {
		t.Errorf("next after a minute:\n%s", text)
	}
}

func TestAGoneCrunchAgentIsReplacedOnce(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref, entry := f.working("One")
	f.gone(entry.Block)
	if got := f.start(ref); got.Err != nil {
		t.Fatal(got.Err)
	}
	f.gone(f.entry(uid).Block)
	if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); !strings.Contains(text, "hand-over "+ref) || strings.Contains(text, "crunch-lead start "+ref) {
		t.Errorf("next:\n%s", text)
	}
	if got := f.start(ref); got.Err == nil || len(f.tern.started()) != 2 {
		t.Fatalf("a third agent: %+v, starts %q", got, f.tern.started())
	}
}

func TestLettingGoOfACrunchIssueNamesItsRunningAgent(t *testing.T) {
	for name, end := range map[string]func(f agentsFixture, ref string){
		"set aside at the end of the run": func(f agentsFixture, ref string) {
			f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "Which?", Recommendation: "The first."}})
			f.change(func(r *model.CrunchRun) { f.must(r.Stop()) })
			f.drive()
		},
		"handed over by the lead": func(f agentsFixture, ref string) {
			f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: ref, Text: "Look at it."})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
			uid, ref, entry := f.working("One")
			end(f, ref)
			for _, want := range []string{"Its agent still runs", "block " + entry.Block} {
				if got := f.handedOver(uid); !strings.Contains(got, want) {
					t.Errorf("the hand-over lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestAStoppingCrunchWithoutALeadHandsOverWhatItsAgentReported(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, entry := f.working("One")
	f.report(uid, entry.Agent, "Done in the branch.")
	f.change(func(r *model.CrunchRun) { f.must(r.Stop()) })

	// No entry for the lead's block, and the agent's terminal stays open.
	f.drive()
	f.drive()
	if runs, err := ReadCrunchRuns(f.file); err != nil || len(runs) != 0 {
		t.Fatalf("the run did not end: %+v, %v", runs, err)
	}
	if got := f.handedOver(uid); !strings.Contains(got, "Branch "+entry.Branch) || !strings.Contains(got, "block "+entry.Block) {
		t.Errorf("the hand-over:\n%s", got)
	}
}

func TestAStoppingCrunchWithoutALeadStopsWaitingForAnAgentThatShowsNoWork(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, entry := f.working("One")
	f.change(func(r *model.CrunchRun) { f.must(r.Stop()) })
	at := time.Now()
	for look := range 3 {
		if got := f.entry(uid); got.Stage != model.CrunchWorking {
			t.Fatalf("let go after %d looks: %+v", look, got)
		}
		f.gateway.now = func() time.Time { return at.Add(time.Duration(look) * model.CrunchLookEvery) }
		f.drive()
	}
	if runs, err := ReadCrunchRuns(f.file); err != nil || len(runs) != 0 {
		t.Fatalf("the run did not end: %+v, %v", runs, err)
	}
	if got := f.handedOver(uid); !strings.Contains(got, "block "+entry.Block) {
		t.Errorf("the hand-over:\n%s", got)
	}
}

func TestAReportedCrunchAgentIsNotStuck(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, entry := f.working("One")
	f.report(uid, entry.Agent, "Done in the branch.")
	at := time.Now()
	for look := range 4 {
		f.gateway.now = func() time.Time { return at.Add(time.Duration(look) * model.CrunchLookEvery) }
		_, err := f.gateway.lookAtCrunch(f.ctx, f.file, f.record())
		f.must(err)
	}
	if got := f.entry(uid); !got.Progress.Reported || got.Stuck() {
		t.Fatalf("progress %+v", got.Progress)
	}
}

func TestACrunchStartThatOutlivedItsIssueClosesItsAgent(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref := f.prepared("One", "a.txt")
	f.tern.onStart = func() {
		f.change(func(r *model.CrunchRun) { f.must(r.HandOver(uid, "taken", "", false, time.Now())) })
	}
	if got := f.start(ref); got.Err == nil {
		t.Fatalf("started: %q", got.Text)
	}
	if len(f.tern.closed) != 1 || len(f.entries()) != 0 {
		t.Fatalf("closed %q, agents %+v", f.tern.closed, f.entries())
	}
}

func TestAnEndedCrunchIssuesAgentDoesNotPauseTheRun(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	_, ref, entry := f.working("One")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadHandOver, Ref: ref, Text: "Look at it."})
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadProviderError, Worker: entry.Agent, Agent: entry.Agent, Status: 401, Text: "no"})
	if run := f.record(); run.State != model.CrunchRunning {
		t.Fatalf("run %+v", run)
	}
}

// told is what the agent in block was last sent on its Issue.
func (f agentsFixture) told(uid string) string {
	f.t.Helper()
	shown, err := f.client.crunchShow(f.ctx, uid)
	f.must(err)
	return fmt.Sprint(shown.Issue.Metadata)
}

func TestCrunchAgentsAreToldToGoOnAfterAProviderError(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, _ := f.working("One")
	f.must(os.MkdirAll(filepath.Dir(f.agents), 0o700))
	_, err := UpdateAgents(f.agents, func(list []model.AgentEntry) []model.AgentEntry {
		return append(list, model.AgentEntry{Block: "7", IssueUID: f.run, Address: "tester/omp-7"})
	})
	f.must(err)
	f.change(func(r *model.CrunchRun) { r.PauseFor(model.CrunchPauseQuota, "usage limit") })

	got := f.gateway.resumeCrunch(f.ctx, model.StartCrunch{Workspace: f.repo, Actor: "tester", Resume: true}, f.file, f.record())
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	if told := f.told(uid); !strings.Contains(told, "go on with it") {
		t.Errorf("the agent was told %s", told)
	}
}

func TestAnAnsweredCrunchAgentWaitsForItsLead(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref, _ := f.working("One")
	f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadQuestion, Ref: ref, Question: model.CrunchQuestion{Text: "Which?", Recommendation: "The first."}})
	id := f.record().Questions[0].ID
	f.gateway.tellCrunchAnswered(f.ctx, f.file, f.repo, f.run, []string{id})
	if told := f.told(uid); !strings.Contains(told, "Do not go on until your lead tells you to") {
		t.Errorf("the agent was told %s", told)
	}
}

func TestACrunchPullRequestIsNotMendedBesideItsRunningAgent(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, _, entry := f.working("One")
	f.change(func(r *model.CrunchRun) {
		t := r.Issue(uid)
		t.Stage, t.PR = model.CrunchMerging, &model.CrunchPR{URL: "https://github.com/o/r/pull/1", Number: 1, Repo: "o/r", Conflict: true}
	})
	text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext})
	if !strings.Contains(text, "start no subagent for it") || !strings.Contains(text, "block "+entry.Block) {
		t.Errorf("next:\n%s", text)
	}
}

func TestANewCrunchLeadKeepsAnIssueBeingStarted(t *testing.T) {
	f := newAgentsFixture(t, model.CrunchFlags{FullAgents: true})
	uid, ref := f.prepared("One", "a.txt")
	f.tern.onStart = func() {
		// The lead that asked is replaced while its start is still at work.
		f.change(func(r *model.CrunchRun) { r.LeadBlock = "8" })
		if text := f.ok(model.CrunchLeadCall{Verb: model.CrunchLeadNext}); strings.Contains(text, "prepared again") || strings.Contains(text, "crunch-lead start "+ref) {
			t.Errorf("next during a start:\n%s", text)
		}
	}
	if got := f.start(ref); got.Err != nil {
		t.Fatal(got.Err)
	}
	if got := f.entry(uid); got.Stage != model.CrunchWorking || got.Block == "" {
		t.Errorf("entry %+v", got)
	}
}
