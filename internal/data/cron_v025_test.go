package data

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

func (f *jobsFixture) observeStatuses(t *testing.T, job g.CronJob, statuses ...string) {
	t.Helper()
	for _, status := range statuses {
		body := g.ObserveCronRunBody{JobUID: &job.UID, DefinitionEventUID: &job.DefinitionEventUID, Status: g.ObserveCronRunBodyStatus(status), Summary: g.Summary{Version: 1}}
		if status != "running" {
			started := time.Now().Add(-time.Hour)
			ended := started.Add(time.Minute)
			body.EndedAt = &ended
			if status != "skipped" {
				body.StartedAt = &started
			}
		}
		f.observe(t, body)
	}
}

func TestGatewayFiltersRunsByStatusOnAV025DaemonAndLeavesItToTheModelBefore(t *testing.T) {
	for _, c := range []struct {
		version string
		want    int
	}{{"0.25.0", 1}, {"0.24.0", 3}} {
		t.Run(c.version, func(t *testing.T) {
			f := newJobsFixtureAt(t, c.version)
			job := f.adapter(t, "Triage")
			f.observeStatuses(t, job, "failed", "succeeded", "running")
			runs := f.runs(t, model.LoadRuns{Status: cronjob.RunFailed}).Runs
			if len(runs) != c.want {
				t.Fatalf("%d runs for the failed filter, want %d: %+v", len(runs), c.want, runs)
			}
			if c.want == 1 && runs[0].Status != cronjob.RunFailed {
				t.Errorf("filtered run %+v, want the failed one", runs[0])
			}
		})
	}
}

func TestGatewayReadsRunStatsForTheProjectAndForOneJob(t *testing.T) {
	f := newJobsFixtureAt(t, "0.25.0")
	triage, other := f.adapter(t, "Triage"), f.adapter(t, "Other")
	f.observeStatuses(t, triage, "failed", "failed")
	f.observeStatuses(t, other, "succeeded", "succeeded")
	stats := func(job string) model.RunStatsLoaded {
		return as[model.RunStatsLoaded](t, run(t, f.gateway, model.LoadRunStats{Workspace: f.workspace, ProjectID: f.demo.ID, JobUID: job, Request: 4}))
	}
	project := stats("")
	if project.Err != nil || project.Request != 4 || project.SuccessRate == nil || *project.SuccessRate != 0.5 {
		t.Errorf("project stats %+v, want a success rate of one half", project)
	}
	one := stats(triage.UID)
	if one.SuccessRate == nil || *one.SuccessRate != 0 || one.ConsecutiveFailures != 2 {
		t.Errorf("Triage stats %+v, want no success and 2 failures in a row", one)
	}
}

func TestGatewayAsksKataToValidateAJobDefinitionWithoutWritingIt(t *testing.T) {
	f := newJobsFixtureAt(t, "0.25.0")
	validate := func(def cronjob.Definition) model.JobValidated {
		return as[model.JobValidated](t, run(t, f.gateway, model.ValidateJob{Workspace: f.workspace, ProjectID: f.demo.ID, Name: "Check me", UID: "01HZNQ7VFPK1XGD8R5MABCD4EX", Definition: def}))
	}
	def := nativeDefinition("Tick")
	def.Action = cronjob.Action{Kind: cronjob.ActionExecute, Prompt: "tick"}
	def.Trigger = cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "UTC"}
	ok := validate(def)
	if ok.Err != nil || !ok.Valid || len(ok.Errors) != 0 {
		t.Fatalf("a good definition came back %+v", ok)
	}
	def.Trigger.Cron = "61 * * * *"
	bad := validate(def)
	if bad.Err != nil || bad.Valid || len(bad.Errors) == 0 {
		t.Fatalf("a cron expression of minute 61 came back %+v, want kata's refusal", bad)
	}
	jobs := as[model.JobsLoaded](t, run(t, f.gateway, model.LoadJobs{Workspace: f.workspace, ProjectID: f.demo.ID, Request: 1}))
	if len(jobs.Jobs) != 0 {
		t.Errorf("validating wrote jobs: %+v", jobs.Jobs)
	}
}

