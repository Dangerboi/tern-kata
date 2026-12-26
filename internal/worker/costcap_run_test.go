//go:build !windows

package worker_test

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// spentBy is the cost the run's journal records.
func (h *harness) spentBy(uid string) float64 {
	h.t.Helper()
	j, err := worker.NewStore(h.dirs, worker.Hooks{}).Load(uid)
	if err != nil || j.Outcome == nil || j.Outcome.CostUSD == nil {
		h.t.Fatalf("run %s has no recorded cost: %v", uid, err)
	}
	return math.Round(*j.Outcome.CostUSD*100) / 100
}

// capFlag is the --max-cost a launch was given, "" for none.
func capFlag(launch map[string]any) string {
	args := anyStrings(launch["args"])
	if i := slices.Index(args, "--max-cost"); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// profileCap adds max_cost to the default profile, the last table of the harness's worker.toml.
func (h *harness) profileCap(value string) {
	h.t.Helper()
	h.config += "max_cost = " + value + "\n"
	h.dirs = workertest.WriteConfig(h.t, h.config)
}

func TestARunCountsItsAdvisorAndACappedOneIsGivenTheLowestCap(t *testing.T) {
	h := newHarness(t, "--stub-cost", "0.5", "--stub-side-cost", "1.5")
	h.asOmp()
	h.profileCap("3")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", MaxCost: 5})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runOnce(r, job.UID)
	if got := h.spentBy(uid); got != 2 {
		t.Fatalf("spent %v, want the turn and the advisor, each once: 2", got)
	}
	if got := capFlag(h.launches()[0]); got != "3" {
		t.Fatalf("--max-cost %q, want the profile's 3", got)
	}
}

func TestARunStoppedByTheCostGateFails(t *testing.T) {
	h := newHarness(t, "--stub-capped")
	h.asOmp()
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", MaxCost: 1})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID)
	if run.Status != "failed" || !strings.HasPrefix(run.Summary, "stopped at its cost cap: Cost cap reached") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
}

func TestAJobWithAnUnusableCapIsNotRun(t *testing.T) {
	h := newHarness(t)
	h.asOmp()
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", MaxCost: "lots"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK || !strings.Contains(resp.Error, "options.max_cost") {
		t.Fatalf("answer %+v", resp)
	}
}

