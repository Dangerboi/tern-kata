package driver_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func TestJobsPageSaysTheProjectsCronIsPausedInKataAndRefusesRunNow(t *testing.T) {
	s := jobsPane(t, 160, promptJob("A1", "Triage"))
	reload := step(t, s, key("ctrl+r"))
	load, ok := askedJobs(reload.Cmds)
	if !ok {
		t.Fatalf("ctrl+r asked %#v, want a jobs read", reload.Cmds)
	}
	pause := &model.CronPause{Reason: "maintenance window", By: "dana", At: now.Add(-time.Hour)}
	paused := step(t, reload.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{promptJob("A1", "Triage")}, CronPause: pause}).State
	text := wireTextOf(t, paused)
	wantText(t, "Jobs Page", text, "cron paused in kata", "Cron is paused in kata by dana", "maintenance window")

	out := step(t, paused, key("shift+r"))
	if len(out.Cmds) != 0 {
		t.Errorf("Run now on a paused Project asked %#v", out.Cmds)
	}
	wantText(t, "notice", out.State.Model.Notice, "cron is paused in kata")

	// Resumed in kata: the next read drops the marker.
	again := step(t, paused, key("ctrl+r"))
	load, _ = askedJobs(again.Cmds)
	resumed := step(t, again.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{promptJob("A1", "Triage")}}).State
	if strings.Contains(wireTextOf(t, resumed), "paused in kata") {
		t.Error("the Jobs Page still says the cron is paused after kata reported it resumed")
	}
}

// The worker banner already words a pause this machine's worker sees, so the Jobs Page does not say it twice.
func TestJobsPageWordsTheCronPauseOnceWhenTheWorkerBannerHasIt(t *testing.T) {
	status := &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "work", Admitting: true, CronPaused: "Project work's cron is paused in kata by ann: freeze"}}}
	s := jobsPaneWithWorker(t, status, promptJob("A1", "Triage"))
	reload := step(t, s, key("ctrl+r"))
	load, _ := askedJobs(reload.Cmds)
	s = step(t, reload.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{promptJob("A1", "Triage")}, CronPause: &model.CronPause{Reason: "freeze", By: "ann"}}).State
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if strings.HasSuffix(n.ID, "cron-paused") {
			t.Fatalf("the Jobs Page draws its own pause line %q beside the worker banner", wireText(n))
		}
	}
	wantText(t, "Jobs Page", wireTextOf(t, s), "cron paused in kata")
}

func TestJobsPageKeepsItsPauseLineWhenTheWorkerAdmitsNothingForAnotherReason(t *testing.T) {
	status := &model.WorkerStatus{Executor: "laptop", Projects: []model.WorkerProject{{Name: "work", Admitting: false, Why: "its lease is held elsewhere", CronPaused: "Project work's cron is paused in kata"}}}
	s := jobsPaneWithWorker(t, status, promptJob("A1", "Triage"))
	reload := step(t, s, key("ctrl+r"))
	load, _ := askedJobs(reload.Cmds)
	s = step(t, reload.State, model.JobsLoaded{Request: load.Request, Jobs: []model.CronJob{promptJob("A1", "Triage")}, CronPause: &model.CronPause{Reason: "freeze", By: "ann"}}).State
	found := false
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		found = found || strings.HasSuffix(n.ID, "cron-paused")
	}
	if !found {
		t.Error("the pause line is missing although the banner words another reason")
	}
}
