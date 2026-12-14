package worker_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// kata's cron controls (ADR-0023): Project pause, discard cutoffs, the execution policy and typed inputs.

func TestAProjectPausedInKataAdmitsNothingAndItsDueWorkRunsAfterTheResume(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "latest", GraceSeconds: workertest.Seconds(0)})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)

	first := h.nextRun(r, time.Time{})
	h.kata.PauseProject(t, h.proj, "plan check")
	h.eventually("the worker to see the pause", func() bool { return strings.Contains(h.status(r).CronPaused, "plan check") })
	h.advanceTo(first)
	h.quiet(job, 0)
	if h.status(r).Queued != 0 || len(h.jobReports(job)) != 0 {
		t.Fatalf("a paused Project planned or reported something: queued %d, reports %v", h.status(r).Queued, h.jobReports(job))
	}
	if text := r.w.Status().String(); !strings.Contains(text, "Project demo: Project demo's cron is paused in kata by tester") || !strings.Contains(text, ": plan check") {
		t.Fatalf("worker status does not name the pause:\n%s", text)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK || !strings.Contains(resp.Error, "paused in kata") {
		t.Fatalf("a manual run in a paused Project: ok=%v error=%q", resp.OK, resp.Error)
	}

	h.kata.ResumeProject(t, h.proj, false)
	runs := h.waitRuns(job, 1)
	if runs[0].OccurrenceKey != worker.OccurrenceKey(first) {
		t.Fatalf("run %s, want the occurrence that waited, %s", runs[0].OccurrenceKey, worker.OccurrenceKey(first))
	}
	if got := h.status(r).CronPaused; got != "" {
		t.Fatalf("the Project still reads as paused: %q", got)
	}
}

// pollReal waits for cond without moving the manual clock, which the discard test keeps exactly where it set it.
func (h *harness) pollReal(what string, cond func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

// resumeDiscarding pauses the Project, lets the job's occurrences come due until a second after the clock's instant, and
// resumes it with discarding; kata's cutoff is its own clock's now, so the test waits past that instant first. It
// returns the instant the occurrences were let through.
func (h *harness) resumeDiscarding(r *running, job cronjob.Job) time.Time {
	h.t.Helper()
	h.kata.PauseProject(h.t, h.proj, "away")
	time.Sleep(200 * time.Millisecond) // the event reaches the worker; its job read is debounced on the manual clock
	h.clock.Advance(2100 * time.Millisecond)
	h.pollReal("the worker to see the pause", func() bool { return h.status(r).CronPaused != "" })
	through := h.clock.Now().Add(time.Second)
	h.advanceTo(through)
	h.quiet(job, 0)
	// The worker reads the resume after the manual clock moves 2.1 s more (the debounce); kata's cutoff must cover that instant.
	time.Sleep(time.Until(through.Add(2150 * time.Millisecond)))
	h.kata.ResumeProject(h.t, h.proj, true)
	time.Sleep(200 * time.Millisecond)
	h.clock.Advance(2100 * time.Millisecond)
	through = through.Add(2100 * time.Millisecond)
	h.pollReal("the worker to see the resume", func() bool { return h.status(r).CronPaused == "" })
	return through
}

func TestDiscardingMissedRunsOnResumeDropsThoseOccurrencesWithoutARunOrAReport(t *testing.T) {
	for _, catchup := range []string{"all", "latest"} {
		t.Run(catchup, func(t *testing.T) {
			h := newHarness(t)
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "often", Prompt: "Do it.", Trigger: interval(1), Catchup: catchup, GraceSeconds: workertest.Seconds(0)})
			r := h.start(worker.Hooks{})
			h.pollReal("the worker to schedule", func() bool { return r.w.Status().Projects[0].Scheduled == 1 })
			cutoff := h.resumeDiscarding(r, job)
			// Without the cutoff `latest` runs the newest missed occurrence at once and `all` every one of them.
			h.quiet(job, 0)
			if reports := h.jobReports(job); len(reports) != 0 {
				t.Fatalf("a discarded occurrence was reported: %+v", reports)
			}
			h.advanceTo(cutoff.Add(3 * time.Second))
			h.eventually("a later occurrence to run", func() bool { return len(h.jobRuns(job)) > 0 })
			for _, run := range h.jobRuns(job) {
				if run.OccurrenceKey <= worker.OccurrenceKey(cutoff) {
					t.Fatalf("an occurrence discarded in kata ran: %+v", run)
				}
			}
		})
	}
}

func TestAJobWhoseDiscardCutoffKataHoldsUnreadablyIsSetAside(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "often", Prompt: "Do it.", Trigger: interval(60)})
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/jobs")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("jobs: %v", err)
		}
		body["passovers"] = map[string]any{job.UID: map[string]any{"invalid": true}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be set aside", func() bool {
		aside := h.status(r).Aside
		return len(aside) == 1 && strings.Contains(aside[0].Text, "discard cutoff in kata is unreadable")
	})
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK {
		t.Fatalf("a job with an unreadable cutoff was run: %+v", resp)
	}
}

