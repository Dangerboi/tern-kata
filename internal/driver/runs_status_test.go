package driver_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func runOf(uid string, status cronjob.RunStatus) model.Run {
	run := finishedRun(uid)
	run.Status = status
	run.Summary = ""
	return run
}

func TestTCyclesTheRunsStatusFilterAndReadsAgainWithIt(t *testing.T) {
	s := runsPane(t, 160, runOf("R1", cronjob.RunSucceeded), runOf("R2", cronjob.RunFailed))
	want := []cronjob.RunStatus{cronjob.RunRunning, cronjob.RunFailed, cronjob.RunSkipped, cronjob.RunSucceeded, cronjob.RunCancelled, cronjob.RunUnknown, ""}
	for _, status := range want {
		out := step(t, s, key("t"))
		load, ok := askedRuns(out.Cmds)
		if !ok || load.Status != status || out.State.Model.Runs.Status != status {
			t.Fatalf("after t the read asks for status %q (held %q), want %q: %#v", load.Status, out.State.Model.Runs.Status, status, out.Cmds)
		}
		s = answerRuns(t, out, "")
	}
}

func TestTheStatusFilterKeepsOnlyMatchingRunsOfADaemonThatIgnoresIt(t *testing.T) {
	s := runsPane(t, 160, runOf("R1", cronjob.RunSucceeded), runOf("R2", cronjob.RunFailed))
	s = step(t, s, key("t")).State // running
	out := step(t, s, key("t"))    // failed
	s = answerRuns(t, out, "", runOf("R1", cronjob.RunSucceeded), runOf("R2", cronjob.RunFailed))
	rows := s.Model.RunRows(now)
	if len(rows) != 1 || rows[0].Run.UID != "R2" {
		t.Fatalf("rows %+v, want only the failed run R2", rows)
	}
	if text := pageText(t, s); !strings.Contains(text, "status failed") {
		t.Errorf("heading %q does not name the status filter", text)
	}
}

func TestARunKataMarksStaleShowsABadgeAndTheInspectorSaysSince(t *testing.T) {
	run := workflowRun("R9")
	run.Stale, run.StaleAt = true, now.Add(-10*time.Minute)
	s := runsPane(t, 160, run)
	if text := runCardText(t, s, "R9"); !strings.Contains(text, "stale") {
		t.Errorf("card %q lacks the stale badge", text)
	}
	s = step(t, s, key("enter")).State
	var since string
	for _, f := range s.Model.RunFacts(now) {
		if f.Label == "Stale since" {
			since = f.Value
		}
	}
	if since == "" {
		t.Error("the inspector has no Stale since line")
	}
	calm := runsPane(t, 160, workflowRun("R8"))
	if text := runCardText(t, calm, "R8"); strings.Contains(text, "stale") {
		t.Errorf("a run kata does not mark stale shows %q", text)
	}
}

func TestTheRunsHeadingWordsKatasStatsAndAsksOnlyOfADaemonThatHasThem(t *testing.T) {
	s := projectPane(t, 160, boardCard("parent-a"))
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.25.0"}
	out := step(t, s, key("3"))
	var ask *model.LoadRunStats
	for _, cmd := range out.Cmds {
		if c, ok := cmd.(model.LoadRunStats); ok {
			ask = &c
		}
	}
	if ask == nil || ask.ProjectID != 7 {
		t.Fatalf("cmds %#v, want a stats read for the Project", out.Cmds)
	}
	rate := 0.875
	got := step(t, out.State, model.RunStatsLoaded{Request: ask.Request, SuccessRate: &rate, ConsecutiveFailures: 2}).State
	text := pageText(t, got)
	if !strings.Contains(text, "88% succeeded in 30 days") || !strings.Contains(text, "2 failed in a row") {
		t.Errorf("heading %q, want the rate and the failures in a row", text)
	}
	stale := step(t, out.State, model.RunStatsLoaded{Request: ask.Request - 1, ConsecutiveFailures: 5}).State
	if stale.Model.Runs.Stats != nil {
		t.Error("an answer to an older stats read was applied")
	}

	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.24.0"}
	for _, cmd := range step(t, s, key("3")).Cmds {
		if _, ok := cmd.(model.LoadRunStats); ok {
			t.Error("a v0.24 daemon was asked for run statistics")
		}
	}
}

