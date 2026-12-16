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

func TestACauseThatReturnsAfterItWasFixedInWorkerTomlIsReportedAgain(t *testing.T) {
	h := buildHarness(t)
	t.Setenv("TK_REPORT_SECRET", "v")
	unlisted := h.config + "[secrets]\ntoken = { env = \"TK_REPORT_SECRET\" }\n"
	listed := strings.Replace(unlisted, "name = \"demo\"\n", "name = \"demo\"\nsecrets = [\"token\"]\n", 1)
	write := func(config string) {
		t.Helper()
		if err := os.WriteFile(h.dirs.ConfigPath(), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "needs secret", Prompt: "Do it.", Secrets: map[string]string{"STUB_SECRET": "token"}})
	reportFiles := func() int {
		files, _ := filepath.Glob(filepath.Join(h.dirs.Reports(h.proj.UID), "*.json"))
		return len(files)
	}
	// wantFiles is the report files left once the first delivery pass of the cycle has run: ReportsPending is 0
	// before that pass too, so only the folder shows the worker has dropped (or written) the report.
	cycle := func(config string, want, wantFiles int) {
		t.Helper()
		write(config)
		r := h.start(worker.Hooks{})
		h.admitting(r)
		h.eventually("the reports of the job to number as expected", func() bool {
			return len(h.jobReports(job)) == want && reportFiles() == wantFiles && h.status(r).ReportsPending == 0
		})
		r.stop()
		// A report written after the drop but before the stop would only show here.
		if got := reportFiles(); got != wantFiles {
			t.Fatalf("%d report files after the worker stopped, want %d", got, wantFiles)
		}
	}
	cycle(unlisted, 1, 1)
	h.clock.Advance(time.Minute)
	cycle(listed, 1, 0) // the cause is gone: the delivered report is dropped, nothing new is written
	h.clock.Advance(time.Minute)
	cycle(unlisted, 2, 1) // the cause is back: it reports again
}
