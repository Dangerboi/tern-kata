package worker_test

import (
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

func isRunWrite(r *http.Request) bool {
	return r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/cron/runs/")
}

func TestAJobSetAsideIsReportedOnceAsAFailedUnsupportedRunAndAgainWhenItsCauseChanges(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Review.", Profile: "missing"})
	// kata takes the first report but its answer is lost: the worker must send the same report again, not a second one.
	var lost atomic.Bool
	remove := h.kata.Intercept(isRunWrite, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if lost.CompareAndSwap(false, true) {
			next.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
	defer remove()
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the unsupported report to be delivered", func() bool {
		s := h.status(r)
		return lost.Load() && s.ReportsPending == 0 && len(h.jobReports(job)) == 1
	})
	runs := h.jobReports(job)
	if run := runs[0]; run.Status != cronjob.RunFailed || !strings.HasPrefix(run.Summary, "reason: unsupported\n") || !strings.Contains(run.Summary, `profile "missing"`) || run.IssueUID != "" {
		t.Fatalf("run %+v: want a failed run with the unsupported reason, the cause and no Issue", run)
	}

	r.stop()
	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK { // a run request refreshes the jobs: the same cause again
		t.Fatalf("a job set aside was run: %+v", resp)
	}
	if got := len(h.jobReports(job)); got != 1 {
		t.Fatalf("kata holds %d runs of the job after a restart, want the one report", got)
	}

	h.kata.ReplaceJob(t, h.proj, job, workertest.Job{Name: "review", Prompt: "Review.", Profile: "absent"})
	h.eventually("the changed cause to be reported", func() bool { return len(h.jobReports(job)) == 2 })
	if latest := h.jobReports(job)[1]; !strings.Contains(latest.Summary, `profile "absent"`) {
		t.Fatalf("latest report %q, want the new cause", latest.Summary)
	}
}

func TestAnUnsupportedReportKataCannotTakeWaitsAndIsSentOnceAfterARestart(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Review.", Profile: "missing"})
	h.kata.Fail(isRunWrite)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the report to wait", func() bool { return h.status(r).ReportsPending == 1 })
	if !strings.Contains(r.w.Status().String(), "1 report of jobs set aside or occurrences dropped not yet in kata") {
		t.Errorf("worker status does not count the waiting report:\n%s", r.w.Status())
	}
	r.stop()

	h.kata.Heal()
	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	h.eventually("the waiting report to be delivered", func() bool {
		return h.status(restarted).ReportsPending == 0 && len(h.jobReports(job)) == 1
	})
	if run := h.jobReports(job)[0]; run.Status != cronjob.RunFailed {
		t.Fatalf("run %+v, want the failed unsupported report", run)
	}
}

// secretCause is a job set aside for a secret its Project does not list, and the worker.toml that lists it, which ends
// that cause.
type secretCause struct {
	h                *harness
	job              cronjob.Job
	listed, unlisted string
}

func newSecretCause(t *testing.T) secretCause {
	t.Helper()
	h := buildHarness(t)
	t.Setenv("TK_REPORT_SECRET", "v")
	unlisted := h.config + "[secrets]\ntoken = { env = \"TK_REPORT_SECRET\" }\n"
	listed := strings.Replace(unlisted, "name = \"demo\"\n", "name = \"demo\"\nsecrets = [\"token\"]\n", 1)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "needs secret", Prompt: "Do it.", Secrets: map[string]string{"STUB_SECRET": "token"}})
	return secretCause{h: h, job: job, listed: listed, unlisted: unlisted}
}

func (c secretCause) write(config string) {
	c.h.t.Helper()
	if err := os.WriteFile(c.h.dirs.ConfigPath(), []byte(config), 0o600); err != nil {
		c.h.t.Fatal(err)
	}
}

func (c secretCause) reportFiles() int {
	files, _ := filepath.Glob(filepath.Join(c.h.dirs.Reports(c.h.proj.UID), "*.json"))
	return len(files)
}

// cycle runs a worker on config until the job has want reports in kata and the folder holds wantFiles report files:
// ReportsPending is 0 before the first delivery pass too, so only the folder shows the worker has dropped (or written)
// the report.
func (c secretCause) cycle(config string, want, wantFiles int) {
	h := c.h
	h.t.Helper()
	c.write(config)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the reports of the job to number as expected", func() bool {
		return len(h.jobReports(c.job)) == want && c.reportFiles() == wantFiles && h.status(r).ReportsPending == 0
	})
	r.stop()
	// A report written after the drop but before the stop would only show here.
	if got := c.reportFiles(); got != wantFiles {
		h.t.Fatalf("%d report files after the worker stopped, want %d", got, wantFiles)
	}
}

func TestACauseThatReturnsAfterItWasFixedInWorkerTomlIsReportedAgain(t *testing.T) {
	c := newSecretCause(t)
	c.cycle(c.unlisted, 1, 1)
	c.h.clock.Advance(time.Minute)
	c.cycle(c.listed, 1, 0) // the cause is gone: the delivered report is dropped, nothing new is written
	c.h.clock.Advance(time.Minute)
	c.cycle(c.unlisted, 2, 1) // the cause is back: it reports again
}

// A fresh worker whose first job listing fails still runs a delivery pass, which keeps the done report: the jobs are not
// read, so no cause is known to be over. The listing that then answers has the folder read again at once.
func TestACauseGoneBeforeAFailedFirstListingIsDroppedByTheNextOne(t *testing.T) {
	c := newSecretCause(t)
	h := c.h
	c.cycle(c.unlisted, 1, 1)
	h.clock.Advance(time.Minute)

	c.write(c.listed)
	h.kata.Fail(isJobList)
	var passes atomic.Int32
	r := h.start(worker.Hooks{RequestsPolled: func() { passes.Add(1) }})
	h.admitting(r)
	// The requests are polled after the tick in the same loop pass, so its delivery pass has run by then.
	h.eventually("a delivery pass while the jobs cannot be listed", func() bool { return passes.Load() > 0 })
	if got := c.reportFiles(); got != 1 {
		t.Fatalf("%d report files while the jobs cannot be listed, want the one done report", got)
	}
	h.kata.Heal()
	// The clock stays far inside the hour after which an idle folder is read anyway.
	healedAt := h.clock.Now()
	h.eventually("the report of the gone cause to be removed", func() bool {
		if h.clock.Now().Sub(healedAt) < 10*time.Minute {
			h.clock.Advance(3 * time.Second)
		}
		return c.reportFiles() == 0
	})
	r.stop()

	h.clock.Advance(time.Minute)
	c.cycle(c.unlisted, 2, 1)
}
