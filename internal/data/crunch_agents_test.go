package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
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
		"the agent is not omp": func(f agentsFixture) {
			dirs, err := f.gateway.workerDirs()
			f.must(err)
			f.must(os.MkdirAll(dirs.Config, 0o700))
			f.must(os.WriteFile(filepath.Join(dirs.Config, AgentConfigFile), []byte("command = [\"claude\"]\n"), 0o600))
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
	f.tern.end(entry.Block)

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
