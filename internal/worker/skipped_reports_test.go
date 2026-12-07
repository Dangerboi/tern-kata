package worker_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// capabilitiesWithoutFeature makes the daemon's capabilities leave one event feature out, as an older kata's do.
func (h *harness) capabilitiesWithoutFeature(name string) {
	h.kata.Intercept(isCapabilities, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Errorf("capabilities: %v", err)
		}
		var kept []any
		features, _ := body["event_features"].([]any)
		for _, f := range features {
			if f != name {
				kept = append(kept, f)
			}
		}
		body["event_features"] = kept
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
}

func TestAConditionSkipIsOneSkippedRunPerUTCDayUpdatedInPlace(t *testing.T) {
	h := newHarness(t)
	// The clock starts ten minutes before a UTC midnight, so the day boundary is the same on every run.
	midnight := h.clock.Now().Truncate(24 * time.Hour).Add(48 * time.Hour)
	h.advanceTo(midnight.Add(-10 * time.Minute))
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "daily", Prompt: "Do it.", Checkout: "repo", Trigger: interval(60), Catchup: "latest",
		GraceSeconds: workertest.Seconds(3600), Conditions: map[string]any{"runs_per_day": 1}})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)

	prev := h.fire(r, time.Time{}) // the day's one run
	h.waitRuns(job, 1)
	for i := 1; i <= 3; i++ { // three skips in the same UTC day
		prev = h.fire(r, prev)
		h.waitSkips(r, i)
	}
	h.eventually("one skipped Run for the day", func() bool {
		skipped := conditionSkips(h.jobReports(job))
		return len(skipped) == 1 && strings.Contains(skipped[0].Summary, "3 occurrences") && h.status(r).ReportsPending == 0
	})
	first := conditionSkips(h.jobReports(job))[0]
	if code, _ := first.Reason(); first.Status != cronjob.RunSkipped || code != "condition_skipped" || first.IssueUID != "" || first.StartedAt != nil && !first.StartedAt.IsZero() {
		t.Fatalf("run %+v, want a skipped condition_skipped run without an Issue that never started", first)
	}

	// Past midnight the day's run is allowed again, and the skips after it are the next day's one Run.
	h.advanceTo(midnight.Add(3 * time.Minute))
	h.waitRuns(job, 2)
	prev = h.fire(r, h.clock.Now())
	h.waitSkips(r, 4)
	h.fire(r, prev)
	h.waitSkips(r, 5)
	h.eventually("a second skipped Run for the next day", func() bool {
		skipped := conditionSkips(h.jobReports(job))
		if len(skipped) != 2 || h.status(r).ReportsPending != 0 {
			return false
		}
		var three, two bool // kata lists the newest first, so each Run is told by its own summary
		for _, run := range skipped {
			three = three || strings.Contains(run.Summary, "3 occurrences")
			two = two || strings.Contains(run.Summary, "2 occurrences")
		}
		return three && two
	})
}

func conditionSkips(runs []cronjob.Run) []cronjob.Run {
	var out []cronjob.Run
	for _, run := range runs {
		if code, _ := run.Reason(); code == "condition_skipped" {
			out = append(out, run)
		}
	}
	return out
}

func TestADroppedReportIsCancelledOnADaemonWithoutSkippedRuns(t *testing.T) {
	h := newHarness(t)
	h.capabilitiesWithoutFeature("cron_run_skipped_v1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "often", Prompt: "Do it.", Trigger: interval(60), Catchup: "skip", GraceSeconds: workertest.Seconds(0)})
	r := h.start(worker.Hooks{})
	h.scheduled(r, 1)
	r.stop()
	h.advanceTo(h.clock.Now().Add(10 * time.Minute)) // the occurrences that came due while no worker ran are dropped
	h.start(worker.Hooks{})
	report := h.waitReport(job)
	if report.Status != cronjob.RunCancelled || !strings.HasPrefix(report.Summary, "reason: catchup_missed\n") {
		t.Fatalf("report %+v, want a cancelled catchup_missed run", report)
	}
}
