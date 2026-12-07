package driver_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// This machine's worker, as the Pane sees it over the control socket: its status and the local state of its runs.

func askedWorker(cmds []model.Cmd) (model.LoadWorker, bool) {
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadWorker); ok {
			return load, true
		}
	}
	return model.LoadWorker{}, false
}

// answerWorker is the worker answering the status ask in out with running = status != nil.
func answerWorker(t *testing.T, out driver.Output, status *model.WorkerStatus) driver.Output {
	t.Helper()
	load, ok := askedWorker(out.Cmds)
	if !ok {
		t.Fatalf("no worker status asked for: %#v", out.Cmds)
	}
	msg := model.WorkerLoaded{Request: load.Request}
	if status != nil {
		msg.Running, msg.Status = true, *status
	}
	return step(t, out.State, msg)
}

func servingWorker(runs ...model.LocalRun) *model.WorkerStatus {
	return &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "work", Admitting: true, InUse: 1, Capacity: 2}}, Runs: runs}
}

func heldRun(uid string) model.LocalRun {
	return model.LocalRun{UID: uid, Project: "work", Job: "Triage", State: "held: interrupted", Attempt: 1, Held: true, Hold: "interrupted",
		Detail: "the worker stopped while the agent ran", Resumable: true, Abandonable: true}
}

// jobsPaneWithWorker is a Jobs Page whose job and worker status reads are answered.
// olderKata is a daemon that takes no run or cancel requests, so the Pane asks the worker's own socket.
const olderKata, requestKata = "v0.24.0", "v0.25.0"

func jobsPaneWithWorker(t *testing.T, status *model.WorkerStatus, jobs ...model.CronJob) driver.State {
	t.Helper()
	return jobsPaneOnKata(t, olderKata, status, jobs...)
}

func jobsPaneOnKata(t *testing.T, version string, status *model.WorkerStatus, jobs ...model.CronJob) driver.State {
	t.Helper()
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("2"))
	s := answerJobs(t, out, jobs...)
	s.Model.Daemon.Version = version
	return answerWorker(t, driver.Output{State: s, Cmds: out.Cmds}, status).State
}

func TestJobsPageSaysWhetherThisMachinesWorkerRunsAndServesTheProject(t *testing.T) {
	cases := []struct {
		name   string
		status *model.WorkerStatus
		want   string
	}{
		{"no worker", nil, "none is running on this machine"},
		{"serving", servingWorker(), "1 of 2 slots in use"},
		{"not served", &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "other", Admitting: true}}}, "does not serve work"},
		{"cron paused in kata", &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "work", Admitting: true, CronPaused: "Project work's cron is paused in kata by ann: freeze"}}}, "admits nothing: Project work's cron is paused in kata by ann: freeze"},
		{"lease held elsewhere", &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "work", Why: "its lease is held by worker desktop"}}}, "admits nothing: its lease is held by worker desktop"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := jobsPaneWithWorker(t, c.status, promptJob("A1", "Triage"))
			wantText(t, "Jobs Page", wireTextOf(t, s), c.want)
		})
	}
}

func TestJobsPageShowsWhyThisMachinesWorkerSetsAJobAside(t *testing.T) {
	reason := "its profile is not available to Project work in worker.toml"
	status := servingWorker()
	status.Projects[0].Unsupported = map[string]string{"A1": reason}
	s := jobsPaneWithWorker(t, status, promptJob("A1", "Triage"))
	wantText(t, "Jobs Page", wireTextOf(t, s), "Set aside on this machine: "+reason)
	other := jobsPaneWithWorker(t, status, promptJob("A2", "Report"))
	if strings.Contains(wireTextOf(t, other), "Set aside on this machine") {
		t.Fatal("a job the worker runs shown as set aside")
	}
	elsewhere := jobsPaneWithWorker(t, &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "other", Admitting: true, Unsupported: map[string]string{"A1": reason}}}}, promptJob("A1", "Triage"))
	if strings.Contains(wireTextOf(t, elsewhere), "Set aside on this machine") {
		t.Fatal("a worker that does not serve the Project cannot set its jobs aside")
	}
}