func TestAResumeGivesOmpWhatIsLeftPlusWhatItsGateRestores(t *testing.T) {
	h := newHarness(t, "--stub-hang-first", "--stub-cost", "0.5", "--stub-side-cost", "1")
	h.asOmp()
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", MaxCost: 5})
	uid, _ := h.killedAt("session", job)
	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	h.settled(uid)
	if got := h.spentBy(uid); got != 1 {
		t.Fatalf("held run spent %v, want the advisor's 1", got)
	}
	// omp had recorded a turn of its own before it was stopped.
	roots, _ := filepath.Glob(filepath.Join(h.dirs.Runs(), uid, "session", "*.jsonl"))
	if len(roots) != 1 {
		t.Fatalf("session files %v", roots)
	}
	f, err := os.OpenFile(roots[0], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"type":"message","message":{"role":"assistant","usage":{"cost":{"total":0.25}}}}` + "\n")
	if cerr := f.Close(); err != nil || cerr != nil {
		t.Fatal(err, cerr)
	}
	h.eventually("the hold to be resumable", func() bool { s, ok := h.runStatus(restarted, uid); return ok && s.Resumable })
	if resp := h.ask(worker.Request{Op: "resume", Run: uid}); !resp.OK {
		t.Fatalf("resume: %+v", resp)
	}
	h.eventually("the resumed run to succeed", func() bool { return h.kataRun(uid).Status == "succeeded" })
	// Spent 1.25 of 5 leaves 3.75; omp starts at the root file's 0.25, so it is told 4.
	if got := capFlag(h.launches()[1]); got != "4" {
		t.Fatalf("--max-cost %q, want 4", got)
	}
	if got := h.spentBy(uid); got != 2.75 {
		t.Fatalf("spent %v, want both attempts, each once: 2.75", got)
	}
}

func TestARunThatSpentItsCapIsNotResumed(t *testing.T) {
	h := newHarness(t, "--stub-hang-first", "--stub-side-cost", "1.5")
	h.asOmp()
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", MaxCost: 1})
	uid, _ := h.killedAt("session", job)
	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	run := h.settled(uid)
	h.eventually("the refusal", func() bool {
		resp := h.ask(worker.Request{Op: "resume", Run: uid})
		return !resp.OK && strings.Contains(resp.Error, "spent $1.50 of its $1.00 cap; abandon it")
	})
	recipient := h.issueOf(run).Owner
	if recipient == "" {
		recipient = h.issueOf(run).Author
	}
	var request string
	h.eventually("the held run's comment and request", func() bool {
		var ok bool
		_, request, ok = h.kata.InboxRequest(t, h.proj, run.IssueUID, recipient)
		return ok && len(h.issueOf(run).Comments) == 1
	})
	for _, text := range []string{h.issueOf(run).Comments[0], request} {
		if !strings.Contains(text, "cannot be resumed: it spent $1.50 of its $1.00 cap") || !strings.Contains(text, "worker abandon "+uid) || strings.Contains(text, "worker resume ") {
			t.Errorf("a run that spent its cap tells the user %q", text)
		}
		if strings.Contains(text, "abandon it. Abandon it") {
			t.Errorf("the advice says it twice: %q", text)
		}
	}
}

// A comment is written once, so it must still name the commands after the process that blocks them ends.
func TestARunHeldWhileItsProcessLivesSavesTheCommandsForAfterwards(t *testing.T) {
	for name, c := range map[string]struct {
		cap  any
		want string
	}{
		"resumable once it ends": {nil, "Once the agent's process has ended, resume it with `tern-kata worker resume %s` or abandon it with `tern-kata worker abandon %s`."},
		"spent its cap":          {1, "Once the agent's process has ended, abandon it with `tern-kata worker abandon %s`."},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "--stub-hang-first", "--stub-side-cost", "1.5")
			h.asOmp()
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo", MaxCost: c.cap})
			uid, _ := h.killedAt("session", job)
			restarted := h.start(worker.Hooks{GroupProof: func(*worker.LaunchRecord) (worker.GroupProof, bool) {
				return worker.GroupProof{State: worker.GroupPresent}, true
			}})
			h.admitting(restarted)
			run := h.settled(uid)
			h.eventually("the held comment", func() bool { return len(h.issueOf(run).Comments) == 1 })
			want := strings.ReplaceAll(c.want, "%s", uid)
			if got := h.issueOf(run).Comments[0]; !strings.Contains(got, "process group") || !strings.HasSuffix(got, want) {
				t.Fatalf("comment %q, want it to end %q", got, want)
			}
			var status string
			h.eventually("the hold to be reported", func() bool {
				status = h.ask(worker.Request{Op: "status"}).Status.String()
				return !strings.Contains(status, "being reported")
			})
			for _, got := range []string{h.issueOf(run).Comments[0], status} {
				if !strings.Contains(got, "cannot be resumed or abandoned yet: the agent's process group") || !strings.Contains(got, "stop it first") {
					t.Errorf("the reason abandoning waits is missing: %q", got)
				}
			}
		})
	}
}

func TestAnUncheckableGroupsLongErrorDoesNotCutTheCommandsOffTheRequest(t *testing.T) {
	h := newHarness(t, "--stub-hang-first")
	h.asOmp()
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	restarted := h.start(worker.Hooks{GroupProof: func(*worker.LaunchRecord) (worker.GroupProof, bool) {
		return worker.GroupProof{State: worker.GroupUnchecked, Reason: strings.Repeat("x", 600)}, true
	}})
	h.admitting(restarted)
	run := h.settled(uid)
	recipient := cmp.Or(h.issueOf(run).Owner, h.issueOf(run).Author)
	var request string
	h.eventually("the held run's request", func() bool {
		var ok bool
		_, request, ok = h.kata.InboxRequest(t, h.proj, run.IssueUID, recipient)
		return ok
	})
	want := fmt.Sprintf("Once the agent's process has ended, resume it with `tern-kata worker resume %s` or abandon it with `tern-kata worker abandon %s`.", uid, uid)
	if len(request) > 1024 || !strings.Contains(request, "cannot be checked") || !strings.HasSuffix(request, want) {
		t.Fatalf("request of %d bytes %q, want it to end %q", len(request), request, want)
	}
}

func TestAStepStoppedByTheFlagInArgsAloneIsRetried(t *testing.T) {
	h := newHarness(t, "--stub-capped", "--max-cost", "1")
	h.asOmp()
	wf := h.kata.CreateWorkflow(t, h.proj, "flag", workertest.Step{Key: "review", Prompt: "Review.", Retries: 1})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flag", Workflow: wf.UID, Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.runWorkflow(r, job))
	if run.Status != "failed" || !strings.Contains(run.Summary, "stopped at its cost cap") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
	if n := len(h.launches()); n != 2 {
		t.Fatalf("agent launched %d times, want the retry", n)
	}
}

func TestAStepThatFailedAndUsedUpTheCapIsNotRetried(t *testing.T) {
	h := newHarness(t, "--stub-cost", "1.5", "--stub-exit", "1")
	h.asOmp()
	wf := h.kata.CreateWorkflow(t, h.proj, "spent", workertest.Step{Key: "review", Prompt: "Review.", Retries: 2})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "spent", Workflow: wf.UID, Checkout: "repo", MaxCost: 1})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.runWorkflow(r, job))
	if run.Status != "failed" || !strings.Contains(run.Summary, "the agent exited with status 1") || strings.Contains(run.Summary, "cost cap") || strings.Contains(run.Summary, "attempts") {
		t.Fatalf("run is %q: %q, want the step's own failure after one attempt", run.Status, run.Summary)
	}
}

func TestATimedOutAttemptKeepsTheCostInItsSessionFiles(t *testing.T) {
	h := newHarness(t, "--stub-side-cost", "1.5", "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "slow", Prompt: "Do it.", Checkout: "repo", Timeout: 600})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the advisor's transcript", func() bool {
		files, _ := filepath.Glob(filepath.Join(h.dirs.Runs(), uid, "session", "*", "__advisor.jsonl"))
		return len(files) == 1 && h.isRunning(r, uid)
	})
	h.clock.Advance(601 * time.Second)
	if run := h.settled(uid); run.Status != "failed" || !strings.Contains(run.Summary, "timed out") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
	if got := h.spentBy(uid); got != 1.5 {
		t.Fatalf("spent %v, want the advisor's 1.5", got)
	}
}

func TestACappedWorkflowStepIsNotRetriedAndCommandsThatDoNotDependOnItRun(t *testing.T) {
	h := newHarness(t, "--stub-capped")
	h.asOmp()
	wf := h.kata.CreateWorkflow(t, h.proj, "capped",
		workertest.Step{Key: "review", Prompt: "Review.", Retries: 2},
		workertest.Step{Key: "ship", Command: "echo ship >> order.txt", After: []string{"review"}},
		workertest.Step{Key: "tidy", Command: "echo tidy >> order.txt"},
	)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "capped", Workflow: wf.UID, Checkout: "repo", MaxCost: 1})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.runWorkflow(r, job))
	if run.Status != "failed" || !strings.Contains(run.Summary, "stopped at its cost cap") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
	if n := len(h.launches()); n != 1 {
		t.Fatalf("agent launched %d times, want no retry", n)
	}
	if got := strings.Join(h.lines("order.txt"), ","); got != "tidy" {
		t.Fatalf("commands ran %q, want only tidy", got)
	}
}

func TestAPromptStepWithNothingLeftOfTheCapDoesNotStart(t *testing.T) {
	h := newHarness(t, "--stub-cost", "1.5")
	h.asOmp()
	wf := h.kata.CreateWorkflow(t, h.proj, "two",
		workertest.Step{Key: "first", Prompt: "One."},
		workertest.Step{Key: "second", Prompt: "Two.", After: []string{"first"}, Retries: 2},
	)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "two", Workflow: wf.UID, Checkout: "repo", MaxCost: 1})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	run := h.settled(uid)
	if run.Status != "failed" || !strings.Contains(run.Summary, "stopped at its cost cap: spent $1.50 of its $1.00 cap") {
		t.Fatalf("run is %q: %q", run.Status, run.Summary)
	}
	if n := len(h.launches()); n != 1 {
		t.Fatalf("agent launched %d times, want only the first step", n)
	}
}
