package worker_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// limitsOf rewrites worker.toml with a [limits] table; the next start reads it.
func (h *harness) limitsOf(text string) {
	h.t.Helper()
	h.config = strings.Replace(h.config, "[[projects]]", "[limits]\n"+text+"\n[[projects]]", 1)
	if err := os.WriteFile(h.dirs.ConfigPath(), []byte(h.config), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// agentArgs rewrites the default profile's stub arguments; the next start reads them.
func (h *harness) agentArgs(stubArgs ...string) {
	h.t.Helper()
	raw, _ := json.Marshal(append([]string{"--stub-log", h.log}, stubArgs...))
	lines := strings.Split(h.config, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "args = ") {
			lines[i] = "args = " + string(raw)
		}
	}
	h.config = strings.Join(lines, "\n")
	if err := os.WriteFile(h.dirs.ConfigPath(), []byte(h.config), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// runOnce asks for a run of the job and waits until its outcome is counted: kata holds it settled.
func (h *harness) runOnce(r *running, jobUID string) string {
	h.t.Helper()
	resp := h.ask(worker.Request{Op: "run", Job: jobUID})
	if resp.Error != "" {
		h.t.Fatalf("the run was refused: %s", resp.Error)
	}
	h.settledInKata(r, resp.Run.RunUID)
	return resp.Run.RunUID
}

func TestAJobPausesAfterThreeFailedRunsInARowUntilItIsResumed(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	for range 2 {
		h.runOnce(r, job.UID)
	}
	if p := r.w.Status().Paused; len(p) != 0 {
		t.Fatalf("paused after two failed runs: %+v", p)
	}
	h.runOnce(r, job.UID)
	s := r.w.Status()
	if len(s.Paused) != 1 || s.Paused[0].JobUID != job.UID || s.Paused[0].Failed != 3 || s.Paused[0].Project != "demo" {
		t.Fatalf("paused jobs %+v, want flaky after 3 failures", s.Paused)
	}
	if got := s.String(); !strings.Contains(got, `"flaky"`) || !strings.Contains(got, "paused in kata after 3 failed runs in a row") || !strings.Contains(got, "tern-kata worker resume "+job.UID) {
		t.Fatalf("status does not name the pause:\n%s", got)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); !strings.Contains(resp.Error, "paused in kata after 3 failed runs in a row") {
		t.Fatalf("a run of a paused job answered %+v", resp)
	}
	h.eventually("kata to hold the job off", func() bool { return !h.jobEnabled(job.UID) })
	launched := len(h.launches())

	// The pause is the worker's own state: it outlives a restart.
	r.stop()
	r = h.start(worker.Hooks{})
	h.admitting(r)
	if p := r.w.Status().Paused; len(p) != 1 {
		t.Fatalf("the pause was lost over a restart: %+v", p)
	}

	if resp := h.ask(worker.Request{Op: "resume-job", Job: job.UID}); !resp.OK || resp.Resumed == nil || resp.Resumed.Name != "flaky" {
		t.Fatalf("resume answered %+v", resp)
	}
	if p := r.w.Status().Paused; len(p) != 0 {
		t.Fatalf("still paused after a resume: %+v", p)
	}
	if !h.jobEnabled(job.UID) {
		t.Fatalf("the job is still off in kata after the worker's resume")
	}
	h.runOnce(r, job.UID) // admitted again; the count starts from none, so one failure pauses nothing
	if p := r.w.Status().Paused; len(p) != 0 {
		t.Fatalf("paused again after one failure: %+v", p)
	}
	if got := len(h.launches()); got != launched+1 {
		t.Fatalf("agent launched %d times, want %d", got, launched+1)
	}
	if resp := h.ask(worker.Request{Op: "resume-job", Job: job.UID}); resp.OK || !strings.Contains(resp.Error, "not paused") {
		t.Fatalf("resuming a job that is not paused answered %+v", resp)
	}
}

func TestASucceededRunResetsTheCountOfFailures(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	h.runOnce(r, job.UID)
	r.stop()

	h.agentArgs() // the agent works again
	r = h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	r.stop()

	h.agentArgs("--stub-exit", "3")
	r = h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	h.runOnce(r, job.UID) // four failures in all, two since the success
	if p := r.w.Status().Paused; len(p) != 0 {
		t.Fatalf("paused although a success came between: %+v", p)
	}
	h.runOnce(r, job.UID)
	if p := r.w.Status().Paused; len(p) != 1 {
		t.Fatalf("not paused after three failures since the success: %+v", p)
	}
}

func TestTheFailureThatPausesAJobTellsTheOwnerHowToResumeIt(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	run := h.settled(h.runOnce(r, job.UID))
	issue := h.issueOf(run)
	h.eventually("the owner to be told", func() bool {
		_, _, ok := h.kata.InboxRequest(t, h.proj, issue.UID, cmp.Or(issue.Owner, issue.Author))
		return ok
	})
	_, msg, _ := h.kata.InboxRequest(t, h.proj, issue.UID, cmp.Or(issue.Owner, issue.Author))
	if want := "turn it back on with p on the Jobs Page, `tern-kata worker resume " + job.UID + "` or `kata cron job resume " + job.UID + "`"; !strings.Contains(msg, want) {
		t.Fatalf("request %q lacks %q", msg, want)
	}
}

func TestPauseAfterFailuresSetsTheCountAndZeroTurnsPausingOff(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	if p := r.w.Status().Paused; len(p) != 1 || p[0].Failed != 1 {
		t.Fatalf("one failure with pause_after_failures = 1 gave %+v", p)
	}
	r.stop()

	h2 := buildHarness(t, "--stub-exit", "3")
	h2.limitsOf("pause_after_failures = 0")
	job2 := h2.kata.CreateJob(t, h2.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r2 := h2.start(worker.Hooks{})
	h2.admitting(r2)
	for range 5 {
		h2.runOnce(r2, job2.UID)
	}
	if p := r2.w.Status().Paused; len(p) != 0 {
		t.Fatalf("paused with pause_after_failures = 0: %+v", p)
	}
}

func TestARunThatTimesOutCountsAsFailed(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it.", Timeout: 60})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the agent to start", func() bool { return h.isRunning(r, uid) })
	h.clock.Advance(61 * time.Second)
	h.settledInKata(r, uid)
	if p := r.w.Status().Paused; len(p) != 1 {
		t.Fatalf("a timeout did not count: %+v", p)
	}
}

func TestACancelledRunDoesNotCountAsFailed(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it."})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	h.eventually("the run to be abandonable", func() bool { s, ok := h.runStatus(r, uid); return ok && s.State == "running" && s.Abandonable })
	if resp := h.ask(worker.Request{Op: "abandon", Run: uid, Actor: "ann"}); !resp.OK {
		t.Fatalf("abandon answered %+v", resp)
	}
	if run := h.settledInKata(r, uid); run.Status != "cancelled" {
		t.Fatalf("run is %q, want cancelled", run.Status)
	}
	if p := r.w.Status().Paused; len(p) != 0 {
		t.Fatalf("a cancelled run paused the job: %+v", p)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.Error != "" {
		t.Fatalf("the job admits nothing after a cancel: %s", resp.Error)
	}
}

func TestAHeldRunDoesNotCountAsFailed(t *testing.T) {
	h := newHarness(t, "--stub-hang")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "stuck", Prompt: "Do it."})
	var once sync.Once
	killed := make(chan struct{})
	hooks := worker.Hooks{AfterSave: func(point string, j *worker.Journal) error {
		if point == "session" {
			var err error
			once.Do(func() { close(killed); err = errors.New("crash") })
			return err
		}
		return nil
	}}
	r := h.start(hooks)
	h.admitting(r)
	uid := h.ask(worker.Request{Op: "run", Job: job.UID}).Run.RunUID
	<-killed
	r.stop()

	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	if run := h.settledInKata(restarted, uid); run.Status != "unknown" {
		t.Fatalf("run is %q, want the interrupted hold", run.Status)
	}
	if p := restarted.w.Status().Paused; len(p) != 0 {
		t.Fatalf("a held run paused the job: %+v", p)
	}
}

func TestAReportReplayedAfterACrashCountsItsFailedRunOnce(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 2")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	uid, _ := h.killedAt("intent-comment", job)

	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	h.settledInKata(restarted, uid)
	if p := restarted.w.Status().Paused; len(p) != 0 {
		t.Fatalf("one failed run replayed twice paused the job: %+v", p)
	}
	raw, err := os.ReadFile(h.dirs.ProjectDir(h.proj.UID) + "/failures/" + job.UID + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Failed int `json:"failed"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Failed != 1 {
		t.Fatalf("failure count file %s (err %v), want a count of 1", raw, err)
	}
}

func TestASucceededRunRecordedWhileAJobIsPausedDoesNotLiftThePause(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	h.agentArgs() // the agent works: the run in flight succeeds
	uid, _ := h.killedAt("intent-comment", job)

	// The job paused while that run was still in flight.
	paused, _ := json.Marshal(map[string]any{"version": 1, "failed": 3, "paused": true, "since": time.Now().UTC(), "name": "flaky"})
	dir := h.dirs.ProjectDir(h.proj.UID) + "/failures"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/"+job.UID+".json", paused, 0o600); err != nil {
		t.Fatal(err)
	}

	restarted := h.start(worker.Hooks{})
	h.admitting(restarted)
	h.settledInKata(restarted, uid)
	if p := restarted.w.Status().Paused; len(p) != 1 || p[0].JobUID != job.UID || p[0].Failed != 3 {
		t.Fatalf("a succeeded run lifted the pause: %+v", p)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); !strings.Contains(resp.Error, "after 3 failed runs in a row") {
		t.Fatalf("a run of the still paused job answered %+v", resp)
	}
	if resp := h.ask(worker.Request{Op: "resume-job", Job: job.UID}); !resp.OK {
		t.Fatalf("resume answered %+v", resp)
	}
	if p := restarted.w.Status().Paused; len(p) != 0 {
		t.Fatalf("still paused after a resume: %+v", p)
	}
}

func TestAnUnreadableFailureCountDoesNotRefuseTheJobsRuns(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	dir := h.dirs.ProjectDir(h.proj.UID) + "/failures"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/"+job.UID+".json", []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := h.start(worker.Hooks{})
	h.admitting(r)
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.Error != "" {
		t.Fatalf("a run was refused over an unreadable failure count: %s", resp.Error)
	}
}

func TestTheFailureThatPausesAJobOnAnExistingIssueSaysSoInItsComment(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 2")
	issue := h.kata.Issue(t, h.proj, "Nightly")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo", ExistingUID: issue.UID})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	h.runOnce(r, job.UID) // the first failure's request still holds the owner's slot, so only the comment can say it
	h.eventually("the pausing failure to be commented", func() bool {
		i, err := h.kata.Kata.ShowIssue(context.Background(), h.proj.ID, issue.UID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range i.Comments {
			if strings.Contains(c, "turn it back on with p on the Jobs Page, `tern-kata worker resume "+job.UID+"`") {
				return true
			}
		}
		return false
	})
}

// jobEnabled is whether kata has the job on.
func (h *harness) jobEnabled(jobUID string) bool {
	h.t.Helper()
	list, err := h.kata.Kata.Jobs(context.Background(), h.proj.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, j := range list.Jobs {
		if j.UID == jobUID {
			return j.Definition.Enabled
		}
	}
	h.t.Fatalf("job %s is not in kata", jobUID)
	return false
}

func TestAJobPausedInKataByTheWorkerStartsItsCountAgainWhenAnyoneTurnsItBackOn(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.eventually("the stream to open", func() bool { return h.status(r).Following })
	h.runOnce(r, job.UID)
	h.eventually("the job to be off in kata", func() bool { return !h.jobEnabled(job.UID) })
	if p := r.w.Status().Paused; len(p) != 1 || !p[0].InKata {
		t.Fatalf("paused %+v, want one pause the worker made in kata", p)
	}

	h.kata.ResumeJob(t, h.proj, job, false) // a person turns it back on in kata, not through the worker
	h.eventually("the failure count to start again", func() bool { return len(r.w.Status().Paused) == 0 })
	raw, err := os.ReadFile(h.dirs.ProjectDir(h.proj.UID) + "/failures/" + job.UID + ".json")
	if err != nil || !strings.Contains(string(raw), `"seen"`) {
		t.Fatalf("the failure file %q (%v) lost the runs it already counted", raw, err)
	}
	h.runOnce(r, job.UID) // admitted again
}

func TestAWorkerRestartedAfterAKataPauseTurnsTheJobBackOnInKataWhenItResumesIt(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	h.eventually("the job to be off in kata", func() bool { return !h.jobEnabled(job.UID) })
	r.stop()

	r = h.start(worker.Hooks{}) // its cached job list is empty
	h.admitting(r)
	if resp := h.ask(worker.Request{Op: "resume-job", Job: job.UID}); !resp.OK {
		t.Fatalf("resume answered %+v", resp)
	}
	if !h.jobEnabled(job.UID) {
		t.Fatalf("the failure count was cleared but the job is still off in kata")
	}
}

func TestAPauseKataRefusedBecauseTheJobChangedIsWrittenAfterTheNextListing(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	var refusals atomic.Int32
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cron/jobs/"+job.UID+"/pause")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if refusals.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"status":409,"error":{"code":"cron_conflict","message":"the job changed"}}`))
			return
		}
		next.ServeHTTP(w, r)
	})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	h.eventually("the job to be paused in kata after a retry", func() bool { return !h.jobEnabled(job.UID) })
	if refusals.Load() < 2 {
		t.Fatalf("the pause was sent %d times, want a refused one and a retry", refusals.Load())
	}
}