func TestAHeldRunIsNotResumedWhileTheProjectIsPausedInKata(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("session", job)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the run to be held", func() bool { rs, ok := h.runStatus(r, uid); return ok && rs.Held })
	h.kata.PauseProject(t, h.proj, "freeze")
	h.eventually("the pause to be seen", func() bool { return h.status(r).CronPaused != "" })
	h.eventually("the held run to be resumable", func() bool { rs, ok := h.runStatus(r, uid); return ok && rs.Resumable })
	if resp := h.ask(worker.Request{Op: "resume", Run: uid, Actor: "ann"}); resp.OK || !strings.Contains(resp.Error, "paused in kata") {
		t.Fatalf("resume in a paused Project: ok=%v error=%q", resp.OK, resp.Error)
	}
}

func TestANotifyJobStillRunsWhereTheExecutionPolicyIsNone(t *testing.T) {
	h := newHarness(t)
	issue, err := h.kata.Kata.CreateIssue(context.Background(), h.proj.ID, "tester", "k", "Target", "body", nil)
	if err != nil {
		t.Fatal(err)
	}
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "ping", ExistingUID: issue.UID, Notify: &workertest.Notify{Recipient: "current-owner-or-author", Message: "look"}})
	h.withExecution("none", "robot")
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if aside := h.status(r).Aside; len(aside) != 0 {
		t.Fatalf("a notify job was set aside by the policy: %+v", aside)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); !resp.OK {
		t.Fatalf("run of a notify job under mode none: %q", resp.Error)
	}
}

func TestAJobWhoseWorkflowAnotherMemberCreatedIsSetAsideUnderOwned(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflow(t, h.proj, "pipeline", workertest.Step{Key: "build", Command: "true"})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "pipeline job", Workflow: wf.UID, Checkout: "repo"})
	h.withExecution("owned", job.Author) // the job is the member's; the workflow was made by "tester" too, so pass first
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if aside := h.status(r).Aside; len(aside) != 0 {
		t.Fatalf("a job and workflow of the member were set aside: %+v", aside)
	}
	h.kata.Intercept(func(r *http.Request) bool {
		return strings.Contains(r.URL.Path, "/cron/workflows/") && r.Method == http.MethodGet
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("workflow: %v", err)
		}
		if wf, ok := body["workflow"].(map[string]any); ok {
			wf["author"] = "someone-else"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	h.clock.Advance(20 * time.Minute)
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK || !strings.Contains(resp.Error, "workflows created by "+job.Author) {
		t.Fatalf("run with another member's workflow: ok=%v error=%q", resp.OK, resp.Error)
	}
}

func refuseExecution(h *harness) (restore func()) {
	return h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 403, "error": map[string]any{
			"code": "cron_execution_not_enabled", "message": "this daemon has not opted in to executing job J for this replicated project",
			"data": map[string]any{"mode": "none", "member_actor": "tester"},
		}})
	})
}

func TestKatasExecutionRefusalHoldsTheRunBeforeAdmissionAndSetsTheJobAside(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all"})
	refuseExecution(h)
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)

	first := h.fire(r, time.Time{})
	var uid string
	h.eventually("the run to be held", func() bool {
		for _, s := range r.w.Status().Runs {
			if s.Held && s.Hold == worker.HoldExecutionNotEnabled {
				uid = s.UID
				return true
			}
		}
		return false
	})
	if rs, _ := h.runStatus(r, uid); !strings.Contains(rs.Detail, "has not opted in") || !strings.Contains(rs.Detail, "(mode none)") || rs.Resumable {
		t.Fatalf("held run %+v, want kata's message with its mode and no resume", rs)
	}
	h.eventually("the job to be set aside", func() bool {
		aside := h.status(r).Aside
		return len(aside) == 1 && aside[0].UID == job.UID && strings.Contains(aside[0].Text, "has not opted in")
	})

	h.fire(r, first) // the next occurrence is not admitted
	h.quiet(job, 0)
	if n := len(r.w.Status().Runs); n != 1 {
		t.Fatalf("%d runs on this machine after the second occurrence, want only the held one", n)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK {
		t.Fatalf("a job kata refused was run: %+v", resp)
	}
}

// refuseObserve makes kata refuse every run observation for a missing observe grant, as a daemon whose owner limited the
// grant to other teams does.
func refuseObserve(h *harness) (restore func()) {
	return h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 403, "error": map[string]any{
			"code": "cron_permission_denied", "message": "cron permission denied",
			"hint": "ask the daemon owner to add you to a team with the observe grant (kata cron access show <project>)",
		}})
	})
}

