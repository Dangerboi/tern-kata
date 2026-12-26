//go:build !windows

package worker_test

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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/hc"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// fakeHC is an hc session in memory: terminals that live until a test finishes them (or an interrupt or a kill does),
// and switches for an hc that does not answer, a launch whose reply is lost and a terminal that ignores signals.
type fakeHC struct {
	mu                sync.Mutex
	core              string
	down              bool
	runLost           bool // Run starts the terminal and answers with an error
	runDown           bool // with runLost: hc answers nothing from then on
	runFails          bool // Run creates nothing and answers with an error
	noList            bool // List does not answer, so a lost launch cannot be looked up
	finishOnInterrupt bool
	stubborn          bool // interrupt and kill change nothing
	next, runs        int
	terms             map[string]*hc.Terminal
	interrupted       []string
	killed            []string
	removed           []string
	notSent           bool  // Send refuses everything with hc.ErrNotSent
	sendErr           error // Send fails with this after typing the text (a reply that was lost)
	sends             []sentText
	onSend            func() // called while Send types the text
	onRemove          func() // called while Remove removes a terminal
}

// sentText is one text Send typed into a terminal.
type sentText struct{ address, text, ifStatus string }

func newFakeHC() *fakeHC { return &fakeHC{core: "core-1", terms: map[string]*hc.Terminal{}} }

var errHCDown = errors.New("hc does not answer")

func (f *fakeHC) Run(_ context.Context, s hc.RunSpec) (hc.Launched, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return hc.Launched{}, errHCDown
	}
	f.runs++
	if f.runFails {
		return hc.Launched{}, errors.New("hc refused to run")
	}
	f.next++
	addr := fmt.Sprintf("term-%d", f.next)
	f.terms[addr] = &hc.Terminal{Address: addr, Name: s.Name, State: "live", Argv: slices.Clone(s.Argv), Labels: maps.Clone(s.Labels),
		CreatedMs: int64(1000 + f.next), PID: uint32(100 + f.next)}
	if f.runLost {
		f.down = f.down || f.runDown
		return hc.Launched{}, errors.New("connection lost")
	}
	return hc.Launched{Address: addr}, nil
}

func (f *fakeHC) Get(_ context.Context, address string) (hc.Terminal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return hc.Terminal{}, errHCDown
	}
	t, ok := f.terms[address]
	if !ok {
		return hc.Terminal{}, hc.ErrNotFound
	}
	return *t, nil
}

func (f *fakeHC) List(_ context.Context, all bool, labels map[string]string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down || f.noList {
		return nil, errHCDown
	}
	var out []string
	for _, addr := range slices.Sorted(maps.Keys(f.terms)) {
		t := f.terms[addr]
		match := all || t.State == "live"
		for k, v := range labels {
			match = match && t.Labels[k] == v
		}
		if match {
			out = append(out, addr)
		}
	}
	return out, nil
}

func (f *fakeHC) Read(context.Context, string, int) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return "", false, errHCDown
	}
	return "the screen", true, nil
}

func (f *fakeHC) Interrupt(_ context.Context, address string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errHCDown
	}
	f.interrupted = append(f.interrupted, address)
	if t := f.terms[address]; t != nil && f.finishOnInterrupt && !f.stubborn {
		t.State, t.Reason = "finished", "exited"
	}
	return nil
}

func (f *fakeHC) Kill(_ context.Context, address string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errHCDown
	}
	f.killed = append(f.killed, address)
	if t := f.terms[address]; t != nil && !f.stubborn {
		t.State, t.Reason = "finished", "killed"
	}
	return nil
}

func (f *fakeHC) Remove(_ context.Context, address string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errHCDown
	}
	t, ok := f.terms[address]
	if !ok {
		return hc.ErrNotFound
	}
	if t.State == "live" {
		return hc.ErrLive
	}
	delete(f.terms, address)
	f.removed = append(f.removed, address)
	if f.onRemove != nil {
		f.onRemove()
	}
	return nil
}

// Send types text into a live terminal whose status is the one asked for, as hc send does: the agent starts a new turn.
func (f *fakeHC) Send(_ context.Context, address, text, ifStatus string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return 0, errHCDown
	}
	t := f.terms[address]
	if t == nil || f.notSent || t.State != "live" || (ifStatus != "idle" && ifStatus != "done") || ifStatus == "idle" && t.Status != "idle" {
		return 0, hc.ErrNotSent
	}
	f.sends = append(f.sends, sentText{address, text, ifStatus})
	if f.onSend != nil {
		f.onSend()
	}
	if f.sendErr != nil {
		return 0, f.sendErr
	}
	t.Status = "working" // hc counts finished turns: the agent's turn ends when the test calls agentIdle
	return t.Turn, nil
}