// pageText is everything the Pane draws, as the nodes' JSON.
func pageText(t *testing.T, s driver.State) string {
	t.Helper()
	var text string
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		text += wireText(n)
	}
	return text
}

func TestAStatusFilterKeepsTheOlderPagesAcrossARefreshAndDropsARunThatSettled(t *testing.T) {
	at := func(uid string, status cronjob.RunStatus, age time.Duration) model.Run {
		r := runOf(uid, status)
		r.CreatedAt = now.Add(-age)
		return r
	}
	running := model.LocalRun{UID: "R1", Project: "work", Job: "Triage", State: "running", Attempt: 1}
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("3"))
	out.State = answerRuns(t, out, "", at("R1", cronjob.RunRunning, time.Hour))
	out = answerWorker(t, out, servingWorker(running))
	poll, ok := askedWorker(out.Cmds)
	if !ok {
		t.Fatalf("cmds %#v, want a status ask", out.Cmds)
	}
	filtered := step(t, out.State, key("t")) // running
	filtered.State = answerRuns(t, filtered, "N1", at("R2", cronjob.RunRunning, 30*time.Minute), at("R1", cronjob.RunRunning, time.Hour))
	more := step(t, filtered.State, key("m"))
	s := step(t, more.State, model.RunsLoaded{Request: more.Cmds[0].(model.LoadRuns).Request, Before: "N1", Runs: []model.Run{at("R3", cronjob.RunRunning, 5*time.Hour)}}).State

	// The pause between the worker's answers ends with a run in flight: the newest page is read again as a refresh. R2 settled, so
	// kata's page lacks it; R0 started; R3 lies below the page.
	polled := step(t, s, model.WorkerLoaded{Request: poll.Request, Running: true, Status: *servingWorker(running)})
	load, ok := askedRuns(polled.Cmds)
	if !ok || !load.Refresh || load.Status != cronjob.RunRunning {
		t.Fatalf("cmds %#v, want the newest running page read again as a refresh", polled.Cmds)
	}
	for _, cmd := range polled.Cmds {
		if _, stats := cmd.(model.LoadRunStats); stats {
			t.Error("a refresh read asked for the run statistics again")
		}
	}
	got := step(t, polled.State, model.RunsLoaded{Request: load.Request, Refresh: true, NextBefore: "N1",
		Runs: []model.Run{at("R0", cronjob.RunRunning, time.Minute), at("R1", cronjob.RunRunning, time.Hour)}}).State.Model.Runs
	var uids []string
	for _, r := range got.Runs {
		uids = append(uids, r.UID)
	}
	if strings.Join(uids, " ") != "R0 R1 R3" {
		t.Fatalf("runs %v after the refresh, want R0 R1 R3: the settled R2 gone, the older page kept", uids)
	}
}

func TestTheSkippedFilterSeesAGateClosedSucceededRun(t *testing.T) {
	s := runsPane(t, 160)
	out := step(t, s, key("t"))
	for range 2 {
		s = answerRuns(t, out, "")
		out = step(t, s, key("t"))
	}
	if out.State.Model.Runs.Status != cronjob.RunSkipped {
		t.Fatalf("status %q, want skipped", out.State.Model.Runs.Status)
	}
	closed, plain := runOf("G1", cronjob.RunSucceeded), runOf("P1", cronjob.RunSucceeded)
	closed.Summary = "reason: gate_closed\nno commits"
	got := answerRuns(t, out, "", closed, plain, runOf("S1", cronjob.RunSkipped))
	var uids []string
	for _, r := range got.Model.Runs.Runs {
		uids = append(uids, r.UID)
	}
	if strings.Join(uids, " ") != "G1 S1" {
		t.Fatalf("runs %v, want the gate-closed run and the skipped one", uids)
	}
}