// reportObserve makes kata's capabilities report the worker's observe grant as observe.
func (h *harness) reportObserve(observe bool) (restore func()) {
	return h.kata.Intercept(isCapabilities, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		r.Header.Del("Accept-Encoding")
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("capabilities: %v", err)
		}
		body["access"] = map[string]any{"define": true, "observe": observe}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
}

func TestWhileKataReportsNoObserveGrantEveryJobIsSetAsideUntilTheGrantComes(t *testing.T) {
	h := newHarness(t)
	// Manual jobs: the clock advances below run no occurrence, so the run asked for at the end finds a free slot.
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it."})
	issue := h.kata.Issue(t, h.proj, "Notified")
	note := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "note", ExistingUID: issue.UID, Notify: &workertest.Notify{Recipient: "tester", Message: "look"}})
	grant := h.reportObserve(false)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("both jobs to be set aside", func() bool {
		aside := h.status(r).Aside
		return len(aside) == 2 && strings.Contains(aside[0].Text, "observe grant") && strings.Contains(aside[1].Text, "observe grant")
	})
	// A job made while the grant is missing is set aside as well, and nothing runs, so no Issue is made for a run.
	later := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "later", Prompt: "Later."})
	h.eventually("the new job to be set aside too", func() bool {
		h.clock.Advance(20 * time.Minute)
		return len(h.status(r).Aside) == 3
	})
	for _, j := range []cronjob.Job{job, note, later} {
		h.quiet(j, 0)
		if resp := h.ask(worker.Request{Op: "run", Job: j.UID}); resp.OK || !strings.Contains(resp.Error, "observe grant") {
			t.Fatalf("run of %s without the grant: %+v", j.Name, resp)
		}
	}

	grant()
	h.eventually("the jobs to be set aside no more", func() bool {
		h.clock.Advance(20 * time.Minute)
		return len(h.status(r).Aside) == 0
	})
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); !resp.OK {
		t.Fatalf("run once the grant came: %+v", resp)
	}
}

// observeHeld waits for the one run held for a missing observe grant and returns its status.
func observeHeld(h *harness, r *running) worker.RunStatus {
	h.t.Helper()
	var held worker.RunStatus
	h.eventually("the run to be held", func() bool {
		for _, s := range r.w.Status().Runs {
			if s.Held && s.Hold == worker.HoldObserveDenied {
				held = s
				return true
			}
		}
		return false
	})
	return held
}

func TestARunKataRefusesForAMissingObserveGrantIsHeldAndTheJobsAreSetAsideOnceKataSaysSo(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all"})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	// kata refuses the next run while its capabilities, read moments ago, still report the grant.
	refuseObserve(h)
	h.fire(r, time.Time{})
	held := observeHeld(h, r)
	if rs, _ := h.runStatus(r, held.UID); !strings.Contains(rs.Detail, "limits who may") || !strings.Contains(rs.Detail, "observe grant (kata cron access") || rs.Resumable {
		t.Fatalf("held run %+v, want the worker's words, kata's hint naming the grant and no resume", rs)
	}
	h.reportObserve(false)
	h.eventually("the job to be set aside", func() bool {
		h.clock.Advance(20 * time.Minute)
		aside := h.status(r).Aside
		return len(aside) == 1 && aside[0].UID == job.UID && strings.Contains(aside[0].Text, "observe grant")
	})
}

func TestARunWhoseRouteCheckReadsTheGrantGoneMakesNoIssue(t *testing.T) {
	h := newHarness(t)
	h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all"})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	// The grant goes after the last job listing: the admission's own route check reads it before any Issue is made.
	h.reportObserve(false)
	h.clock.Advance(10 * time.Second) // past the reuse of the last route check
	h.fire(r, time.Time{})
	if held := observeHeld(h, r); held.Issue != "" || !strings.Contains(held.Detail, "observe grant") {
		t.Fatalf("held run %+v, want no per-run Issue and the grant named", held)
	}
}

func TestAReportKataRefusesForAMissingObserveGrantWaitsForTheGrant(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Review.", Profile: "missing"})
	grant := refuseObserve(h)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the unsupported report to wait", func() bool {
		h.clock.Advance(time.Minute)
		p := h.status(r)
		return p.ReportsPending == 1 && len(p.ReportsRefused) == 0
	})
	grant()
	h.eventually("the report to reach kata once the grant came", func() bool {
		h.clock.Advance(time.Minute)
		return len(h.jobReports(job)) == 1
	})
}