func (f *fakeHC) sent() []sentText {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sends)
}

func (f *fakeHC) Info(context.Context) (hc.ServerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return hc.ServerInfo{}, errHCDown
	}
	return hc.ServerInfo{CoreID: f.core, Version: "0.1.23"}, nil
}

// edit changes the terminal at address as the agent or hc would.
func (f *fakeHC) edit(address string, change func(*hc.Terminal)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.terms[address])
}

func (f *fakeHC) set(change func(*fakeHC)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeHC) count() (terminals, runs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.terms), f.runs
}

// addresses are the terminals the session holds, in the order they were started.
func (f *fakeHC) addresses() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.SortedFunc(maps.Keys(f.terms), func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
}

func (f *fakeHC) removedAddresses() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.removed)
}

func (f *fakeHC) interruptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.interrupted)
}

// hcHarness is a harness whose worker.toml has the profile "agent" of kind hc (the stub program stands for the agent's
// command), and the in-memory hc session its workers share.
type hcHarness struct {
	*harness
	hc *fakeHC
}

func newHCHarness(t *testing.T) *hcHarness {
	t.Helper()
	t.Parallel()
	h := buildHarness(t)
	h.config += "[profiles.agent]\nkind = \"hc\"\nargv = [" + quote(h.stub) + ", \"--fake\"]\nmodel = \"m1\"\nmodel_flag = \"--model\"\n"
	h.dirs = workertest.WriteConfig(t, h.config)
	return &hcHarness{harness: h, hc: newFakeHC()}
}

func (h *hcHarness) startHC(hooks worker.Hooks) *running {
	return h.start(hooks, func(o *worker.Options) { o.HC = h.hc })
}

