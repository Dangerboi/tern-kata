//go:build !windows

package worker_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/hc"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// A job with options.persistent_agent sends its prompt to an agent that is already running and settles from the result
// that agent reports. These tests play the agent: hc terminals in the in-memory session for an hc profile, an Agent
// record and its inbox on the job's Issue for any other.

// wakeNonce is the nonce the run's wake saved, which the agent's report command carries.
func (h *harness) wakeNonce(uid string) string {
	h.t.Helper()
	raw, err := os.ReadFile(filepath.Join(h.dirs.Runs(), uid, "run.json"))
	if err != nil {
		h.t.Fatal(err)
	}
	var j struct {
		Wake struct {
			Nonce string `json:"nonce"`
		} `json:"wake"`
	}
	if err := json.Unmarshal(raw, &j); err != nil || j.Wake.Nonce == "" {
		h.t.Fatalf("the run's journal has no wake nonce (%v)", err)
	}
	return j.Wake.Nonce
}

// wakeReport is the woken agent running `worker report`.
func (h *harness) wakeReport(uid, status, summary string) {
	h.t.Helper()
	err := hc.WriteResult(filepath.Join(h.dirs.Runs(), uid, "result.json"), hc.Result{RunUID: uid, Attempt: 1, Status: status, Summary: summary, Nonce: h.wakeNonce(uid)})
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) wakeJob(name, agent, profile string, issue worker.Issue, timeout int64) cronjob.Job {
	h.t.Helper()
	return h.kata.CreateJob(h.t, h.proj, workertest.Job{Name: name, Prompt: "Check the build.", Profile: profile, ExistingUID: issue.UID, Overlap: "forbid", PersistentAgent: agent, Timeout: timeout})
}

func (h *harness) wakeRun(job cronjob.Job) string {
	h.t.Helper()
	resp := h.ask(worker.Request{Op: "run", Job: job.UID})
	if resp.Error != "" || resp.Run == nil {
		h.t.Fatalf("run now: %q", resp.Error)
	}
	return resp.Run.RunUID
}

// wakeState is the run's state as the worker shows it, "" while it lists none.
func (h *harness) wakeState(r *running, uid string) string {
	rs, _ := h.runStatus(r, uid)
	return rs.State
}

// wakePolls gives the worker's loops a few polls of the manual clock, for a test that asserts nothing happened.
func (h *harness) wakePolls() {
	for range 12 {
		h.clock.Advance(2 * time.Second)
		time.Sleep(15 * time.Millisecond)
	}
}

// ---- hc ----

// agentTerminal is a persistent agent's terminal: live, reported, in the given status, with a foreground process.
func (h *hcHarness) agentTerminal(name, status string) string {
	h.hc.mu.Lock()
	defer h.hc.mu.Unlock()
	h.hc.next++
	addr := fmt.Sprintf("agent-%d", h.hc.next)
	h.hc.terms[addr] = &hc.Terminal{Address: addr, Name: name, State: "live", Labels: map[string]string{"tern-kata.agent": name}, Status: status, Reported: true,
		CreatedMs: 5000 + int64(h.hc.next), PID: 700 + uint32(h.hc.next), ForegroundPID: 800 + uint32(h.hc.next), Argv: []string{"omp"}}
	return addr
}

// agentIdle is the agent finishing its turn.
func (h *hcHarness) agentIdle(addr string) {
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status, t.Reported, t.Turn = "idle", true, t.Turn+1 })
}

func (h *hcHarness) untouched(addr string) {
	h.t.Helper()
	h.hc.mu.Lock()
	defer h.hc.mu.Unlock()
	if len(h.hc.interrupted)+len(h.hc.killed)+len(h.hc.removed) != 0 || h.hc.terms[addr] == nil || h.hc.terms[addr].State != "live" {
		h.t.Errorf("the borrowed terminal was touched: interrupted %v, killed %v, removed %v", h.hc.interrupted, h.hc.killed, h.hc.removed)
	}
}

func TestWakeHCDeliversThePromptOnceAndSettlesFromTheAgentsResult(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the prompt to be sent", func() bool { return len(h.hc.sent()) == 1 })

	sent := h.hc.sent()[0]
	promptFile := filepath.Join(h.dirs.Runs(), uid, "prompt.md")
	if sent.address != addr || sent.ifStatus != "idle" || sent.text != "Read "+promptFile+" and do what it says." {
		t.Fatalf("sent %+v", sent)
	}
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Scheduled wake", "TERN_KATA_STEP=''", "env TERN_KATA_RESULT=", "TERN_KATA_RUN=" + uid, "TERN_KATA_ATTEMPT=1", "TERN_KATA_NONCE=", " worker report --status succeeded", "leave the Issue open"} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	h.wakePolls()
	if state := h.wakeState(r, uid); state != "running" {
		t.Fatalf("the run is %q while the agent works", state)
	}
	h.wakeReport(uid, "succeeded", "the build is green")
	h.agentIdle(addr)
	h.settledAs(uid, "succeeded", "the build is green")
	if got := len(h.hc.sent()); got != 1 {
		t.Errorf("the prompt was sent %d times", got)
	}
	h.untouched(addr)
}