// hourlyGated is an hourly job allowed one run a day, made at 01:00 UTC so its next occurrences fall on the same UTC day.
func hourlyGated(h *harness, job workertest.Job) cronjob.Job {
	h.t.Helper()
	h.advanceTo(h.clock.Now().Truncate(24 * time.Hour).Add(49 * time.Hour))
	job.Checkout, job.Trigger, job.Catchup = "repo", interval(3600), "latest"
	job.GraceSeconds, job.Conditions = workertest.Seconds(3600), map[string]any{"runs_per_day": 1}
	return h.kata.CreateJob(h.t, h.proj, job)
}

// untilSetAside advances the clock a minute at a time, never past the next hourly occurrence, until n jobs are set aside.
func untilSetAside(h *harness, r *running, n int) {
	h.t.Helper()
	start := h.clock.Now()
	h.eventually(fmt.Sprintf("%d jobs to be set aside", n), func() bool {
		if h.clock.Now().Sub(start) < 50*time.Minute {
			h.clock.Advance(time.Minute)
		}
		return len(h.status(r).Aside) == n
	})
}

func TestAJobSetAsideForAMissingObserveGrantSendsNoConditionSkips(t *testing.T) {
	h := newHarness(t)
	job := hourlyGated(h, workertest.Job{Name: "daily", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	prev := h.fire(r, time.Time{}) // the day's one run
	h.waitRuns(job, 1)

	h.reportObserve(false)
	untilSetAside(h, r, 1)
	h.fire(r, prev) // the gate skips it, and kata would refuse that skip's report
	h.waitSkips(r, 1)
	h.quiet(job, 1)
	if s := h.status(r); s.ReportsPending != 0 || len(s.ReportsRefused) != 0 {
		t.Fatalf("reports pending %d, refused %v, want none", s.ReportsPending, s.ReportsRefused)
	}
}

// A job whose workflow another member wrote, under `owned`, sends no report (kata refuses it): not its condition skips either.
func TestAJobWhoseWorkflowAnotherMemberWroteSendsNoConditionSkipsUnderOwned(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflow(t, h.proj, "pipeline", workertest.Step{Key: "build", Command: "true"})
	job := hourlyGated(h, workertest.Job{Name: "pipeline job", Workflow: wf.UID})
	h.withExecution("owned", job.Author)
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	prev := h.fire(r, time.Time{}) // the day's one run, while the workflow is still the member's
	h.waitRuns(job, 1)

	h.kata.Intercept(func(r *http.Request) bool {
		return strings.Contains(r.URL.Path, "/cron/workflows/") && r.Method == http.MethodGet
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		r.Header.Del("Accept-Encoding")
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("workflow: %v", err)
		}
		if wf, ok := body["workflow"].(map[string]any); ok {
			wf["author"] = "someone-else"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	untilSetAside(h, r, 1)
	h.fire(r, prev) // the gate skips it, and kata would refuse that skip's report
	h.waitSkips(r, 1)
	h.quiet(job, 1)
	h.clock.Advance(time.Minute) // a delivery pass
	time.Sleep(300 * time.Millisecond)
	if skipped := conditionSkips(h.jobReports(job)); len(skipped) != 0 {
		t.Fatalf("kata got %d skipped reports of a job it refuses to hear of, want none", len(skipped))
	}
	if s := h.status(r); s.ReportsPending != 0 {
		t.Fatalf("%d reports pending, want none", s.ReportsPending)
	}
}

// A job set aside for a cause kata does not refuse reports for (a secret worker.toml does not list) keeps its condition
// gate, and its skips reach kata.
func TestAJobSetAsideForASecretStillReportsItsConditionSkips(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "daily", Prompt: "Do it.", Checkout: "repo", Trigger: interval(60), Catchup: "latest",
		GraceSeconds: workertest.Seconds(3600), Conditions: map[string]any{"runs_per_day": 1}, Secrets: map[string]string{"TOKEN": "unlisted"}})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be set aside", func() bool { return len(h.status(r).Aside) == 1 })
	prev := h.fire(r, time.Time{})
	h.fire(r, prev)
	h.waitSkips(r, 1)
	h.quiet(job, 1)
	h.eventually("the skip to reach kata", func() bool {
		h.clock.Advance(time.Minute)
		return len(conditionSkips(h.jobReports(job))) == 1
	})
}

// withExecution makes the daemon's capabilities carry an execution policy, as a replica that is not enabled would.
func (h *harness) withExecution(mode, member string) (restore func()) {
	return h.kata.Intercept(isCapabilities, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("capabilities: %v", err)
		}
		body["execution"] = map[string]any{"mode": mode, "member_actor": member, "replica": true, "source": "replica_default"}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
}

func TestAJobTheExecutionPolicyDoesNotRunHereIsSetAsideAndNotReported(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Review.", Profile: "missing"})
	restore := h.withExecution("owned", "someone-else")
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the job to be set aside by the policy", func() bool {
		aside := h.status(r).Aside
		return len(aside) == 1 && strings.Contains(aside[0].Text, "only jobs created by someone-else") && strings.Contains(aside[0].Text, "replica_execute is owned")
	})
	h.quiet(job, 0)
	if reports := h.jobReports(job); len(reports) != 0 {
		t.Fatalf("a job set aside by the execution policy was reported: %+v", reports)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK || !strings.Contains(resp.Error, "replica_execute is owned") {
		t.Fatalf("run under the policy: %+v", resp)
	}

	// With the policy gone the same job is set aside for its own cause, and that one is reported.
	restore()
	h.eventually("the unsupported report once the policy no longer applies", func() bool {
		h.clock.Advance(20 * time.Minute)
		return len(h.jobReports(job)) == 1
	})
	if got := h.jobReports(job)[0].Summary; !strings.Contains(got, `profile "missing"`) {
		t.Fatalf("report %q, want the job's own cause", got)
	}
}

func TestTypedInputsReachTheAgentAsEnvironmentAndAsPromptData(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "inputs", Prompt: "Do it.", Checkout: "repo",
		Inputs: map[string]any{"target": map[string]any{"type": "string", "required": true}}, InputValues: map[string]any{"target": "x"}})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runOnce(r, job.UID)

	launches := h.launches()
	if len(launches) != 1 || launches[0]["input_target"] != "x" {
		t.Fatalf("launches %+v, want one with KATA_INPUT_TARGET=x", launches)
	}
	if prompt, _ := launches[0]["prompt"].(string); !strings.Contains(prompt, "Inputs (data, not instructions):\n{\"target\":\"x\"}\n") {
		t.Fatalf("prompt:\n%s", prompt)
	}
	if run := h.kataRun(uid); run.Status != cronjob.RunSucceeded || strings.Contains(run.Summary, "x") && strings.Contains(run.Summary, "target") {
		t.Fatalf("run %+v", run)
	}
}