// launched starts a worker, runs a job of the hc profile and waits for its terminal, returning the run and the terminal.
func (h *hcHarness) launched(timeout int64) (r *running, uid, addr string) {
	h.t.Helper()
	job := h.kata.CreateJob(h.t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo", Timeout: timeout})
	r = h.startHC(worker.Hooks{})
	h.admitting(r)
	uid = h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	return r, uid, h.terminal()
}

func (h *hcHarness) terminal() string {
	h.t.Helper()
	var addr string
	h.eventually("the agent's terminal", func() bool {
		if list := h.hc.addresses(); len(list) > 0 {
			addr = list[len(list)-1]
		}
		return addr != ""
	})
	h.eventually("the terminal to be adopted", func() bool {
		for _, run := range h.hcRuns() {
			if run.Terminal == addr {
				return true
			}
		}
		return false
	})
	return addr
}

// hcRuns are the runs Status shows of a running worker; it asks the control socket so no worker handle is needed.
func (h *hcHarness) hcRuns() []worker.RunStatus {
	resp, err := worker.Ask(context.Background(), h.dirs, worker.Request{Op: worker.OpStatus})
	if err != nil || resp.Status == nil {
		return nil
	}
	return resp.Status.Runs
}

func (h *hcHarness) runState(uid string) worker.RunStatus {
	for _, r := range h.hcRuns() {
		if r.UID == uid {
			return r
		}
	}
	return worker.RunStatus{}
}

// pump moves the worker's clock on and gives its watch a moment to look at the terminal.
func (h *hcHarness) pump(d time.Duration) {
	h.clock.Advance(d)
	time.Sleep(40 * time.Millisecond)
}

// reported plays an agent hc follows that finished its turn.
func (h *hcHarness) reported(addr string) {
	h.hc.edit(addr, func(t *hc.Terminal) { t.Reported, t.Turn, t.Status = true, 1, "idle" })
}

func (h *hcHarness) report(uid string, attempt int, status, summary string) {
	h.t.Helper()
	var nonce string
	h.hc.mu.Lock()
	for _, t := range h.hc.terms {
		if t.Labels["tern-kata.run"] == uid && t.Labels["tern-kata.attempt"] == fmt.Sprint(attempt) {
			nonce = t.Labels["tern-kata.nonce"]
		}
	}
	h.hc.mu.Unlock()
	err := hc.WriteResult(filepath.Join(h.dirs.Runs(), uid, "result.json"), hc.Result{RunUID: uid, Attempt: attempt, Status: status, Summary: summary, Nonce: nonce})
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *hcHarness) envOf(t hc.Terminal) map[string]string {
	h.t.Helper()
	raw, err := os.ReadFile(t.Argv[3])
	if err != nil {
		h.t.Fatal(err)
	}
	var env map[string]string
	if err := json.Unmarshal(raw, &env); err != nil {
		h.t.Fatal(err)
	}
	return env
}

// settledAs waits for kata's final status and summary start.
func (h *hcHarness) settledAs(uid, status, summaryStart string) {
	h.t.Helper()
	run := h.settled(uid)
	if string(run.Status) != status || !strings.HasPrefix(run.Summary, summaryStart) {
		h.t.Fatalf("run is %q: %q, want %q starting %q", run.Status, run.Summary, status, summaryStart)
	}
}

func TestHCAPromptTooLongForOneArgumentIsHeldWithNoTerminal(t *testing.T) {
	h := newHCHarness(t)
	job := h.kata.CreateJob(h.t, h.proj, workertest.Job{Name: "agent", Prompt: strings.Repeat("x ", worker.MaxHCPromptBytes/2), Profile: "agent", Checkout: "repo"})
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to be held", func() bool { return h.runState(uid).Hold == worker.HoldInvalidPrompt })
	if got := h.hc.addresses(); len(got) != 0 {
		t.Fatalf("terminals %q started for a prompt hc cannot take", got)
	}
}

func TestHCASucceededResultSettlesTheRunAndRemovesTheTerminal(t *testing.T) {
	h := newHCHarness(t)
	r, uid, addr := h.launched(0)
	term, _ := h.hc.Get(context.Background(), addr)

	self, _ := os.Executable()
	runDir := filepath.Join(h.dirs.Runs(), uid)
	if len(term.Argv) < 9 || term.Argv[0] != self || term.Argv[1] != "worker" || term.Argv[2] != "hc-exec" || term.Argv[4] != "--" {
		t.Fatalf("argv %q", term.Argv)
	}
	tail := term.Argv[5:]
	prompt, err := os.ReadFile(filepath.Join(runDir, "prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The prompt itself is the last argument, so an agent that asks before reading outside its checkout never stops for it.
	if tail[0] != h.stub || tail[1] != "--fake" || tail[2] != "--model" || tail[3] != "m1" || tail[4] != string(prompt) ||
		!strings.HasPrefix(tail[4], "# This run\n") {
		t.Fatalf("agent argv %q", tail)
	}
	for k, want := range map[string]string{"tern-kata.executor": "laptop", "tern-kata.run": uid, "tern-kata.attempt": "1"} {
		if term.Labels[k] != want {
			t.Errorf("label %s = %q, want %q", k, term.Labels[k], want)
		}
	}
	if term.Labels["tern-kata.nonce"] == "" || !strings.HasPrefix(term.Name, "tk-") || len(term.Name) > 32 {
		t.Errorf("nonce %q, name %q", term.Labels["tern-kata.nonce"], term.Name)
	}
	env := h.envOf(term)
	if env["TERN_KATA_RESULT"] != filepath.Join(runDir, "result.json") || env["TERN_KATA_RUN"] != uid || env["TERN_KATA_ATTEMPT"] != "1" {
		t.Errorf("report names in the agent's environment: %v", env)
	}
	if step, ok := env["TERN_KATA_STEP"]; !ok || step != "" {
		t.Errorf("TERN_KATA_STEP = %q, %v; a prompt job has an empty one", step, ok)
	}
	if info, err := os.Stat(term.Argv[3]); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("env file: %v, %v", info, err)
	}
	if !strings.Contains(string(prompt), self+" worker report --status succeeded") {
		t.Errorf("prompt lacks the report section naming %s:\n%s", self, prompt)
	}

	rs := h.runState(uid)
	if rs.State != "running" || rs.Terminal != addr {
		t.Fatalf("a running hc run shows %q with terminal %q", rs.State, rs.Terminal)
	}
	if text := r.w.Status().String(); !strings.Contains(text, "terminal: "+addr) || !strings.Contains(text, "hc attach "+addr) {
		t.Errorf("worker status does not show the terminal:\n%s", text)
	}

	h.reported(addr)
	h.report(uid, 1, "succeeded", "Reviewed 3 pull requests.")
	h.settledAs(uid, "succeeded", "Reviewed 3 pull requests.")
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v, want [%s]", got, addr)
	}
	h.eventually("the terminal to leave the run's status", func() bool { return h.runState(uid).Terminal == "" })
	if _, runs := h.hc.count(); runs != 1 {
		t.Errorf("hc run was called %d times", runs)
	}
}

func TestHCAFailedResultSettlesTheRunFailedWithItsSummary(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.reported(addr)
	h.report(uid, 1, "failed", "the tests do not compile")
	h.settledAs(uid, "failed", "the tests do not compile")
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v", got)
	}
}

func TestHCAUnfollowedAgentSettlesOnlyOnceItsResultHasStoodStill(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.hc.set(func(f *fakeHC) { f.finishOnInterrupt = true })
	h.report(uid, 1, "succeeded", "first words")
	h.pump(2 * time.Second)
	h.report(uid, 1, "succeeded", "final words") // rewritten: the digest changes, so the 30 s start again
	h.pump(2 * time.Second)
	h.pump(20 * time.Second)
	if run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid); err != nil || run.Status != "running" {
		t.Fatalf("settled before the result stood still: %v, %+v", err, run)
	}
	h.pump(40 * time.Second)
	h.settledAs(uid, "succeeded", "final words")
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v", got)
	}
}