func TestWakeHCABusyAgentIsWaitedForAndWokenOnce(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "working")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.wakePolls()
	if n := len(h.hc.sent()); n != 0 {
		t.Fatalf("the prompt was sent %d times to a working agent", n)
	}
	h.hc.edit(addr, func(t *hc.Terminal) { t.Status = "done" })
	h.eventually("the prompt to be sent", func() bool { return len(h.hc.sent()) == 1 })
	if s := h.hc.sent()[0]; s.ifStatus != "done" {
		t.Errorf("sent with --if %q, want done", s.ifStatus)
	}
	h.wakePolls()
	if n := len(h.hc.sent()); n != 1 {
		t.Errorf("the prompt was sent %d times", n)
	}
	h.wakeReport(uid, "failed", "the build is red")
	h.agentIdle(addr)
	h.settledAs(uid, "failed", "the build is red")
}

func TestWakeHCATerminalThatRefusesTheSendIsBoundAgainLater(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	h.hc.set(func(f *fakeHC) { f.notSent = true })
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the run to wait for the agent", func() bool { return h.wakeState(r, uid) == "admitted" })
	h.wakePolls()
	if state := h.wakeState(r, uid); (state != "admitted" && state != "running") || len(h.hc.sent()) != 0 {
		t.Fatalf("state %q, %d sends", state, len(h.hc.sent()))
	}
	h.hc.set(func(f *fakeHC) { f.notSent = false })
	h.eventually("the prompt to be sent", func() bool { return len(h.hc.sent()) == 1 })
	h.wakeReport(uid, "succeeded", "done")
	h.agentIdle(addr)
	h.settledAs(uid, "succeeded", "done")
}

func TestWakeHCNoAgentUntilTheDeadlineFailsTheRunNotDelivered(t *testing.T) {
	h := newHCHarness(t)
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 60)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.wakePolls()
	h.clock.Advance(2 * time.Minute)
	run := h.settled(uid)
	if run.Status != "failed" || !strings.HasPrefix(run.Summary, "reason: not_delivered") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
	if n := len(h.hc.sent()); n != 0 {
		t.Errorf("%d sends", n)
	}
}

func TestWakeHCAnUncertainSendHoldsTheRunAndIsNeverRepeated(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	h.hc.set(func(f *fakeHC) { f.sendErr = fmt.Errorf("hc send: timed out") })
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r1 := h.startHC(worker.Hooks{})
	h.admitting(r1)
	uid := h.wakeRun(job)
	h.settledAs(uid, "unknown", "reason: wake_uncertain")
	r1.stop()

	h.hc.set(func(f *fakeHC) { f.sendErr = nil })
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.wakePolls()
	h.eventually("the hold to be reported", func() bool { return h.runState(uid).Abandonable })
	rs := h.runState(uid)
	if !rs.Held || rs.Hold != "wake_uncertain" || rs.Resumable || rs.ResumeRefusal == "" || !rs.Abandonable {
		t.Fatalf("run status %+v", rs)
	}
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); resp.Error == "" {
		t.Error("a resume of an uncertain wake was accepted")
	}
	if n := len(h.hc.sent()); n != 1 {
		t.Errorf("the prompt was sent %d times", n)
	}
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	h.cancelledBy(uid, "ann")
	h.untouched(addr)
}

func TestWakeHCACancelDuringAnUncertainSendLeavesTheSendErrorInTheHold(t *testing.T) {
	h := newHCHarness(t)
	h.agentTerminal("bob", "idle")
	job := h.wakeJob("nightly", "bob", "agent", h.kata.Issue(t, h.proj, "Standing review"), 0)
	var r *running
	var abandoned error
	h.hc.set(func(f *fakeHC) {
		f.sendErr = fmt.Errorf("hc send: timed out")
		f.onSend = func() { _, abandoned = r.w.Abandon(context.Background(), r.w.Status().Runs[0].UID, "ann") }
	})
	r = h.startHC(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.wakeRun(job))
	if abandoned != nil {
		t.Fatalf("the cancel was not accepted: %v", abandoned)
	}
	if run.Status != "unknown" || !strings.HasPrefix(run.Summary, "reason: wake_uncertain\n") || !strings.Contains(run.Summary, "hc send: timed out") {
		t.Fatalf("the run is %q: %q; want it held with the send error", run.Status, run.Summary)
	}
}

// cancelledBy waits for kata to hold the run as cancelled by an abandon.
func (h *harness) cancelledBy(uid, by string) {
	h.t.Helper()
	h.eventually("the run to be cancelled", func() bool {
		run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid)
		return err == nil && run.Status == "cancelled" && strings.HasPrefix(run.Summary, "abandoned by "+by)
	})
}