func TestChangingTheStatusFilterKeepsTheStatsAndChangingTheJobDropsThem(t *testing.T) {
	out := step(t, projectPane(t, 160, boardCard("parent-a")), key("3"))
	var ask model.LoadRunStats
	for _, cmd := range out.Cmds {
		if c, ok := cmd.(model.LoadRunStats); ok {
			ask = c
		}
	}
	rate := 0.5
	s := answerRuns(t, out, "", finishedRun("R1"))
	s = step(t, s, model.RunStatsLoaded{Request: ask.Request, SuccessRate: &rate}).State
	if s.Model.Runs.Stats == nil {
		t.Fatal("the stats were not kept")
	}
	if got := step(t, s, key("t")).State.Model.Runs.Stats; got == nil {
		t.Error("changing the status filter dropped the stats")
	}
	if got := step(t, s, key("f")).State.Model.Runs.Stats; got != nil {
		t.Error("changing the job filter kept the stats of the other scope")
	}
}

func TestOlderRunsUnderAStatusFilterCarryTheStatus(t *testing.T) {
	s := runsPane(t, 160, runOf("R1", cronjob.RunFailed))
	s = answerRuns(t, step(t, s, key("t")), "N1")
	s = answerRuns(t, step(t, s, key("t")), "N1") // failed
	load, ok := askedRuns(step(t, s, key("m")).Cmds)
	if !ok || load.Status != cronjob.RunFailed || load.Before != "N1" {
		t.Fatalf("m asked %+v, want the older page of failed runs", load)
	}
}

func TestRunStatsAreNotAskedAgainByAStreamEventReadThatSettlesNothing(t *testing.T) {
	s := projectPane(t, 160, boardCard("parent-a"))
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.25.0"}
	out := step(t, s, key("3"))
	s = answerRuns(t, out, "", finishedRun("R1"))
	event := step(t, s, model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 1, Type: "cron.run.observed"})
	for _, cmd := range event.Cmds {
		if _, ok := cmd.(model.LoadRunStats); ok {
			t.Error("a stream-event read asked for the run statistics")
		}
	}
}

func statsAsked(cmds []model.Cmd) bool {
	for _, cmd := range cmds {
		if _, ok := cmd.(model.LoadRunStats); ok {
			return true
		}
	}
	return false
}

func TestRunStatsAreReadAgainOnCtrlRAndWhenARunReachesAnEndState(t *testing.T) {
	s := projectPane(t, 160, boardCard("parent-a"))
	s.Model.Daemon = model.Daemon{Kind: model.DaemonLocal, Version: "v0.25.0"}
	running := runOf("R1", cronjob.RunRunning)
	s = answerRuns(t, step(t, s, key("3")), "", running)
	if !statsAsked(step(t, s, key("ctrl+r")).Cmds) {
		t.Error("Ctrl+R did not read the statistics again")
	}
	event := step(t, s, model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 1, Type: "cron.run.observed"})
	load, _ := askedRuns(event.Cmds)
	same := step(t, event.State, model.RunsLoaded{Request: load.Request, Refresh: true, Runs: []model.Run{running}})
	if statsAsked(same.Cmds) {
		t.Error("a refresh where nothing settled read the statistics")
	}
	event = step(t, same.State, model.StreamEvent{Generation: s.Model.StreamGeneration, ID: 2, Type: "cron.run.observed"})
	load, _ = askedRuns(event.Cmds)
	done := step(t, event.State, model.RunsLoaded{Request: load.Request, Refresh: true, Runs: []model.Run{runOf("R1", cronjob.RunFailed)}})
	if !statsAsked(done.Cmds) {
		t.Errorf("a run that failed read no statistics: %#v", done.Cmds)
	}
}