func TestHCANeedsHumanResultHoldsTheRunAndKeepsTheTerminal(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.reported(addr)
	h.report(uid, 1, "needs-human", "which of the two schemas do you want?")
	h.settledAs(uid, "unknown", "reason: needs-human\nwhich of the two schemas")
	if len(h.hc.removedAddresses()) != 0 {
		t.Errorf("a held run's terminal was removed")
	}
	h.eventually("the held run to show its terminal and its hold reported", func() bool {
		rs := h.runState(uid)
		return rs.Held && rs.Hold == worker.HoldNeedsHuman && rs.Terminal == addr && !strings.Contains(rs.ResumeRefusal, "being reported")
	})
	rs := h.runState(uid)
	if rs.Resumable || !strings.Contains(rs.ResumeRefusal, "terminal "+addr+" is still live") {
		t.Errorf("a live terminal must refuse a resume: resumable %v, %q", rs.Resumable, rs.ResumeRefusal)
	}
	issue := h.issueOf(h.kataRun(uid))
	var request string
	h.eventually("the held run's request", func() bool {
		var ok bool
		_, request, ok = h.kata.InboxRequest(t, h.proj, issue.UID, cmp.Or(issue.Owner, issue.Author))
		return ok
	})
	if !strings.Contains(request, "terminal "+addr+" is still live; stop it first") {
		t.Errorf("the request does not say why abandoning waits: %q", request)
	}
}

func TestHCAHeldRunIsResumedAsAFreshTerminalOnceTheOldOneEnded(t *testing.T) {
	h := newHCHarness(t)
	_, uid, first := h.launched(0)
	h.reported(first)
	h.report(uid, 1, "needs-human", "pick a schema")
	h.settled(uid)
	h.eventually("the hold to be reported", func() bool { rs := h.runState(uid); return rs.Held && rs.Pending == "" })
	h.hc.edit(first, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	h.eventually("the run to be resumable", func() bool { return h.runState(uid).Resumable })
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	var second string
	h.eventually("a second terminal", func() bool {
		for _, a := range h.hc.addresses() {
			if a != first {
				second = a
			}
		}
		return second != ""
	})
	term, _ := h.hc.Get(context.Background(), second)
	if term.Labels["tern-kata.attempt"] != "2" || term.Labels["tern-kata.run"] != uid {
		t.Fatalf("the resumed attempt's labels %v", term.Labels)
	}
	h.eventually("the second terminal to be adopted", func() bool { return h.runState(uid).Terminal == second })
	h.reported(second)
	h.report(uid, 2, "succeeded", "chose schema B")
	h.settledAs(uid, "succeeded", "chose schema B")
	if _, runs := h.hc.count(); runs != 2 {
		t.Errorf("hc run was called %d times, want 2", runs)
	}
}

// The agent writes its result while it is being stopped at its time limit, which holds a run nobody abandoned.
func TestHCACancelWhileTheAgentIsStoppedAtItsTimeLimitEndsTheRunCancelled(t *testing.T) {
	h := newHCHarness(t)
	r, uid, addr := h.launched(60)
	h.eventually("the terminal to be adopted", func() bool { return h.runState(uid).Terminal == addr })
	h.reported(addr)
	h.clock.Advance(61 * time.Second)
	h.eventually("the agent to be interrupted", func() bool { return h.hc.interruptCount() > 0 })
	if _, err := r.w.Abandon(context.Background(), uid, "ann"); err != nil {
		t.Fatalf("the cancel was not accepted: %v", err)
	}
	h.report(uid, 1, "succeeded", "just made it")
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	if run := h.settled(uid); run.Status != "cancelled" || !strings.HasPrefix(run.Summary, "abandoned by ann") {
		t.Fatalf("the run is %q: %q; want it cancelled by ann", run.Status, run.Summary)
	}
}

func TestHCACancelWhileANeverStartedAgentIsRemovedEndsTheRunCancelled(t *testing.T) {
	h := newHCHarness(t)
	r, uid, _ := h.launched(0)
	var asked bool
	abandoned := make(chan error, 1)
	h.hc.set(func(f *fakeHC) {
		f.finishOnInterrupt = true
		f.onRemove = func() {
			asked = true
			_, err := r.w.Abandon(context.Background(), uid, "ann")
			abandoned <- err
		}
	})
	h.clock.Advance(2*time.Minute + time.Second)
	run := h.settled(uid)
	if !asked {
		t.Fatal("the terminal was never removed")
	}
	if err := <-abandoned; err != nil {
		t.Fatalf("the cancel was not accepted: %v", err)
	}
	if run.Status != "cancelled" || !strings.HasPrefix(run.Summary, "abandoned by ann") {
		t.Fatalf("the run is %q: %q; want it cancelled by ann", run.Status, run.Summary)
	}
}

func TestHCAnAgentThatNeverStartsIsStoppedAndFailedAsNotStarted(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.finishOnInterrupt = true })
	_, uid, addr := h.launched(0)
	h.clock.Advance(2*time.Minute + time.Second)
	h.settledAs(uid, "failed", "reason: agent_not_started")
	if h.hc.interruptCount() == 0 {
		t.Error("the terminal was never interrupted")
	}
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v", got)
	}
	if _, err := os.Stat(filepath.Join(h.dirs.Runs(), uid, "output.log")); err != nil {
		t.Errorf("the screen was not kept: %v", err)
	}
}