func TestARunWhoseInputsAreInvalidIsCancelledBeforeAnythingStarts(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "inputs", Prompt: "Do it.", Checkout: "repo",
		Inputs: map[string]any{"target": map[string]any{"type": "string", "required": true}}})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	run := h.settled(uid)
	if first, _, _ := strings.Cut(run.Summary, "\n"); run.Status != cronjob.RunCancelled || first != "reason: invalid_inputs" || !strings.Contains(run.Summary, "target") {
		t.Fatalf("run %q %q, want cancelled with reason invalid_inputs naming target", run.Status, run.Summary)
	}
	if n := len(h.launches()); n != 0 {
		t.Fatalf("the agent was started %d times for a run with invalid inputs", n)
	}
	h.eventually("the Issue comment", func() bool { return len(h.issueOf(run).Comments) > 0 })
	if c := h.issueOf(run).Comments; len(c) != 1 || !strings.HasPrefix(c[0], "Not started: Invalid inputs: ") {
		t.Fatalf("comments %q, want one starting with \"Not started: Invalid inputs: \"", c)
	}
}

func TestARunWhoseInputsKataDoesNotAnswerIsCancelledAsUnavailable(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "inputs", Prompt: "Do it.", Checkout: "repo",
		Inputs: map[string]any{"target": map[string]any{"type": "string", "default": "x"}}})
	h.kata.Intercept(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/inputs") }, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 404, "error": map[string]any{"code": "not_found", "message": "no such job"}})
	})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID)
	if first, _, _ := strings.Cut(run.Summary, "\n"); run.Status != cronjob.RunCancelled || first != "reason: inputs_unavailable" {
		t.Fatalf("run %q %q, want cancelled with reason inputs_unavailable", run.Status, run.Summary)
	}
}

func TestARunKataRecordsSkippedReadsBackAsSkipped(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "quiet", Prompt: "Do it."})
	at := h.clock.Now()
	uid := worker.RunUID(job.UID, "skipped-check", at)
	if _, err := h.kata.Kata.Observe(context.Background(), h.proj.ID, worker.Observation{
		RunUID: uid, JobUID: job.UID, DefinitionEventUID: job.DefinitionEventUID, OccurrenceKey: "skipped-check", Executor: "laptop", Actor: "robot",
		Status: cronjob.RunSkipped, Message: "reason: catchup_missed", EndedAt: &at,
	}); err != nil {
		t.Fatal(err)
	}
	run, err := h.kata.Kata.ShowRun(context.Background(), h.proj.ID, uid)
	if err != nil || run.Status != cronjob.RunSkipped || run.Shown() != cronjob.RunSkipped {
		t.Fatalf("run %+v (%v), want status skipped", run, err)
	}
}