func TestWakeHCAWorkerKilledBeforeTheSendHoldsTheRunWithoutSending(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	c := newCrash("wake-sending")
	r1 := h.startHC(c.hooks())
	h.admitting(r1)
	uid := h.wakeRun(job)
	c.wait(t)
	r1.stop()
	if n := len(h.hc.sent()); n != 0 {
		t.Fatalf("%d sends before the kill", n)
	}
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.settledAs(uid, "unknown", "reason: wake_uncertain")
	if n := len(h.hc.sent()); n != 0 {
		t.Errorf("the restarted worker sent the prompt %d times", n)
	}
	h.untouched(addr)
}

func TestWakeHCARestartedWorkerKeepsWatchingADeliveredWake(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r1 := h.startHC(worker.Hooks{})
	h.admitting(r1)
	uid := h.wakeRun(job)
	h.eventually("the prompt to be sent", func() bool { return len(h.hc.sent()) == 1 })
	h.eventually("the delivery to be saved", func() bool { return h.wakeState(r1, uid) == "running" && h.hasDelivered(uid) })
	r1.stop()
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.wakeReport(uid, "succeeded", "finished after the restart")
	h.agentIdle(addr)
	h.settledAs(uid, "succeeded", "finished after the restart")
	if n := len(h.hc.sent()); n != 1 {
		t.Errorf("the prompt was sent %d times", n)
	}
}

// hasDelivered is whether the run's journal says its prompt was delivered.
func (h *harness) hasDelivered(uid string) bool {
	raw, err := os.ReadFile(filepath.Join(h.dirs.Runs(), uid, "run.json"))
	if err != nil {
		return false
	}
	var j struct {
		Wake struct {
			State string `json:"state"`
		} `json:"wake"`
	}
	return json.Unmarshal(raw, &j) == nil && j.Wake.State == "delivered"
}

func TestWakeHCTimeoutAfterDeliveryHoldsTheRunAndLeavesTheAgentAlone(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 60)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the prompt to be sent", func() bool { return len(h.hc.sent()) == 1 })
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.clock.Advance(2 * time.Minute)
	h.settledAs(uid, "unknown", "reason: timeout")
	h.untouched(addr)
	h.eventually("the hold to be reported", func() bool { return h.runState(uid).Resumable })
	if rs := h.runState(uid); rs.Hold != "timeout" || !rs.Abandonable {
		t.Errorf("run status %+v", rs)
	}
}

func TestWakeHCAnotherOccupantOfTheTerminalHoldsTheRun(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.hc.edit(addr, func(t *hc.Terminal) { t.PID++ })
	h.settledAs(uid, "unknown", "reason: occupant_changed")
	h.untouched(addr)
}

func TestWakeHCAnAgentThatEndsItsTurnWithoutAResultHoldsTheRun(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.agentIdle(addr)
	h.wakePolls()
	h.settledAs(uid, "unknown", "reason: no_result")
}

func TestWakeHCAnAgentThatAsksForAPersonHoldsTheRun(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.wakeReport(uid, "needs-human", "which branch?")
	h.agentIdle(addr)
	h.settledAs(uid, "unknown", "reason: needs-human")
	h.untouched(addr)
}