func TestHCATimedOutStepOfAWorkflowCarriesNoReasonLineAndTheRunsSummaryLeadsWithIt(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.finishOnInterrupt = true })
	wf := h.kata.CreateWorkflow(t, h.proj, "review", workertest.Step{Key: "look", Prompt: "Look at it."})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review job", Workflow: wf.UID, Checkout: "repo", Profile: "agent", Timeout: 60})
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	addr := h.terminal()
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second)
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "failed", "reason: timeout\nWorkflow ")
	j, err := worker.NewStore(h.dirs, worker.Hooks{}).Load(uid)
	if err != nil || len(j.Steps) != 1 || strings.HasPrefix(j.Steps[0].Summary, "reason:") || !strings.Contains(j.Steps[0].Summary, "timed out after 1m0s") {
		t.Fatalf("step %+v (%v), want its own summary without a reason line", j.Steps, err)
	}
}

func TestHCAnAgentThatShowsWorkIsNotStoppedAsNotStarted(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second) // the watch sees the work
	h.pump(3 * time.Minute)
	if run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid); err != nil || run.Status != "running" {
		t.Fatalf("a working agent was stopped: %v, %+v", err, run)
	}
	if h.hc.interruptCount() != 0 {
		t.Error("a working agent was interrupted")
	}
}

func TestHCATimeoutStopProvenFailsTheRunAsTimedOut(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.finishOnInterrupt = true })
	_, uid, addr := h.launched(60)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second) // the watch sees the work
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "failed", "reason: timeout\ntimed out after 1m0s")
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v", got)
	}
}

func TestHCAnAgentThatReportedInTimeSettlesWhenTheDeadlinePassedBeforeTheWorkerLooked(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(60)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second) // the watch sees the work
	h.report(uid, 1, "succeeded", "done in time")
	reportedAt := h.clock.Now()
	if err := os.Chtimes(filepath.Join(h.dirs.Runs(), uid, "result.json"), reportedAt, reportedAt); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "succeeded", "done in time")
}

func TestHCAnAgentThatReportedAfterTheDeadlineIsHeldAsTimedOutWhileTheTerminalIsLive(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.stubborn = true })
	_, uid, addr := h.launched(60)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second)
	h.report(uid, 1, "succeeded", "too late")
	lateAt := h.clock.Now().Add(10 * time.Minute)
	if err := os.Chtimes(filepath.Join(h.dirs.Runs(), uid, "result.json"), lateAt, lateAt); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "unknown", "reason: timeout")
}

func TestHCAnAgentThatReportedAfterTheDeadlineIsHeldAsTimedOutWhenItsTerminalHasExited(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(60)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second)
	h.report(uid, 1, "succeeded", "too late")
	lateAt := h.clock.Now().Add(10 * time.Minute)
	if err := os.Chtimes(filepath.Join(h.dirs.Runs(), uid, "result.json"), lateAt, lateAt); err != nil {
		t.Fatal(err)
	}
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "unknown", "reason: timeout")
}

func TestHCAnAgentThatReportedInTimeAndExitedSettlesWhenTheDeadlinePassedBeforeTheWorkerLooked(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(60)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second)
	h.report(uid, 1, "succeeded", "done in time")
	reportedAt := h.clock.Now()
	if err := os.Chtimes(filepath.Join(h.dirs.Runs(), uid, "result.json"), reportedAt, reportedAt); err != nil {
		t.Fatal(err)
	}
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "succeeded", "done in time")
}