func TestGatewayJobsReadCarriesTheProjectsCronPause(t *testing.T) {
	f := newJobsFixtureAt(t, "0.25.0")
	read := func() model.JobsLoaded {
		return as[model.JobsLoaded](t, run(t, f.gateway, model.LoadJobs{Workspace: f.workspace, ProjectID: f.demo.ID, Request: 2}))
	}
	if got := read(); got.Err != nil || got.CronPause != nil {
		t.Fatalf("an unpaused Project reads %+v", got)
	}
	project, err := f.client.ShowProjectWithResponse(context.Background(), &g.ShowProjectRequestOptions{PathParams: &g.ShowProjectPath{ProjectID: f.demo.ID}})
	if err != nil {
		t.Fatal(err)
	}
	etag, reason, actor := `"rev-`+strconv.FormatInt(project.JSON200.Project.Revision, 10)+`"`, "maintenance window", "dana"
	if _, err := f.client.PauseCronProjectWithResponse(context.Background(), &g.PauseCronProjectRequestOptions{
		PathParams: &g.PauseCronProjectPath{ProjectID: f.demo.ID}, Body: &g.PauseCronProjectBody{Actor: &actor, Reason: &reason}, Header: &g.PauseCronProjectHeaders{IfMatch: &etag},
	}); err != nil {
		t.Fatal(err)
	}
	pause := read().CronPause
	if pause == nil || pause.Reason != reason || pause.By != "dana" || pause.At.IsZero() || pause.Invalid {
		t.Fatalf("pause %+v, want the reason, who and when", pause)
	}
}

func TestTranslateSpokeCarriesTheHubsErrorResponses(t *testing.T) {
	hint := "ask the hub's owner to widen the token's scope"
	spoke := translateSpoke(g.FederationProjectStatus{
		LastHubErrors: []g.ErrorBody{{Code: "forbidden", Message: "token lacks push", Hint: &hint}, {Code: "rate_limited", Message: "slow down"}},
	})
	want := []model.FederationHubError{{Code: "forbidden", Message: "token lacks push", Hint: hint}, {Code: "rate_limited", Message: "slow down"}}
	if len(spoke.HubErrors) != 2 || spoke.HubErrors[0] != want[0] || spoke.HubErrors[1] != want[1] {
		t.Fatalf("hub errors %+v, want %+v", spoke.HubErrors, want)
	}
}

func TestGatewaySkippedFilterAlsoReadsSucceededRunsForTheGateClosedOnes(t *testing.T) {
	f := newJobsFixtureAt(t, "0.25.0")
	job := f.adapter(t, "Triage")
	f.observeStatuses(t, job, "failed", "succeeded", "skipped")
	runs := f.runs(t, model.LoadRuns{Status: cronjob.RunSkipped}).Runs
	got := map[cronjob.RunStatus]int{}
	for _, r := range runs {
		got[r.Status]++
	}
	if len(runs) != 2 || got[cronjob.RunSkipped] != 1 || got[cronjob.RunSucceeded] != 1 {
		t.Fatalf("runs %+v, want the skipped run and the succeeded ones, for the model to keep those that show skipped", runs)
	}
}

func TestGatewayValidateLeavesARevisionConflictToTheSave(t *testing.T) {
	f := newJobsFixtureAt(t, "0.25.0")
	job := f.adapter(t, "Triage")
	def := nativeDefinition("Tick")
	def.Action = cronjob.Action{Kind: cronjob.ActionExecute, Prompt: "tick"}
	def.Trigger = cronjob.Trigger{Kind: cronjob.TriggerManual}
	got := as[model.JobValidated](t, run(t, f.gateway, model.ValidateJob{Workspace: f.workspace, ProjectID: f.demo.ID, Name: "Triage", UID: job.UID, ExpectedEventUID: "01HZNQ7VFPK1XGD8R5MABCD4EX", Definition: def}))
	if got.Err != nil || !got.Conflict || len(got.Errors) != 0 {
		t.Fatalf("a stale expected_event_uid came back %+v, want only Conflict", got)
	}
}

func TestGatewayValidateCountsCollidingRunsOverTheWeek(t *testing.T) {
	f := newJobsFixtureAt(t, "0.25.0")
	daily := nativeDefinition("Other")
	daily.Action = cronjob.Action{Kind: cronjob.ActionExecute, Prompt: "x"}
	daily.Trigger = cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "UTC"}
	f.save(t, model.SaveJobCmd{UID: "01HZNQ7VFPK1XGD8R5MABCD4EY", Name: "Other", Definition: daily})
	got := as[model.JobValidated](t, run(t, f.gateway, model.ValidateJob{Workspace: f.workspace, ProjectID: f.demo.ID, Name: "Mine", UID: "01HZNQ7VFPK1XGD8R5MABCD4EX", Definition: daily}))
	if got.Err != nil || !got.Valid || got.Collisions != 7 || got.CollisionsAtLeast {
		t.Fatalf("validated %+v, want 7 colliding runs in a week", got)
	}
}