func TestWakeHCJobsNamingTheSameAgentTakeTurns(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	first := h.wakeJob("first", "bob", "agent", h.kata.Issue(t, h.proj, "One"), 0)
	second := h.wakeJob("second", "bob", "agent", h.kata.Issue(t, h.proj, "Two"), 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid1 := h.wakeRun(first)
	h.eventually("the first prompt to be sent", func() bool { return len(h.hc.sent()) == 1 })
	uid2 := h.wakeRun(second)
	h.eventually("the second run to wait for the agent", func() bool { return h.wakeState(r, uid2) == "admitted" })
	h.wakePolls()
	if n := len(h.hc.sent()); n != 1 {
		t.Fatalf("%d prompts sent while the first wake holds the agent", n)
	}
	if state := h.wakeState(r, uid2); state != "admitted" {
		t.Fatalf("the second run is %q, want it waiting to bind", state)
	}
	h.wakeReport(uid1, "succeeded", "first done")
	h.agentIdle(addr)
	h.settledAs(uid1, "succeeded", "first done")
	h.eventually("the second prompt to be sent", func() bool { return len(h.hc.sent()) == 2 })
	if s := h.hc.sent()[1]; !strings.Contains(s.text, uid2) {
		t.Errorf("the second send is %q, want the second run's prompt", s.text)
	}
	h.wakeReport(uid2, "succeeded", "second done")
	h.agentIdle(addr)
	h.settledAs(uid2, "succeeded", "second done")
	h.untouched(addr)
}

func TestWakeHCAbandoningADeliveredWakeCancelsItAndLeavesTheAgentAlone(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	issue := h.kata.Issue(t, h.proj, "Standing review")
	job := h.wakeJob("nightly", "bob", "agent", issue, 0)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	h.settledAs(uid, "cancelled", "abandoned by ann")
	h.untouched(addr)
}

// ---- options ----

func TestWakeOptionsThatCannotWakeAnAgentSetTheJobAside(t *testing.T) {
	h := newHCHarness(t)
	issue := h.kata.Issue(t, h.proj, "Standing review")
	for _, tc := range []struct {
		name string
		job  workertest.Job
		want string
	}{
		{"overlap allows", workertest.Job{Overlap: "allow", PersistentAgent: "bob", ExistingUID: issue.UID}, `needs overlap "forbid"`},
		{"catch up all", workertest.Job{Overlap: "forbid", Catchup: "all", PersistentAgent: "bob", ExistingUID: issue.UID, Trigger: cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600}}, `catchup "all"`},
		{"per-run Issue", workertest.Job{Overlap: "forbid", PersistentAgent: "bob"}, "existing Issue"},
		{"secrets", workertest.Job{Overlap: "forbid", PersistentAgent: "bob", ExistingUID: issue.UID, Secrets: map[string]string{"TOKEN": "token"}}, "the job's secrets cannot reach it"},
		{"bad name", workertest.Job{Overlap: "forbid", PersistentAgent: "Bob_1", ExistingUID: issue.UID}, "1 to 32 characters"},
		{"name too long", workertest.Job{Overlap: "forbid", PersistentAgent: strings.Repeat("a", 33), ExistingUID: issue.UID}, "1 to 32 characters"},
	} {
		tc.job.Name, tc.job.Prompt, tc.job.Profile = tc.name, "Check.", "agent"
		job := h.kata.CreateJob(t, h.proj, tc.job)
		r := h.startHC(worker.Hooks{})
		h.admitting(r)
		var text string
		h.eventually("the job to be set aside", func() bool {
			for _, p := range r.w.Status().Projects {
				for _, n := range p.Aside {
					if n.UID == job.UID {
						text = n.Text
					}
				}
			}
			return text != ""
		})
		if !strings.Contains(text, tc.want) {
			t.Errorf("%s: set aside as %q, want %q", tc.name, text, tc.want)
		}
		if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.Error == "" || !strings.Contains(resp.Error, tc.want) {
			t.Errorf("%s: run now answered %q, want a refusal naming %q", tc.name, resp.Error, tc.want)
		}
		r.stop()
	}
	if n := len(h.hc.sent()); n != 0 {
		t.Errorf("%d sends", n)
	}
}

// ---- omp ----

// ompAgent is a harness with this machine's Host id, a job Issue and the Agent record of the agent "bob" on it.
type ompAgent struct {
	*harness
	issue  worker.Issue
	addr   string
	hostID string
}

func newOMPAgent(t *testing.T) *ompAgent {
	t.Helper()
	t.Parallel()
	h := buildHarness(t)
	hostID, err := data.ReadHostID(h.dirs.State)
	if err != nil {
		t.Fatal(err)
	}
	a := &ompAgent{harness: h, issue: h.kata.Issue(t, h.proj, "Standing review"), addr: "bob@box:1", hostID: hostID}
	a.record("b1", "bob", hostID, a.addr)
	return a
}

// record publishes an Agent record on the Issue, as the Pane that started the agent does.
func (a *ompAgent) record(block, name, host, addr string) {
	a.t.Helper()
	a.recordFor(block, name, host, addr, "robot")
}

// recordFor is record for an agent the Pane started as another actor.
func (a *ompAgent) recordFor(block, name, host, addr, actor string) {
	a.t.Helper()
	raw, err := json.Marshal(model.AgentRecord{
		Address: addr, Host: "box", HostID: host, Block: block, Name: name, Actor: actor,
		StartedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), MessageFrom: []string{},
	})
	if err != nil {
		a.t.Fatal(err)
	}
	a.kata.PatchIssueMetadata(a.t, a.proj, a.issue.UID, map[string]any{model.AgentRecordKey(host, block): json.RawMessage(raw)})
}

// removeRecord takes the Agent record of this host's block off the Issue, as the Pane does when the agent ends.
func (a *ompAgent) removeRecord(block string) {
	a.t.Helper()
	a.kata.PatchIssueMetadata(a.t, a.proj, a.issue.UID, map[string]any{model.AgentRecordKey(a.hostID, block): nil})
}

func (a *ompAgent) slotKey() string {
	return "notify." + base64.RawURLEncoding.EncodeToString([]byte(a.addr))
}

// consume is the agent reading its inbox request.
func (a *ompAgent) consume() {
	a.t.Helper()
	a.kata.PatchIssueMetadata(a.t, a.proj, a.issue.UID, map[string]any{a.slotKey(): nil})
}