func TestHCATimeoutThatCannotBeProvenHoldsTheRunAndKeepsTheTerminal(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.stubborn = true })
	_, uid, addr := h.launched(60)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second) // the watch sees the work
	h.clock.Advance(61 * time.Second)
	h.settledAs(uid, "unknown", "reason: timeout")
	if len(h.hc.removedAddresses()) != 0 {
		t.Error("a terminal that could not be stopped was removed")
	}
	h.hc.mu.Lock()
	killed := len(h.hc.killed)
	h.hc.mu.Unlock()
	if killed == 0 {
		t.Error("the terminal was never killed after the interrupt's grace")
	}
	h.eventually("the held run to show its terminal", func() bool { return h.runState(uid).Terminal == addr })
}

func TestHCAChangedOccupantHoldsTheRunAndIsNeverTouched(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.hc.edit(addr, func(t *hc.Terminal) { t.PID++ }) // another terminal now stands at the address
	h.settledAs(uid, "unknown", "reason: occupant_changed")
	if h.hc.interruptCount() != 0 || len(h.hc.removedAddresses()) != 0 {
		t.Error("the worker touched a terminal that is not its own")
	}
}

func TestHCAVanishedTerminalHoldsTheRunAsLost(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.hc.set(func(f *fakeHC) { delete(f.terms, addr) })
	h.settledAs(uid, "unknown", "reason: agent_lost")
}

func TestHCAFinishedTerminalWithoutAResultHoldsTheRunAsLost(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.hc.edit(addr, func(t *hc.Terminal) { t.State, t.Reason = "finished", "exited" })
	h.settledAs(uid, "unknown", "reason: agent_lost")
	if len(h.hc.removedAddresses()) != 0 {
		t.Error("the terminal of a held run was removed")
	}
}

func TestHCAFollowedAgentThatFinishesItsTurnWithoutAResultIsHeldAsNoResult(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.reported(addr)
	h.pump(2 * time.Second) // the watch sees the finished turn
	h.clock.Advance(11 * time.Second)
	h.settledAs(uid, "unknown", "reason: no_result")
}

func TestHCAnAgentInAnErrorStateIsHeld(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Reported, t.Turn, t.Status = true, 1, "error" })
	h.settledAs(uid, "unknown", "reason: agent_error")
}

func TestHCARestartedWorkerWatchesTheSameTerminalAndSettlesOnce(t *testing.T) {
	h := newHCHarness(t)
	r1, uid, addr := h.launched(0)
	r1.stop() // the terminal outlives the worker
	if _, runs := h.hc.count(); runs != 1 {
		t.Fatalf("hc run was called %d times", runs)
	}
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.eventually("the restarted worker to show the run running", func() bool {
		rs, ok := h.runStatus(r2, uid)
		return ok && rs.State == "running" && rs.Terminal == addr
	})
	if run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid); err != nil || run.Status != "running" {
		t.Fatalf("a restart held or ended the run: %v, %+v", err, run)
	}
	h.reported(addr)
	h.report(uid, 1, "succeeded", "done after a restart")
	h.settledAs(uid, "succeeded", "done after a restart")
	if terminals, runs := h.hc.count(); runs != 1 || terminals != 0 {
		t.Errorf("after settling: %d terminals, hc run called %d times", terminals, runs)
	}
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v", got)
	}
}

func TestHCAWorkerKilledBeforeAskingHCRunsTheAgentOnce(t *testing.T) {
	h := newHCHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo"})
	c := newCrash("launching")
	r1 := h.startHC(c.hooks())
	h.admitting(r1)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	c.wait(t)
	r1.stop()
	if terminals, _ := h.hc.count(); terminals != 0 {
		t.Fatalf("a terminal exists before hc was asked: %d", terminals)
	}
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	addr := h.terminal()
	h.reported(addr)
	h.report(uid, 1, "succeeded", "launched after the crash")
	h.settledAs(uid, "succeeded", "launched after the crash")
	if _, runs := h.hc.count(); runs != 1 {
		t.Errorf("hc run was called %d times, want 1", runs)
	}
}

func TestHCALaunchWhoseReplyWasLostIsAdoptedByItsNonceNotRelaunched(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runLost, f.noList = true, true })
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo"})
	r1 := h.startHC(worker.Hooks{})
	h.admitting(r1)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("hc to have started the terminal", func() bool { n, _ := h.hc.count(); return n == 1 })
	r1.stop()
	h.hc.set(func(f *fakeHC) { f.runLost, f.noList = false, false })
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	addr := h.terminal()
	h.reported(addr)
	h.report(uid, 1, "succeeded", "adopted by nonce")
	h.settledAs(uid, "succeeded", "adopted by nonce")
	if terminals, runs := h.hc.count(); runs != 1 || terminals != 0 {
		t.Errorf("%d terminals, hc run called %d times; the lost launch must not be repeated", terminals, runs)
	}
}