func TestAResumeOfAPauseWhoseAnswerWasLostStillTurnsTheJobBackOnInKata(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	h.limitsOf("pause_after_failures = 1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	// kata takes the pause but the answer is lost, so the worker still has it pending.
	h.kata.Intercept(func(r *http.Request) bool {
		return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cron/jobs/"+job.UID+"/pause")
	}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		next.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(http.StatusBadGateway)
	})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	h.runOnce(r, job.UID)
	h.eventually("the job to be off in kata", func() bool { return !h.jobEnabled(job.UID) })
	if resp := h.ask(worker.Request{Op: "resume-job", Job: job.UID}); !resp.OK {
		t.Fatalf("resume answered %+v", resp)
	}
	if !h.jobEnabled(job.UID) {
		t.Fatalf("the job is still off in kata after the resume")
	}
}

// A failure file can hold a pause that kata never got: the worker made it while the daemon had no job pause.
func TestAPauseOnlyTheWorkerHoldsIsWrittenToKata(t *testing.T) {
	for name, tc := range map[string]struct {
		firstWrite func(w http.ResponseWriter, r *http.Request, next http.Handler)
		lift       func(t *testing.T, h *harness, r *running, job cronjob.Job)
	}{
		"a refused write is sent again, and turning the job on elsewhere lifts the pause": {
			func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"status":409,"error":{"code":"cron_conflict","message":"the job changed"}}`))
			},
			func(t *testing.T, h *harness, r *running, job cronjob.Job) {
				h.kata.ResumeJob(t, h.proj, job, false)
				h.eventually("the pause to be lifted", func() bool { return len(r.w.Status().Paused) == 0 })
			},
		},
		"a resume turns the job back on after a lost answer": {
			func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				next.ServeHTTP(httptest.NewRecorder(), r)
				w.WriteHeader(http.StatusBadGateway)
			},
			func(t *testing.T, h *harness, _ *running, job cronjob.Job) {
				if resp := h.ask(worker.Request{Op: "resume-job", Job: job.UID}); !resp.OK {
					t.Fatalf("resume answered %+v", resp)
				}
				if !h.jobEnabled(job.UID) {
					t.Fatal("the job is still off in kata after the resume")
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
			dir := filepath.Join(h.dirs.ProjectDir(h.proj.UID), "failures")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, job.UID+".json"), []byte(`{"version":1,"failed":3,"paused":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			var writes atomic.Int32
			h.kata.Intercept(func(r *http.Request) bool {
				return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cron/jobs/"+job.UID+"/pause")
			}, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				if writes.Add(1) == 1 {
					tc.firstWrite(w, r, next)
					return
				}
				next.ServeHTTP(w, r)
			})
			r := h.start(worker.Hooks{})
			h.admitting(r)
			h.eventually("the job to be off in kata", func() bool { return !h.jobEnabled(job.UID) })
			if p := r.w.Status().Paused; len(p) != 1 || !p[0].InKata {
				t.Fatalf("paused %+v, want one pause in kata", p)
			}
			tc.lift(t, h, r, job)
		})
	}
}