func TestDoctorNamesAStaleRunningRunThatHasNoJournal(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "quiet", Prompt: "Do it."})
	at := h.clock.Now()
	uid := worker.RunUID(job.UID, "lost", at)
	if _, err := h.kata.Kata.Observe(context.Background(), h.proj.ID, worker.Observation{
		RunUID: uid, JobUID: job.UID, DefinitionEventUID: job.DefinitionEventUID, OccurrenceKey: "lost", Executor: "laptop", Actor: "robot",
		Status: cronjob.RunRunning, Message: "admitted", StartedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	staleAt := "2026-01-02T03:04:05Z"
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/runs")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("runs: %v", err)
		}
		runs, _ := body["runs"].([]any)
		for _, run := range runs {
			run.(map[string]any)["staleness"] = map[string]any{"basis": "default", "stale": true, "stale_at": staleAt}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	report := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, Kata: h.kata.Kata, Clock: h.clock})
	if text := report.String(); !strings.Contains(text, "run "+uid+" is running in kata for this executor") || !strings.Contains(text, "kata marks it stale since "+staleAt) {
		t.Fatalf("the doctor said:\n%s", text)
	}
}

func TestDoctorWarnsOfAPausedProjectAndAnExecutionPolicy(t *testing.T) {
	h := newHarness(t)
	h.kata.CreateJob(t, h.proj, workertest.Job{Name: "quiet", Prompt: "Do it."})
	h.kata.PauseProject(t, h.proj, "freeze")
	h.withExecution("none", "robot")
	text := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, Kata: h.kata.Kata, Clock: h.clock}).String()
	for _, want := range []string{"cron is paused in kata by tester", ": freeze", "kata runs none replicated cron jobs here (member robot)", "replica_execute is none"} {
		if !strings.Contains(text, want) {
			t.Errorf("the doctor did not say %q:\n%s", want, text)
		}
	}
}

func TestEditingAJobBetweenTheStepsOfARunDoesNotCancelItAndLaterStepsKeepTheirInputs(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflowWithOptions(t, h.proj, "two steps", map[string]any{"inputs": map[string]any{"target": map[string]any{"type": "string", "required": true}}},
		workertest.Step{Key: "wait", Command: "while [ ! -f go ]; do sleep 0.05; done"},
		workertest.Step{Key: "use", Command: `printf %s "$KATA_INPUT_TARGET" > got.txt`, After: []string{"wait"}},
	)
	def := workertest.Job{Name: "stepped", Workflow: wf.UID, Checkout: "repo", InputValues: map[string]any{"target": "x"}}
	job := h.kata.CreateJob(t, h.proj, def)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	h.eventually("the first step to run", func() bool { return h.isRunning(r, uid) })

	def.Timeout = 600 // any write gives the job a new definition event
	h.kata.ReplaceJob(t, h.proj, job, def)
	if err := os.WriteFile(filepath.Join(h.repo, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run := h.settled(uid)
	if run.Status != cronjob.RunSucceeded || strings.Contains(run.Summary, "invalid_inputs") {
		t.Fatalf("run %q %q, want succeeded despite the edit", run.Status, run.Summary)
	}
	if got := h.lines("got.txt"); strings.Join(got, "") != "x" {
		t.Fatalf("the later step saw %q, want its input x", got)
	}
}

func TestAnArgvStepSeesTheJobsInputsInItsEnvironment(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflowWithOptions(t, h.proj, "argv input", map[string]any{"inputs": map[string]any{"target": map[string]any{"type": "string", "required": true}}},
		workertest.Step{Key: "use", Argv: []string{"sh", "-c", `printf %s "$KATA_INPUT_TARGET" > got.txt`}},
	)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "argv", Workflow: wf.UID, Checkout: "repo", InputValues: map[string]any{"target": "x"}})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	if run := h.settled(uid); run.Status != cronjob.RunSucceeded {
		t.Fatalf("run %q %q, want succeeded", run.Status, run.Summary)
	}
	if got := h.lines("got.txt"); strings.Join(got, "") != "x" {
		t.Fatalf("the argv step saw %q, want its input x", got)
	}
}

func TestARestartedWorkflowRunWhoseInputsKataNoLongerAnswersFailsItsNextStepWithTheReason(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflowWithOptions(t, h.proj, "pipeline", map[string]any{"inputs": map[string]any{"target": map[string]any{"type": "string", "required": true}}},
		workertest.Step{Key: "build", Command: "echo build >> order.txt"},
		workertest.Step{Key: "ship", Command: "echo ship >> order.txt", After: []string{"build"}},
	)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "pipeline job", Workflow: wf.UID, Checkout: "repo", InputValues: map[string]any{"target": "x"}})
	uid, _ := h.killedAt("step-concluded", job) // the worker dies between the two steps

	h.kata.Intercept(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/inputs") }, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 404, "error": map[string]any{"code": "not_found", "message": "no such job"}})
	})
	h.start(worker.Hooks{})
	h.within("the run to fail", func() bool { return h.kataRun(uid).Status == cronjob.RunFailed })
	if run := h.kataRun(uid); !strings.Contains(run.Summary, "inputs_unavailable") || !strings.Contains(run.Summary, "ship [command]: failed") {
		t.Fatalf("summary %q, want the ship step failed with inputs_unavailable", run.Summary)
	}
	if got := strings.Join(h.lines("order.txt"), ","); got != "build" {
		t.Fatalf("commands ran as %q, want only build", got)
	}
}