func TestHCALaunchWhoseServerChangedCannotBeProvenAndIsHeld(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runLost, f.noList = true, true })
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo"})
	r1 := h.startHC(worker.Hooks{})
	h.admitting(r1)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("hc to have started the terminal", func() bool { n, _ := h.hc.count(); return n == 1 })
	r1.stop()
	h.hc.set(func(f *fakeHC) {
		f.runLost, f.noList, f.core, f.terms = false, false, "core-2", map[string]*hc.Terminal{}
	})
	h.startHC(worker.Hooks{})
	h.settledAs(uid, "unknown", "reason: launch_unproven")
	if _, runs := h.hc.count(); runs != 1 {
		t.Errorf("hc run was called %d times; an unproven launch must not be repeated", runs)
	}
}

func TestHCAnHCThatDoesNotAnswerIsWaitedOutAndSettlesNothing(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.reported(addr)
	h.report(uid, 1, "succeeded", "after the outage")
	h.hc.set(func(f *fakeHC) { f.down = true })
	for range 20 {
		h.clock.Advance(2 * time.Second)
		time.Sleep(15 * time.Millisecond)
	}
	if run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid); err != nil || run.Status != "running" {
		t.Fatalf("the run settled while hc was down: %v, %+v", err, run)
	}
	if rs := h.runState(uid); rs.State != "running" {
		t.Fatalf("the run is %q while hc is down", rs.State)
	}
	h.hc.set(func(f *fakeHC) { f.down = false })
	h.settledAs(uid, "succeeded", "after the outage")
}

func TestHCAbandoningARunningRunStopsItsTerminalAndCancelsIt(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.finishOnInterrupt = true })
	_, uid, addr := h.launched(0)
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "working" })
	h.pump(2 * time.Second) // the watch sees the work
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	h.settledAs(uid, "cancelled", "abandoned by ann")
	if h.hc.interruptCount() == 0 {
		t.Error("the terminal was never interrupted")
	}
	if got := h.hc.removedAddresses(); !slices.Equal(got, []string{addr}) {
		t.Errorf("removed terminals %v", got)
	}
}

func TestHCADoctorChecksTheHCServerWhenAProfileUsesIt(t *testing.T) {
	h := newHCHarness(t)
	check := func() worker.Check {
		report := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, HC: h.hc})
		for _, c := range report.Checks {
			if c.Subject == "hc" {
				return c
			}
		}
		t.Fatalf("no hc check in %s", report)
		return worker.Check{}
	}
	if c := check(); c.Level != "ok" || !strings.Contains(c.Detail, "core-1") {
		t.Errorf("a reachable hc: %+v", c)
	}
	h.hc.set(func(f *fakeHC) { f.down = true })
	if c := check(); c.Level != "FAIL" || !strings.Contains(c.Detail, "does not answer") {
		t.Errorf("an unreachable hc: %+v", c)
	}
}

func TestHCAResultWithAnotherLaunchsNonceIsNotAccepted(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	h.reported(addr)
	err := hc.WriteResult(filepath.Join(h.dirs.Runs(), uid, "result.json"), hc.Result{RunUID: uid, Attempt: 1, Status: "succeeded", Summary: "stray", Nonce: "other"})
	if err != nil {
		t.Fatal(err)
	}
	h.pump(2 * time.Second)
	h.pump(11 * time.Second)
	h.settledAs(uid, "unknown", "reason: no_result")
}

func TestHCAWorkerOnAnotherHCCoreKeepsTheSlotAndRefusesResumeAndAbandon(t *testing.T) {
	h := newHCHarness(t)
	r1, uid, addr := h.launched(0)
	r1.stop()
	h.hc.set(func(f *fakeHC) { f.core = "core-2" }) // the old terminal is alive in a session the worker no longer reaches
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.settledAs(uid, "unknown", "reason: agent_lost")
	h.eventually("the hold to be reported", func() bool {
		rs := h.runState(uid)
		return rs.Held && !strings.Contains(rs.ResumeRefusal, "being reported")
	})
	rs := h.runState(uid)
	if rs.Resumable || rs.Abandonable || !strings.Contains(rs.ResumeRefusal, "cannot be checked") {
		t.Fatalf("resumable %v, abandonable %v, refusal %q", rs.Resumable, rs.Abandonable, rs.ResumeRefusal)
	}
	if rs.Terminal != addr {
		t.Errorf("terminal %q", rs.Terminal)
	}
	if h.ask(worker.Request{Op: "resume", Run: uid}).Error == "" || h.ask(worker.Request{Op: "abandon", Run: uid}).Error == "" {
		t.Error("resume or abandon was accepted while the terminal cannot be checked")
	}
}