func TestRRunsTheSelectedAdapterJobOnTheWorker(t *testing.T) {
	s := jobsPaneWithWorker(t, servingWorker(), promptJob("A1", "Triage"))
	out := step(t, s, key("shift+r"))
	if len(out.Cmds) != 1 || out.Cmds[0] != (model.RunJobNow{JobUID: "A1", JobName: "Triage"}) {
		t.Fatalf("cmds %#v, want a run-now ask for the selected job", out.Cmds)
	}
	done := step(t, out.State, model.JobRunRequested{JobUID: "A1", JobName: "Triage", RunUID: "R9"})
	wantText(t, "notice", done.State.Model.Notice, "Started")
	refused := step(t, out.State, model.JobRunRequested{JobUID: "A1", JobName: "Triage", Err: errors.New("Project work admits nothing: no free slot")})
	wantText(t, "notice", refused.State.Model.Notice, "no free slot")
}

func TestRRefusesANativeJobAndAMissingOrNonServingWorker(t *testing.T) {
	native := jobsPaneWithWorker(t, servingWorker(), nativeJob("N1", "Hourly", jobParent("open", false)))
	out := step(t, native, key("shift+r"))
	if len(out.Cmds) != 0 {
		t.Errorf("a native job asked the worker: %#v", out.Cmds)
	}
	wantText(t, "native refusal", out.State.Model.Notice, "Cannot run", "kata runs a native job itself")

	none := jobsPaneWithWorker(t, nil, promptJob("A1", "Triage"))
	out = step(t, none, key("shift+r"))
	if len(out.Cmds) != 0 {
		t.Errorf("no worker, yet the Pane asked: %#v", out.Cmds)
	}
	wantText(t, "no worker refusal", out.State.Model.Notice, "no worker (none is running on this machine)")

	elsewhere := jobsPaneWithWorker(t, &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "other", Admitting: true}}}, promptJob("A1", "Triage"))
	out = step(t, elsewhere, key("shift+r"))
	if len(out.Cmds) != 0 {
		t.Errorf("a Project the worker does not serve was asked for: %#v", out.Cmds)
	}
	wantText(t, "not served refusal", out.State.Model.Notice, "does not serve work")
}

// localRunsPane is a Runs Page whose runs and worker status reads are answered. Runs of executor "laptop" are this machine's.
func localRunsPane(t *testing.T, status *model.WorkerStatus, runs ...model.Run) driver.Output {
	t.Helper()
	return localRunsPaneOnKata(t, olderKata, status, runs...)
}

func localRunsPaneOnKata(t *testing.T, version string, status *model.WorkerStatus, runs ...model.Run) driver.Output {
	t.Helper()
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("3"))
	out.State = answerRuns(t, out, "", runs...)
	out.State.Model.Daemon.Version = version
	return answerWorker(t, out, status)
}

func heldKataRun(uid string) model.Run {
	r := finishedRun(uid)
	r.Status, r.EndedAt, r.Summary = cronjob.RunUnknown, nil, ""
	return r
}

func TestRunsPageShowsAHeldRunWithItsReasonAndOtherExecutorsRunsAsKataHoldsThem(t *testing.T) {
	other := finishedRun("R2")
	other.ExecutorLabel = "desktop"
	out := localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1"), other)

	wantText(t, "held row", runCardText(t, out.State, "R1"), "held", "Interrupted", "laptop")
	wantText(t, "other executor's row", runCardText(t, out.State, "R2"), "succeeded", "desktop")
	if _, ok := askedLocalRun(out.Cmds); !ok {
		t.Fatalf("the selected run of this machine asked the worker for no detail: %#v", out.Cmds)
	}
	for _, cmd := range step(t, out.State, key("j")).Cmds {
		if _, ok := cmd.(model.LoadLocalRun); ok {
			t.Errorf("a run of another executor asked the worker for its detail")
		}
	}
}

func TestRunsPageShowsNoErrorForARunTheWorkerKeepsNoJournalFor(t *testing.T) {
	report := heldKataRun("R1")
	out := localRunsPane(t, servingWorker(), report)
	if _, ok := askedLocalRun(out.Cmds); !ok {
		t.Fatalf("cmds %#v, want the run's detail asked for", out.Cmds)
	}
	s := step(t, out.State, model.LocalRunLoaded{UID: "R1", NoRun: true}).State
	if s.Model.Notice != "" {
		t.Errorf("notice %q, want none", s.Model.Notice)
	}
}