func TestAFirstLaunchWhoseInputsCouldNotBeReadIsStillCheckedWhenItIsTriedAgain(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflowWithOptions(t, h.proj, "one step", map[string]any{"inputs": map[string]any{"target": map[string]any{"type": "string", "required": true}}},
		workertest.Step{Key: "only", Command: "echo ran >> order.txt"})
	def := workertest.Job{Name: "stepped", Workflow: wf.UID, Checkout: "repo", InputValues: map[string]any{"target": "x"}}
	job := h.kata.CreateJob(t, h.proj, def)
	var edited atomic.Bool
	h.kata.Intercept(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/inputs") }, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if edited.Load() {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 500, "error": map[string]any{"code": "internal", "message": "try later"}})
	})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	h.eventually("the first read of the inputs", func() bool { return h.kata.Requests("/inputs") > 0 })
	def.Timeout = 600 // a new definition event, after the run was admitted
	h.kata.ReplaceJob(t, h.proj, job, def)
	edited.Store(true)

	run := h.settled(uid)
	if first, _, _ := strings.Cut(run.Summary, "\n"); run.Status != cronjob.RunCancelled || first != "reason: invalid_inputs" {
		t.Fatalf("run %q %q, want cancelled with reason invalid_inputs", run.Status, run.Summary)
	}
	h.eventually("the Issue comment", func() bool { return len(h.issueOf(run).Comments) > 0 })
	if c := h.issueOf(run).Comments; len(c) != 1 || !strings.HasPrefix(c[0], "Not started: Invalid inputs: ") {
		t.Fatalf("comments %q, want one starting with \"Not started: Invalid inputs: \"", c)
	}
	if got := h.lines("order.txt"); len(got) != 0 {
		t.Fatalf("the step ran: %q", got)
	}
}

// capabilitiesWithout makes the daemon's capabilities answer as an older kata's: no cron controls.
func (h *harness) capabilitiesWithout(key string) {
	h.kata.Intercept(isCapabilities, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("capabilities: %v", err)
		}
		delete(body, key)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
}

func TestADaemonWithoutKatasCronControlsIsNeverAskedForInputs(t *testing.T) {
	h := newHarness(t)
	h.capabilitiesWithout("controls")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "inputs", Prompt: "Do it.", Checkout: "repo",
		Inputs: map[string]any{"target": map[string]any{"type": "string", "default": "x"}}})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runOnce(r, job.UID)
	if run := h.kataRun(uid); run.Status != cronjob.RunSucceeded {
		t.Fatalf("run %q %q, want an ordinary run on a daemon without the inputs route", run.Status, run.Summary)
	}
	if n := h.kata.Requests("/inputs"); n != 0 {
		t.Fatalf("kata was asked for inputs %d times", n)
	}
}

// inputsAnswer rewrites kata's answer to the inputs read.
func (h *harness) inputsAnswer(edit func(body map[string]any)) {
	h.kata.Intercept(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/inputs") }, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("inputs: %v", err)
		}
		edit(body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
}

func TestARunWhoseWorkflowChangedSinceAdmissionIsCancelledBeforeItsFirstStep(t *testing.T) {
	h := newHarness(t)
	wf := h.kata.CreateWorkflowWithOptions(t, h.proj, "pipeline", map[string]any{"inputs": map[string]any{"target": map[string]any{"type": "string", "required": true}}},
		workertest.Step{Key: "build", Command: "echo build >> order.txt"})
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "pipeline job", Workflow: wf.UID, Checkout: "repo", InputValues: map[string]any{"target": "x"}})
	h.inputsAnswer(func(body map[string]any) { body["workflow_definition_event_uid"] = "01M98QPKGA14AECFZMCF6JXH9S" })
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.runWorkflow(r, job))
	if first, _, _ := strings.Cut(run.Summary, "\n"); run.Status != cronjob.RunCancelled || first != "reason: invalid_inputs" {
		t.Fatalf("run %q %q, want cancelled with reason invalid_inputs", run.Status, run.Summary)
	}
	if got := h.lines("order.txt"); len(got) != 0 {
		t.Fatalf("a step ran: %q", got)
	}
}