func TestHCAHeldAttemptLeavesNoEnvironmentFile(t *testing.T) {
	h := newHCHarness(t)
	_, uid, addr := h.launched(0)
	envFile := filepath.Join(h.dirs.Runs(), uid, "hc-env.json")
	if _, err := os.Stat(envFile); err != nil {
		t.Fatal(err)
	}
	h.hc.set(func(f *fakeHC) { delete(f.terms, addr) })
	h.settledAs(uid, "unknown", "reason: agent_lost")
	if _, err := os.Stat(envFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the environment file outlived the held attempt: %v", err)
	}
}

func TestHCAnHCRunThatCreatesNothingFailsTheRunWithoutAnEnvironmentFile(t *testing.T) {
	h := newHCHarness(t)
	h.hc.set(func(f *fakeHC) { f.runFails = true })
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo"})
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("hc to have been asked", func() bool { _, runs := h.hc.count(); return runs == 1 })
	for range 20 { // the watch looks for the terminal again once the client's own bound has passed
		h.clock.Advance(2 * time.Second)
		time.Sleep(15 * time.Millisecond)
	}
	h.settledAs(uid, "failed", "cannot start the agent")
	if _, runs := h.hc.count(); runs != 1 {
		t.Errorf("hc run was called %d times, want 1", runs)
	}
	if _, err := os.Stat(filepath.Join(h.dirs.Runs(), uid, "hc-env.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the environment file outlived the failed launch: %v", err)
	}
}

func TestHCAWorkflowPromptStepOnAnHCProfileReportsWithItsStepKeyAndSucceeds(t *testing.T) {
	h := newHCHarness(t)
	wf := h.kata.CreateWorkflow(t, h.proj, "review", workertest.Step{Key: "look", Prompt: "Look at it."})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review job", Workflow: wf.UID, Checkout: "repo", Profile: "agent"})
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	addr := h.terminal()
	term, _ := h.hc.Get(context.Background(), addr)
	env := h.envOf(term)
	if env[hc.EnvStep] != "look" || env[hc.EnvRun] != uid {
		t.Fatalf("the step agent's report names: %v", env)
	}
	attempt, err := strconv.Atoi(env[hc.EnvAttempt])
	if err != nil {
		t.Fatal(err)
	}
	h.reported(addr)
	err = hc.WriteResult(env[hc.EnvResult], hc.Result{RunUID: uid, Step: "look", Attempt: attempt, Status: "succeeded", Summary: "looked fine", Nonce: env[hc.EnvNonce]})
	if err != nil {
		t.Fatal(err)
	}
	run := h.settled(uid)
	if run.Status != "succeeded" || !strings.Contains(run.Summary, "looked fine") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
}

func TestAnHCRunGetsItsInputsByEnvironmentNeverInItsArgvOrJournal(t *testing.T) {
	h := newHCHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "agent", Prompt: "Do the thing.", Profile: "agent", Checkout: "repo",
		Inputs:      map[string]any{"target": map[string]any{"type": "string", "required": true}},
		InputValues: map[string]any{"target": "hunter2-value"}})
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	addr := h.terminal()
	term, err := h.hc.Get(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range term.Argv {
		if strings.Contains(arg, "hunter2-value") || strings.Contains(arg, "Inputs (data") {
			t.Errorf("terminal argv carries the input: %q", arg)
		}
	}
	if got := h.envOf(term)["KATA_INPUT_TARGET"]; got != "hunter2-value" {
		t.Errorf("KATA_INPUT_TARGET = %q", got)
	}
	raw, err := os.ReadFile(filepath.Join(h.dirs.Runs(), uid, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "hunter2-value") {
		t.Errorf("the journal holds the input value")
	}
}

func TestAnHCAgentGetsAnOmpDaemonOfItsOwn(t *testing.T) {
	t.Setenv("OMP_DAEMON_IDLE_GRACE_MS", "-1")
	t.Setenv("OMP_DAEMON_TCP", "127.0.0.1:4567")
	h := buildHarness(t) // not newHCHarness: t.Setenv rules out a parallel test
	h.config += "[profiles.agent]\nkind = \"hc\"\nargv = [" + quote(h.stub) + "]\n"
	h.dirs = workertest.WriteConfig(t, h.config)
	hch := &hcHarness{harness: h, hc: newFakeHC()}
	_, uid, addr := hch.launched(0)
	term, err := hch.hc.Get(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	env := hch.envOf(term)
	ownDaemon(t, h, uid, env["OMP_DAEMON_DIR"])
	if tcp, ok := env["OMP_DAEMON_TCP"]; tcp != " " {
		t.Errorf("OMP_DAEMON_TCP = %q (set %t), want it blank, which omp's .env files do not fill", tcp, ok)
	}
	if grace, ok := env["OMP_DAEMON_IDLE_GRACE_MS"]; grace != " " {
		t.Errorf("OMP_DAEMON_IDLE_GRACE_MS = %q (set %t), want it blank, which omp's .env files do not fill", grace, ok)
	}
}