func askedLocalRun(cmds []model.Cmd) (model.LoadLocalRun, bool) {
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadLocalRun); ok {
			return load, true
		}
	}
	return model.LoadLocalRun{}, false
}

func localDetail(uid string, run model.LocalRun) model.LocalRunDetail {
	code := 1
	return model.LocalRunDetail{LocalRun: run, Cwd: "/home/me/checkout", SessionDir: "/state/runs/" + uid + "/session", SessionID: "sess-1",
		Steps:      []model.LocalStep{{Index: 1, Kind: "prompt", Attempt: 2, State: run.State, ExitCode: &code}},
		OutputTail: "I triaged four items and now wait for review", StderrTail: "warning: slow disk"}
}

func TestRunDetailShowsTheHeldReasonStepsAndTheOutputTail(t *testing.T) {
	run := heldRun("R1")
	out := localRunsPane(t, servingWorker(run), heldKataRun("R1"))
	s := step(t, out.State, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", run)}).State
	s = step(t, s, key("enter")).State
	wantText(t, "run detail", inspectorText(t, s), "Why", "Interrupted", "the worker stopped while the agent ran", "Step 1", "attempt 2", "exit 1",
		"I triaged four items and now wait for review", "warning: slow disk")
	if ids := s.Model.RunIDs(); len(ids) == 0 || ids[len(ids)-1].Value != "sess-1" {
		t.Errorf("the title hovercard lacks the session id: %+v", ids)
	}
}

func TestRunsPageFollowsARunningRunUntilItSettles(t *testing.T) {
	running := model.LocalRun{UID: "R1", Project: "work", Job: "Triage", State: "running", Attempt: 1}
	live := heldKataRun("R1")
	live.Status = cronjob.RunRunning
	out := localRunsPane(t, servingWorker(running), live)
	poll, ok := askedWorker(out.Cmds)
	if !ok || poll.After <= 0 {
		t.Fatalf("cmds %#v, want a status ask after a pause while a run runs", out.Cmds)
	}
	s := step(t, out.State, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", running)}).State
	if text := runCardText(t, s, "R1"); text == "" {
		t.Fatal("no card")
	}
	// The pause ends: the worker answers again, the newest runs are read to follow the Run and the detail is read again.
	next := step(t, s, model.WorkerLoaded{Request: poll.Request, Running: true, Status: *servingWorker(running)})
	if _, ok := askedRuns(next.Cmds); !ok {
		t.Errorf("cmds %#v, want the newest runs read again", next.Cmds)
	}
	if _, ok := askedLocalRun(next.Cmds); !ok {
		t.Errorf("cmds %#v, want the run's detail read again", next.Cmds)
	}
	// Once the worker reports nothing running and kata agrees, the polling ends.
	settled := running
	settled.State = "succeeded"
	finished := live
	finished.Status = cronjob.RunSucceeded
	s = step(t, next.State, model.RunsLoaded{Request: runsRequest(next.Cmds), Runs: []model.Run{finished}, Refresh: true}).State
	done := step(t, s, model.WorkerLoaded{Request: nextRequest(next.Cmds), Running: true, Status: *servingWorker(settled)})
	if _, ok := askedWorker(done.Cmds); ok {
		t.Errorf("cmds %#v, want the polling ended", done.Cmds)
	}
	wantText(t, "settled row", runCardText(t, done.State, "R1"), "succeeded")
}

func runsRequest(cmds []model.Cmd) int64 {
	load, _ := askedRuns(cmds)
	return load.Request
}

func nextRequest(cmds []model.Cmd) int64 {
	load, _ := askedWorker(cmds)
	return load.Request
}

func TestOOpensTheRunsSessionInANewTabForAFinishedOrHeldRunOfThisMachine(t *testing.T) {
	run := heldRun("R1")
	out := localRunsPane(t, servingWorker(run), heldKataRun("R1"))
	s := step(t, out.State, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", run)}).State
	got := step(t, s, key("o"))
	want := model.OpenRunSession{Cwd: "/home/me/checkout", SessionDir: "/state/runs/R1/session", SessionID: "sess-1"}
	if len(got.Cmds) != 1 || got.Cmds[0] != want {
		t.Fatalf("cmds %#v, want %#v", got.Cmds, want)
	}

	// A run still running has nothing to open yet.
	running := model.LocalRun{UID: "R1", State: "running", Attempt: 1}
	s = step(t, s, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", running)}).State
	refused := step(t, s, key("o"))
	if len(refused.Cmds) != 0 {
		t.Errorf("a running run opened a session: %#v", refused.Cmds)
	}
	wantText(t, "refusal", refused.State.Model.Notice, "still running")
}

func TestOUAndAAreRefusedOnARunOfAnotherExecutor(t *testing.T) {
	other := finishedRun("R2")
	other.ExecutorLabel = "desktop"
	out := localRunsPane(t, servingWorker(), other)
	for _, k := range []string{"o", "u", "shift+a"} {
		got := step(t, out.State, key(k))
		if len(got.Cmds) != 0 {
			t.Errorf("%s on another executor's run: %#v", k, got.Cmds)
		}
		wantText(t, k+" refusal", got.State.Model.Notice, `executor "desktop"`)
	}
}

func TestUResumesAndAAbandonsTheHeldRunThroughTheWorker(t *testing.T) {
	run := heldRun("R1")
	out := localRunsPane(t, servingWorker(run), heldKataRun("R1"))
	resumed := step(t, out.State, key("u"))
	if len(resumed.Cmds) != 1 || resumed.Cmds[0] != (model.ResumeLocalRun{UID: "R1"}) {
		t.Fatalf("u: cmds %#v", resumed.Cmds)
	}
	abandoned := step(t, out.State, key("shift+a"))
	if len(abandoned.Cmds) != 1 || abandoned.Cmds[0] != (model.AbandonLocalRun{UID: "R1"}) {
		t.Fatalf("A: cmds %#v", abandoned.Cmds)
	}
	// The worker's refusal is shown; its acceptance reads the worker and the runs again.
	refused := step(t, resumed.State, model.LocalRunMoved{UID: "R1", Resumed: true, Err: errors.New("run R1 cannot be resumed: its Project's lease is held elsewhere")})
	wantText(t, "refusal", refused.State.Model.Notice, "Cannot resume", "lease is held elsewhere")
	notRefused := step(t, abandoned.State, model.LocalRunMoved{UID: "R1", Err: errors.New("run R1 cannot be abandoned: its notification is being sent and it ends in a moment")})
	wantText(t, "abandon refusal", notRefused.State.Model.Notice, "Cannot abandon", "being sent")
	accepted := step(t, resumed.State, model.LocalRunMoved{UID: "R1", Resumed: true, State: "resuming"})
	if _, ok := askedWorker(accepted.Cmds); !ok {
		t.Errorf("cmds %#v, want the worker's status read again", accepted.Cmds)
	}
}

func TestUOnARunThatIsNotHeldSaysSo(t *testing.T) {
	settled := model.LocalRun{UID: "R1", State: "succeeded", Attempt: 1}
	done := finishedRun("R1")
	out := localRunsPane(t, servingWorker(settled), done)
	got := step(t, out.State, key("u"))
	if len(got.Cmds) != 0 {
		t.Errorf("cmds %#v", got.Cmds)
	}
	wantText(t, "refusal", got.State.Model.Notice, "not held")
}

func TestACancelsARunningRunOfThisMachineAndUStillNeedsAHeldOne(t *testing.T) {
	running := model.LocalRun{UID: "R1", Project: "work", Job: "Triage", State: "running", Attempt: 1, Abandonable: true}
	kataRun := workflowRun("R1")
	kataRun.ExecutorLabel = "laptop"
	out := localRunsPane(t, servingWorker(running), kataRun)

	cancelled := step(t, out.State, key("shift+a"))
	if len(cancelled.Cmds) != 1 || cancelled.Cmds[0] != (model.AbandonLocalRun{UID: "R1"}) {
		t.Fatalf("A on a running run: cmds %#v, want the worker asked to cancel it", cancelled.Cmds)
	}
	moved := step(t, cancelled.State, model.LocalRunMoved{UID: "R1", State: "cancelling"})
	wantText(t, "notice", moved.State.Model.Notice, "Cancelling the run")

	resumed := step(t, out.State, key("u"))
	if len(resumed.Cmds) != 0 {
		t.Errorf("u on a running run sent %#v", resumed.Cmds)
	}
	wantText(t, "refusal", resumed.State.Model.Notice, "not held")

	// A running run the worker would not cancel (a settled one) is refused.
	settled := model.LocalRun{UID: "R1", State: "succeeded", Attempt: 1}
	out = localRunsPane(t, servingWorker(settled), finishedRun("R1"))
	if got := step(t, out.State, key("shift+a")); len(got.Cmds) != 0 {
		t.Errorf("A on a settled run sent %#v", got.Cmds)
	}
}

func TestALateAnswerForAnotherRunDoesNotReplaceTheSelectedRunsDetail(t *testing.T) {
	a, b := heldRun("R1"), heldRun("R2")
	out := localRunsPane(t, servingWorker(a, b), heldKataRun("R1"), heldKataRun("R2"))
	if load, ok := askedLocalRun(out.Cmds); !ok || load.UID != "R1" {
		t.Fatalf("cmds %#v, want the detail of the first run asked for", out.Cmds)
	}
	out = step(t, out.State, key("j"))
	if load, ok := askedLocalRun(out.Cmds); !ok || load.UID != "R2" {
		t.Fatalf("cmds %#v, want the detail of the second run asked for", out.Cmds)
	}
	s := step(t, out.State, model.LocalRunLoaded{UID: "R2", Detail: localDetail("R2", b)}).State
	s = step(t, s, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", a)}).State
	s = step(t, s, key("enter")).State
	wantText(t, "run detail", inspectorText(t, s), "Why", "Step 1")
}

func TestJobsPageNamesTheWorkersPauseAfterFailedRunsAndUResumesIt(t *testing.T) {
	status := servingWorker()
	status.Projects[0].Paused = map[string]int{"A1": 3}
	s := jobsPaneWithWorker(t, status, promptJob("A1", "Triage"), promptJob("A2", "Report"))
	text := wireTextOf(t, s)
	wantText(t, "Jobs Page", text, "paused: failed runs", "Paused after 3 failed runs in a row")
	wantText(t, "inspector of the paused job", inspectorText(t, s), "Paused after 3 failed runs in a row")

	out := step(t, s, key("u"))
	if len(out.Cmds) != 1 || out.Cmds[0] != (model.ResumeJob{JobUID: "A1", JobName: "Triage"}) {
		t.Fatalf("cmds %#v, want a resume ask for the paused job", out.Cmds)
	}
	done := step(t, out.State, model.JobResumed{JobUID: "A1", JobName: "Triage"})
	wantText(t, "notice", done.State.Model.Notice, "Resumed")
	if _, asked := askedWorker(done.Cmds); !asked {
		t.Error("a resume did not ask the worker for its status again")
	}
	refused := step(t, out.State, model.JobResumed{JobUID: "A1", JobName: "Triage", Err: errors.New("job A1 is not paused by this worker")})
	wantText(t, "notice", refused.State.Model.Notice, "not paused by this worker")

	healthy := step(t, s, key("down"))
	none := step(t, healthy.State, key("u"))
	if len(none.Cmds) != 0 {
		t.Errorf("u on a job the worker runs asked the worker: %#v", none.Cmds)
	}
	wantText(t, "notice", none.State.Model.Notice, "this machine's worker has not paused it")
	if strings.Contains(inspectorText(t, healthy.State), "Paused after") {
		t.Fatalf("the inspector of a job the worker runs names a pause:\n%s", inspectorText(t, healthy.State))
	}
}

func TestRRequestsTheRunFromKataOnAV025DaemonAndFromTheWorkerOnAnOlderOne(t *testing.T) {
	s := jobsPaneOnKata(t, requestKata, nil, promptJob("A1", "Triage")) // no worker needed: kata queues the request
	out := step(t, s, key("shift+r"))
	if len(out.Cmds) != 1 {
		t.Fatalf("cmds %#v", out.Cmds)
	}
	ask, ok := out.Cmds[0].(model.RequestJobRun)
	if !ok || ask.JobUID != "A1" || ask.JobName != "Triage" {
		t.Fatalf("cmds %#v, want a kata run request for the selected job", out.Cmds)
	}
	done := step(t, out.State, model.JobRunAsked{JobName: "Triage"})
	wantText(t, "notice", done.State.Model.Notice, "Asked the worker to run", "Triage")
	refused := step(t, out.State, model.JobRunAsked{JobName: "Triage", Err: errors.New("the job is paused")})
	wantText(t, "refusal", refused.State.Model.Notice, "the job is paused")

	native := jobsPaneOnKata(t, requestKata, servingWorker(), nativeJob("N1", "Hourly", jobParent("open", false)))
	if got := step(t, native, key("shift+r")); len(got.Cmds) != 0 {
		t.Errorf("a native job was requested: %#v", got.Cmds)
	}

	older := step(t, jobsPaneOnKata(t, olderKata, servingWorker(), promptJob("A1", "Triage")), key("shift+r"))
	if len(older.Cmds) != 1 || older.Cmds[0] != (model.RunJobNow{JobUID: "A1", JobName: "Triage"}) {
		t.Fatalf("an older daemon: cmds %#v, want the worker's socket", older.Cmds)
	}
}

func TestACancelsARunningRunThroughKataOnAV025DaemonButAbandonsAHeldOneThroughTheWorker(t *testing.T) {
	running := workflowRun("R1")
	running.Status = cronjob.RunRunning
	running.ExecutorLabel = "desktop" // another machine's run: only kata's request reaches it
	out := localRunsPaneOnKata(t, requestKata, servingWorker(), running)
	got := step(t, out.State, key("shift+a"))
	if len(got.Cmds) != 1 {
		t.Fatalf("cmds %#v", got.Cmds)
	}
	if ask, ok := got.Cmds[0].(model.RequestRunCancel); !ok || ask.RunUID != "R1" {
		t.Fatalf("cmds %#v, want a kata cancel request for the run", got.Cmds)
	}
	done := step(t, got.State, model.RunCancelAsked{})
	wantText(t, "notice", done.State.Model.Notice, "Asked the worker to cancel the run")

	held := localRunsPaneOnKata(t, requestKata, servingWorker(heldRun("R1")), heldKataRun("R1"))
	abandoned := step(t, held.State, key("shift+a"))
	if len(abandoned.Cmds) != 1 || abandoned.Cmds[0] != (model.AbandonLocalRun{UID: "R1"}) {
		t.Fatalf("a held run: cmds %#v, want the worker asked to abandon it", abandoned.Cmds)
	}
}

func TestRSendsANotifyJobAndAnUnknownDaemonThroughTheWorkersSocket(t *testing.T) {
	notify := promptJob("N2", "Ping")
	notify.Definition.Action = cronjob.Action{Kind: cronjob.ActionNotify, Recipient: "current-owner-or-author"}
	notify.Definition.Issue = &cronjob.IssuePolicy{Kind: cronjob.IssueExisting, UID: "I1"}
	out := step(t, jobsPaneOnKata(t, requestKata, servingWorker(), notify), key("shift+r"))
	if len(out.Cmds) != 1 || out.Cmds[0] != (model.RunJobNow{JobUID: "N2", JobName: "Ping"}) {
		t.Fatalf("a notify job on v0.25: cmds %#v, want the worker's socket (kata takes run requests for execute jobs only)", out.Cmds)
	}
	unknown := step(t, jobsPaneOnKata(t, "", servingWorker(), promptJob("A1", "Triage")), key("shift+r"))
	if len(unknown.Cmds) != 1 || unknown.Cmds[0] != (model.RunJobNow{JobUID: "A1", JobName: "Triage"}) {
		t.Fatalf("an unknown daemon version: cmds %#v, want the worker's socket", unknown.Cmds)
	}
}