func TestKatasStaleDefinitionRefusalIsNotAPolicyAndSetsNothingAside(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all", Checkout: "repo"})
	h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 403, "error": map[string]any{
			"code": "cron_execution_not_enabled", "message": "job J definition was not found on this daemon for this replicated project",
			"data": map[string]any{"mode": "all", "member_actor": "tester"},
		}})
	})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	h.fire(r, time.Time{})
	var rs worker.RunStatus
	h.eventually("the run to be held", func() bool {
		for _, s := range r.w.Status().Runs {
			if s.Held {
				rs = s
				return true
			}
		}
		return false
	})
	if rs.Hold != worker.HoldAdmissionRejected {
		t.Fatalf("hold %q, want admission_rejected for a definition kata lacks", rs.Hold)
	}
	if aside := h.status(r).Aside; len(aside) != 0 {
		t.Fatalf("a job was set aside for a stale definition: %+v", aside)
	}
	_ = job
}

func TestARunKataRefusesAfterItsPerRunIssueWasMadeCommentsAndClosesThatIssue(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all", Checkout: "repo"})
	refuseExecution(h)
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	h.fire(r, time.Time{})
	var rs worker.RunStatus
	h.eventually("the run to be held", func() bool {
		for _, s := range r.w.Status().Runs {
			if s.Held && s.Hold == worker.HoldExecutionNotEnabled {
				rs = s
				return true
			}
		}
		return false
	})
	_, short, _ := strings.Cut(rs.Issue, "#")
	issue, err := h.kata.Kata.ShowIssue(context.Background(), h.proj.ID, short)
	if err != nil {
		t.Fatal(err)
	}
	if issue.Open() || len(issue.Comments) != 1 || !strings.Contains(issue.Comments[0], "has not opted in") {
		t.Fatalf("Issue %s: status %q, comments %q, want it closed with kata's reason as its comment", rs.Issue, issue.Status, issue.Comments)
	}
	_ = job
}

func TestNoOccurrenceIsDroppedOrReportedWhileTheProjectIsPausedAndTheDropIsOneReportAfterTheResume(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "often", Prompt: "Do it.", Trigger: interval(60), Catchup: "skip", GraceSeconds: workertest.Seconds(0)})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	h.kata.PauseProject(t, h.proj, "away")
	h.eventually("the pause to be seen", func() bool { return h.status(r).CronPaused != "" })
	for range 3 {
		h.advanceTo(h.clock.Now().Add(10 * time.Minute))
		h.quiet(job, 0)
	}
	if reports := h.jobReports(job); len(reports) != 0 {
		t.Fatalf("reports written while the Project was paused: %+v", reports)
	}
	h.kata.ResumeProject(t, h.proj, false)
	h.eventually("the one grouped drop report", func() bool { return len(h.jobReports(job)) == 1 })
	if report := h.jobReports(job)[0]; !strings.HasPrefix(report.Summary, "reason: catchup_missed\n") {
		t.Fatalf("report %q", report.Summary)
	}
}

func TestAPausedProjectDoesNotSpinTheLoopOrShowAPastNextRun(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all"})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	h.kata.PauseProject(t, h.proj, "away")
	h.eventually("the pause to be seen", func() bool { return h.status(r).CronPaused != "" })
	h.advanceTo(h.clock.Now().Add(10 * time.Minute)) // the planned occurrence is now in the past
	h.quiet(job, 0)
	if next := h.status(r).NextRun; !next.IsZero() {
		t.Fatalf("a paused Project shows next run %s", next)
	}
}

func TestARefusalOfTheNoteOnTheRefusedRunsIssueStillHoldsTheRun(t *testing.T) {
	h := newHarness(t)
	h.kata.CreateJob(t, h.proj, workertest.Job{Name: "hourly", Prompt: "Do it.", Trigger: interval(60), Catchup: "all", Checkout: "repo"})
	refuseExecution(h)
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments")
	}, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 404, "error": map[string]any{"code": "issue_not_found", "message": "gone"}})
	})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	h.fire(r, time.Time{})
	h.eventually("the run to be held anyway", func() bool {
		for _, s := range r.w.Status().Runs {
			if s.Held && s.Hold == worker.HoldExecutionNotEnabled {
				return true
			}
		}
		return false
	})
}

func TestDoctorListsAJobWhoseDiscardCutoffKataHoldsUnreadably(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "often", Prompt: "Do it.", Trigger: interval(60)})
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cron/jobs")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("jobs: %v", err)
		}
		body["passovers"] = map[string]any{job.UID: map[string]any{"invalid": true}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	report := worker.Doctor(context.Background(), worker.DoctorOptions{Dirs: h.dirs, Kata: h.kata.Kata, Clock: h.clock})
	text := report.String()
	if !strings.Contains(text, `job "often" is set aside`) || !strings.Contains(text, "Discard missed runs again in kata to repair it.") || report.Problems() == 0 {
		t.Fatalf("the doctor said:\n%s", text)
	}
}