func (a *ompAgent) inbox() (from, message string, ok bool) {
	a.t.Helper()
	return a.kata.InboxRequest(a.t, a.proj, a.issue.UID, a.addr)
}

func (a *ompAgent) job(name string, timeout int64) cronjob.Job {
	return a.wakeJob(name, "bob", "", a.issue, timeout)
}

func TestWakeOMPDeliversAnInboxRequestOnceAndSettlesFromTheAgentsResult(t *testing.T) {
	a := newOMPAgent(t)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the request to arrive", func() bool { _, _, ok := a.inbox(); return ok })
	from, message, _ := a.inbox()
	if from != "robot" || message != "Read "+filepath.Join(a.dirs.Runs(), uid, "prompt.md")+" and do what it says." {
		t.Fatalf("inbox request from %q: %q", from, message)
	}
	prompt, _ := os.ReadFile(filepath.Join(a.dirs.Runs(), uid, "prompt.md"))
	for _, want := range []string{"# Scheduled wake", "TERN_KATA_NONCE=", "worker report --status succeeded"} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	a.consume() // the agent took the request: a second wake of it would write a new one
	a.wakePolls()
	if _, _, ok := a.inbox(); ok {
		t.Fatal("the request was written again")
	}
	if state := a.wakeState(r, uid); state != "running" {
		t.Fatalf("the run is %q while the agent works", state)
	}
	a.wakeReport(uid, "succeeded", "the build is green")
	run := a.settled(uid)
	if run.Status != "succeeded" || !strings.HasPrefix(run.Summary, "the build is green") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
}