// listsJobEnabled reports whether a raw job listing shows the job with uid still enabled: only such a listing is stale
// once the pause exists.
func listsJobEnabled(body []byte, uid string) bool {
	var doc struct {
		Jobs []struct {
			UID        string `json:"uid"`
			Definition struct {
				Enabled bool `json:"enabled"`
			} `json:"definition"`
		} `json:"jobs"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return false
	}
	for _, j := range doc.Jobs {
		if j.UID == uid {
			return j.Definition.Enabled
		}
	}
	return false
}

// A job listing read before the worker's pause write must not be applied after it: the pause sync would see the job
// enabled on a definition other than the one the pause wrote, take that for someone's resume, and lift the pause. The
// first listing made once the pause is recorded is held after kata answered, so it is stale when released, while a run
// request refreshes the jobs and writes the pause to kata.
func TestAStaleJobListingDoesNotLiftAFreshPause(t *testing.T) {
	h := newHarness(t, "--stub-exit", "3")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "flaky", Prompt: "Do it.", Checkout: "repo"})
	var rw atomic.Pointer[worker.Worker]
	var held atomic.Bool
	stalled, release := make(chan struct{}), make(chan struct{})
	h.kata.Intercept(isJobList, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, req)
		if cur := rw.Load(); cur != nil && len(cur.PausedJobs()) > 0 && listsJobEnabled(rec.Body.Bytes(), job.UID) && held.CompareAndSwap(false, true) {
			close(stalled)
			select {
			case <-release:
			case <-req.Context().Done():
			}
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
	r := h.start(worker.Hooks{})
	rw.Store(r.w)
	h.admitting(r)
	for range 3 {
		h.runOnce(r, job.UID)
	}
	h.eventually("a job listing after the pause was recorded", func() bool {
		select {
		case <-stalled:
			return true
		default:
			return false
		}
	})
	asked := h.askAsync(worker.Request{Op: "run", Job: job.UID})
	// Unserialized, the request's own refresh writes the pause to kata while the first listing waits; serialized, it waits
	// behind that listing and the pause is only written once the listing is released.
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline) && h.jobEnabled(job.UID); time.Sleep(10 * time.Millisecond) {
	}
	close(release)
	if a := <-asked; a.err != nil || a.resp.OK || !strings.Contains(a.resp.Error, "paused") {
		t.Fatalf("the run request of a paused job answered %+v, %v", a.resp, a.err)
	}
	// Unserialized, the released listing lifts the pause about now; give it time to.
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && len(r.w.Status().Paused) > 0; time.Sleep(10 * time.Millisecond) {
	}
	h.eventually("kata to hold the job off", func() bool { return !h.jobEnabled(job.UID) })
	if p := r.w.Status().Paused; len(p) != 1 || p[0].JobUID != job.UID {
		t.Fatalf("the pause was lifted by a stale listing: %+v", p)
	}
	if resp := h.ask(worker.Request{Op: "run", Job: job.UID}); resp.OK || !strings.Contains(resp.Error, "paused") {
		t.Fatalf("a run of the paused job answered %+v", resp)
	}
}