func TestWakeOMPABusyAgentIsWaitedForAndWokenOnce(t *testing.T) {
	a := newOMPAgent(t)
	a.kata.PatchIssueMetadata(t, a.proj, a.issue.UID, map[string]any{a.slotKey(): map[string]any{"from": "ann", "message": "review the PR first"}})
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.wakePolls()
	if from, message, _ := a.inbox(); from != "ann" || message != "review the PR first" {
		t.Fatalf("the busy agent's request was replaced by %q: %q", from, message)
	}
	a.consume()
	a.eventually("the wake to arrive", func() bool { from, _, ok := a.inbox(); return ok && from == "robot" })
	a.consume()
	a.wakePolls()
	if _, _, ok := a.inbox(); ok {
		t.Error("the wake was written twice")
	}
	a.wakeReport(uid, "succeeded", "done")
	if run := a.settled(uid); run.Status != "succeeded" {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
}

func TestWakeOMPNoAgentOnThisHostUntilTheDeadlineFailsTheRunNotDelivered(t *testing.T) {
	a := newOMPAgent(t)
	// Bob's own record is gone; a record of that name from another host, and one of this host without an address, are not
	// agents this worker may wake.
	a.removeRecord("b1")
	a.record("b9", "bob", "hostb", "bob@elsewhere:2")
	a.record("b2", "bob", a.hostID, "")
	other := a.job("elsewhere", 60)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(other)
	a.wakePolls()
	a.clock.Advance(2 * time.Minute)
	run := a.settled(uid)
	if run.Status != "failed" || !strings.HasPrefix(run.Summary, "reason: not_delivered") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
	if _, _, ok := a.inbox(); ok {
		t.Error("a request was written")
	}
}

func TestWakeOMPAnUnconfirmedWriteHoldsTheRunAndIsNeverRepeated(t *testing.T) {
	a := newOMPAgent(t)
	r1 := a.start(worker.Hooks{AfterSave: func(point string, _ *worker.Journal) error {
		if point == "wake-sending" { // from here on kata refuses every metadata write: the request is not written
			a.kata.Fail(func(req *http.Request) bool {
				return req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/metadata")
			})
		}
		return nil
	}})
	a.admitting(r1)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the run to be held", func() bool { rs, _ := a.runStatus(r1, uid); return rs.Held })
	if rs, _ := a.runStatus(r1, uid); rs.Hold != "wake_uncertain" {
		t.Fatalf("run status %+v", rs)
	}
	r1.stop()
	a.kata.Heal()
	r2 := a.start(worker.Hooks{})
	a.admitting(r2)
	a.wakePolls()
	if _, _, ok := a.inbox(); ok {
		t.Error("the prompt was sent after the uncertain write")
	}
	a.eventually("the hold to be reported", func() bool { rs, _ := a.runStatus(r2, uid); return rs.Abandonable })
	if rs, _ := a.runStatus(r2, uid); rs.Resumable || rs.ResumeRefusal == "" {
		t.Errorf("run status %+v", rs)
	}
	if resp := a.ask(worker.Request{Op: "resume", Run: uid}); resp.Error == "" {
		t.Error("a resume of an uncertain wake was accepted")
	}
	if resp := a.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	a.cancelledBy(uid, "ann")
}

// The write landed, but neither its reply nor the read-back says so: the request must not stay and keep the agent's inbox busy.
func TestWakeOMPAnUnconfirmedRequestIsTakenOutOfTheInboxWhenTheRunIsHeld(t *testing.T) {
	a := newOMPAgent(t)
	var sending, landed, readBack atomic.Bool
	a.kata.Intercept(func(req *http.Request) bool {
		return req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/metadata") && sending.Load() && !landed.Load()
	}, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		next.ServeHTTP(httptestDiscard{}, req)
		landed.Store(true)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	a.kata.Intercept(func(req *http.Request) bool {
		return isIssueRead(req) && landed.Load() && !readBack.Swap(true)
	}, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		http.Error(w, "no", http.StatusBadRequest)
	})
	r := a.start(worker.Hooks{AfterSave: func(point string, _ *worker.Journal) error {
		if point == "wake-sending" {
			sending.Store(true)
		}
		return nil
	}})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.settledAs(uid, "unknown", "reason: wake_uncertain")
	if !readBack.Load() {
		t.Fatal("the write was not read back")
	}
	if _, _, ok := a.inbox(); ok {
		t.Fatal("the request is still in the agent's inbox")
	}
}

func TestWakeOMPAWriteThatFailedAfterLandingCountsAsDelivered(t *testing.T) {
	a := newOMPAgent(t)
	var landed bool
	remove := a.kata.Intercept(func(req *http.Request) bool {
		return req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/metadata") && !landed
	}, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		next.ServeHTTP(httptestDiscard{}, req) // the write lands, its reply is lost
		landed = true
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	defer remove()
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the request to arrive", func() bool { _, _, ok := a.inbox(); return ok })
	a.eventually("the delivery to be saved", func() bool { return a.hasDelivered(uid) })
	a.wakeReport(uid, "succeeded", "done")
	if run := a.settled(uid); run.Status != "succeeded" {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
}

// httptestDiscard swallows the reply of a request whose effect the test lets stand.
type httptestDiscard struct{}

func (httptestDiscard) Header() http.Header         { return http.Header{} }
func (httptestDiscard) Write(b []byte) (int, error) { return len(b), nil }
func (httptestDiscard) WriteHeader(int)             {}

func TestWakeOMPAWorkerKilledBeforeTheWriteHoldsTheRunWithoutWriting(t *testing.T) {
	a := newOMPAgent(t)
	c := newCrash("wake-sending")
	r1 := a.start(c.hooks())
	a.admitting(r1)
	uid := a.wakeRun(a.job("nightly", 0))
	c.wait(t)
	r1.stop()
	r2 := a.start(worker.Hooks{})
	a.admitting(r2)
	a.settledAs(uid, "unknown", "reason: wake_uncertain")
	if _, _, ok := a.inbox(); ok {
		t.Error("the restarted worker wrote the prompt")
	}
}

// settledAs waits for kata's final status and the start of the summary.
func (h *harness) settledAs(uid, status, summaryStart string) {
	h.t.Helper()
	run := h.settled(uid)
	if string(run.Status) != status || !strings.HasPrefix(run.Summary, summaryStart) {
		h.t.Fatalf("run is %q: %q, want %q starting %q", run.Status, run.Summary, status, summaryStart)
	}
}

func TestWakeOMPTimeoutAfterDeliveryHoldsTheRunAndLeavesTheAgentAlone(t *testing.T) {
	a := newOMPAgent(t)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 60))
	a.eventually("the delivery to be saved", func() bool { return a.hasDelivered(uid) })
	a.clock.Advance(2 * time.Minute)
	a.settledAs(uid, "unknown", "reason: timeout")
	if records := a.recordsOnIssue(); records != 1 {
		t.Errorf("the Issue holds %d Agent records, want the agent's one", records)
	}
}

func TestWakeOMPAResultWrittenAfterTheDeadlineHoldsTheRunAsTimedOut(t *testing.T) {
	a := newOMPAgent(t)
	r1 := a.start(worker.Hooks{})
	a.admitting(r1)
	uid := a.wakeRun(a.job("nightly", 60))
	a.eventually("the delivery to be saved", func() bool { return a.hasDelivered(uid) })
	r1.stop()
	a.wakeReport(uid, "succeeded", "too late")
	lateAt := a.clock.Now().Add(10 * time.Minute)
	if err := os.Chtimes(filepath.Join(a.dirs.Runs(), uid, "result.json"), lateAt, lateAt); err != nil {
		t.Fatal(err)
	}
	a.clock.Advance(2 * time.Minute)
	r2 := a.start(worker.Hooks{})
	a.admitting(r2)
	a.settledAs(uid, "unknown", "reason: timeout")
}

func TestWakeOMPAnAgentThatReportedInTimeSettlesWhenTheWorkerWasDownAcrossTheDeadline(t *testing.T) {
	a := newOMPAgent(t)
	r1 := a.start(worker.Hooks{})
	a.admitting(r1)
	uid := a.wakeRun(a.job("nightly", 60))
	a.eventually("the delivery to be saved", func() bool { return a.hasDelivered(uid) })
	r1.stop()
	a.wakeReport(uid, "succeeded", "done in time")
	reportedAt := a.clock.Now()
	if err := os.Chtimes(filepath.Join(a.dirs.Runs(), uid, "result.json"), reportedAt, reportedAt); err != nil {
		t.Fatal(err)
	}
	a.clock.Advance(2 * time.Minute)
	r2 := a.start(worker.Hooks{})
	a.admitting(r2)
	a.settledAs(uid, "succeeded", "done in time")
}

func (a *ompAgent) recordsOnIssue() int {
	a.t.Helper()
	issue, err := a.kata.Kata.ShowIssue(context.Background(), a.proj.ID, a.issue.UID)
	if err != nil {
		a.t.Fatal(err)
	}
	var n int
	for key := range issue.Metadata {
		if strings.HasPrefix(key, model.AgentRecordPrefix) {
			n++
		}
	}
	return n
}

func TestWakeOMPAnAgentWhoseRecordIsGoneIsLost(t *testing.T) {
	a := newOMPAgent(t)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the delivery to be saved", func() bool { return a.hasDelivered(uid) })
	a.removeRecord("b1")
	a.settledAs(uid, "unknown", "reason: agent_lost")
}

func TestWakeOMPJobsNamingTheSameAgentTakeTurns(t *testing.T) {
	a := newOMPAgent(t)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid1 := a.wakeRun(a.job("first", 0))
	a.eventually("the first request to arrive", func() bool { _, _, ok := a.inbox(); return ok })
	a.consume()
	uid2 := a.wakeRun(a.job("second", 0))
	a.wakePolls()
	if _, _, ok := a.inbox(); ok {
		t.Fatal("the second wake was written while the first holds the agent")
	}
	a.wakeReport(uid1, "succeeded", "first done")
	a.settledAs(uid1, "succeeded", "first done")
	a.eventually("the second request to arrive", func() bool { _, m, ok := a.inbox(); return ok && strings.Contains(m, uid2) })
	a.consume()
	a.wakeReport(uid2, "succeeded", "second done")
	a.settledAs(uid2, "succeeded", "second done")
}

func TestWakeOMPStatusWarnsWhenTheAgentActsForAnotherActor(t *testing.T) {
	a := newOMPAgent(t)
	a.recordFor("b1", "bob", a.hostID, a.addr, "ann")
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the delivery to be saved", func() bool { return a.hasDelivered(uid) })
	rs, _ := a.runStatus(r, uid)
	if !strings.Contains(rs.WakeNote, "ann") || !strings.Contains(rs.WakeNote, "robot") {
		t.Errorf("wake note %q", rs.WakeNote)
	}
}

func TestWakeOMPTheRequestCarriesNoTeammateAndIsClearedWhenTheRunSettles(t *testing.T) {
	a := newOMPAgent(t)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the request to arrive", func() bool { _, _, ok := a.inbox(); return ok })
	issue, err := a.kata.Kata.ShowIssue(context.Background(), a.proj.ID, a.issue.UID)
	if err != nil {
		t.Fatal(err)
	}
	if slot, _ := issue.Metadata[a.slotKey()].(map[string]any); slot["teammate"] != nil {
		t.Errorf("the wake names a teammate: %v", slot)
	}
	a.wakeReport(uid, "succeeded", "done") // the agent never read its request
	a.settledAs(uid, "succeeded", "done")
	a.eventually("the worker's own request to be cleared", func() bool { _, _, ok := a.inbox(); return !ok })
}

func TestWakeOMPANewerRequestIsNotClearedWhenTheRunSettles(t *testing.T) {
	a := newOMPAgent(t)
	r := a.start(worker.Hooks{})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the request to arrive", func() bool { _, _, ok := a.inbox(); return ok })
	a.kata.PatchIssueMetadata(t, a.proj, a.issue.UID, map[string]any{a.slotKey(): map[string]any{"from": "ann", "message": "newer"}})
	a.wakeReport(uid, "succeeded", "done")
	a.settledAs(uid, "succeeded", "done")
	a.wakePolls()
	if from, message, ok := a.inbox(); !ok || from != "ann" || message != "newer" {
		t.Fatalf("the newer request is %q %q %v", from, message, ok)
	}
}

func TestWakeOMPARequestWrittenBetweenTheProbeAndTheSendIsNotOverwritten(t *testing.T) {
	a := newOMPAgent(t)
	var once sync.Once
	written := make(chan struct{})
	r := a.start(worker.Hooks{AfterSave: func(point string, _ *worker.Journal) error {
		if point == "wake-sending" {
			once.Do(func() {
				a.kata.PatchIssueMetadata(t, a.proj, a.issue.UID, map[string]any{a.slotKey(): map[string]any{"from": "ann", "message": "first come"}})
				close(written)
			})
		}
		return nil
	}})
	a.admitting(r)
	uid := a.wakeRun(a.job("nightly", 0))
	a.eventually("the worker to bind the agent", func() bool {
		select {
		case <-written:
			return true
		default:
			return false
		}
	})
	a.wakePolls()
	if from, message, _ := a.inbox(); from != "ann" || message != "first come" {
		t.Fatalf("the slot was overwritten: %q %q", from, message)
	}
	if rs, _ := a.runStatus(r, uid); rs.Held {
		t.Fatalf("the run was held: %+v", rs)
	}
	a.consume()
	a.eventually("the wake to arrive", func() bool { from, _, ok := a.inbox(); return ok && from == "robot" })
}

func TestWakeHCAnHCThatStopsAnsweringAfterDeliveryStillEndsTheWakeAtItsDeadline(t *testing.T) {
	h := newHCHarness(t)
	h.agentTerminal("bob", "idle")
	job := h.wakeJob("nightly", "bob", "agent", h.kata.Issue(t, h.proj, "Standing review"), 60)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.hc.set(func(f *fakeHC) { f.down = true })
	h.clock.Advance(2 * time.Minute)
	h.settledAs(uid, "unknown", "reason: timeout")
}

func TestWakeHCAnAgentThatReportedInTimeSettlesWhenTheWorkerWasDownAcrossTheDeadline(t *testing.T) {
	h := newHCHarness(t)
	h.agentTerminal("bob", "idle")
	job := h.wakeJob("nightly", "bob", "agent", h.kata.Issue(t, h.proj, "Standing review"), 60)
	r1 := h.startHC(worker.Hooks{})
	h.admitting(r1)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.wakeReport(uid, "succeeded", "done in time")
	reportedAt := h.clock.Now()
	if err := os.Chtimes(filepath.Join(h.dirs.Runs(), uid, "result.json"), reportedAt, reportedAt); err != nil {
		t.Fatal(err)
	}
	r1.stop()
	h.hc.set(func(f *fakeHC) { f.down = true }) // the settlement needs no answer from hc
	h.clock.Advance(2 * time.Minute)
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.settledAs(uid, "succeeded", "done in time")
}

func TestWakeHCAResultWrittenAfterTheDeadlineStillHoldsTheRunAsTimedOut(t *testing.T) {
	h := newHCHarness(t)
	h.agentTerminal("bob", "idle")
	job := h.wakeJob("nightly", "bob", "agent", h.kata.Issue(t, h.proj, "Standing review"), 60)
	r1 := h.startHC(worker.Hooks{})
	h.admitting(r1)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	h.wakeReport(uid, "succeeded", "too late")
	lateAt := h.clock.Now().Add(10 * time.Minute)
	if err := os.Chtimes(filepath.Join(h.dirs.Runs(), uid, "result.json"), lateAt, lateAt); err != nil {
		t.Fatal(err)
	}
	r1.stop()
	h.hc.set(func(f *fakeHC) { f.down = true })
	h.clock.Advance(2 * time.Minute)
	r2 := h.startHC(worker.Hooks{})
	h.admitting(r2)
	h.settledAs(uid, "unknown", "reason: timeout")
}

func TestWakeHCAResumedTimedOutWakeSendsAgainWithANewNonceAndSettles(t *testing.T) {
	h := newHCHarness(t)
	addr := h.agentTerminal("bob", "idle")
	job := h.wakeJob("nightly", "bob", "agent", h.kata.Issue(t, h.proj, "Standing review"), 60)
	r := h.startHC(worker.Hooks{})
	h.admitting(r)
	uid := h.wakeRun(job)
	h.eventually("the delivery to be saved", func() bool { return h.hasDelivered(uid) })
	first := h.wakeNonce(uid)
	h.clock.Advance(2 * time.Minute)
	h.settledAs(uid, "unknown", "reason: timeout")
	h.eventually("the hold to be resumable", func() bool { return h.runState(uid).Resumable })
	h.agentIdle(addr) // the agent finished the turn the first prompt started
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	h.eventually("the prompt to be sent again", func() bool { return len(h.hc.sent()) == 2 })
	h.eventually("kata to show the run running again", func() bool { return h.kataRun(uid).Status == "running" })
	second := h.wakeNonce(uid)
	if second == first {
		t.Fatalf("the resumed attempt kept the nonce %q", first)
	}
	err := hc.WriteResult(filepath.Join(h.dirs.Runs(), uid, "result.json"), hc.Result{RunUID: uid, Attempt: 2, Status: "succeeded", Summary: "second try worked", Nonce: second})
	if err != nil {
		t.Fatal(err)
	}
	h.agentIdle(addr)
	h.settledAs(uid, "succeeded", "second try worked")
	h.untouched(addr)
}
