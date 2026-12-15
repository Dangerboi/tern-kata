package model_test

import (
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func deliveryJob(d cronjob.Delivery, parent model.CronJobParent) model.CronJob {
	job := namedJob("a", "job", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	job.Parent = &parent
	job.Delivery = &d
	return job
}

func TestAProjectCronPauseIsThePauseOfEveryJobNotArchivedDisabledOrHubDisabledAndNotOfAnArchivedProject(t *testing.T) {
	adapter := model.CronJob{Job: cronjob.Job{UID: "b", Name: "prompt", Definition: cronjob.Definition{Enabled: true, Trigger: cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *"}}}}
	native := namedJob("a", "job", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	m := jobsPage(t, adapter, native)
	m.Jobs.CronPause = &model.CronPause{Reason: "maintenance"}
	for name, job := range map[string]model.CronJob{"adapter": adapter, "native": native} {
		if got := m.JobPause(job); got != model.PauseProjectCron {
			t.Errorf("%s job pause %q, want the Project's cron pause", name, got)
		}
	}
	m.Jobs.ProjectArchived = true
	if got := m.JobPause(native); got != model.PauseProjectArchived {
		t.Errorf("an archived Project's pause %q, want it to win", got)
	}
}

func TestKatasDeliveryViewTellsAMissingParentFromADeletedOneAndALaterReadOfTheParentBeatsIt(t *testing.T) {
	paused := func(reason string) cronjob.Delivery {
		return cronjob.Delivery{State: cronjob.DeliveryPaused, Reason: reason}
	}
	m := jobsPage(t)
	for name, c := range map[string]struct {
		job  model.CronJob
		want model.PauseReason
	}{
		"purged parent":                       {deliveryJob(paused("parent_missing"), model.CronJobParent{Deleted: true}), model.PauseParentMissing},
		"purged parent, older kata":           {namedJobWith(model.CronJobParent{Deleted: true}), model.PauseParentDeleted},
		"deleted parent":                      {deliveryJob(paused("parent_deleted"), model.CronJobParent{Deleted: true}), model.PauseParentDeleted},
		"hub binding":                         {deliveryJob(cronjob.Delivery{State: cronjob.DeliveryPaused, Reason: "not_owning_hub", Authority: "hub_disabled"}, model.CronJobParent{Status: "open"}), model.PauseHubDisabled},
		"hub binding, disabled job":           {disabledJob(deliveryJob(cronjob.Delivery{Authority: "hub_disabled"}, model.CronJobParent{Status: "open"})), model.PauseHubDisabled},
		"hub binding, closed parent":          {deliveryJob(cronjob.Delivery{Authority: "hub_disabled"}, model.CronJobParent{Status: "closed"}), model.PauseHubDisabled},
		"parent missing carried over a write": {deliveryJob(cronjob.Delivery{Reason: "parent_missing"}, model.CronJobParent{Deleted: true}), model.PauseParentMissing},
		"reopened since the read":             {deliveryJob(paused("parent_not_open"), model.CronJobParent{Status: "open"}), model.NotPaused},
		"enabled since the read":              {deliveryJob(paused("disabled"), model.CronJobParent{Status: "open"}), model.NotPaused},
	} {
		if got := m.JobPause(c.job); got != c.want {
			t.Errorf("%s: pause %q, want %q", name, got, c.want)
		}
	}
}

func namedJobWith(parent model.CronJobParent) model.CronJob {
	job := namedJob("a", "job", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	job.Parent = &parent
	return job
}

func TestADeliveryErrorIsAWarningWhateverTheState(t *testing.T) {
	for _, state := range []cronjob.DeliveryState{cronjob.DeliveryActive, cronjob.DeliveryPaused, cronjob.DeliveryError} {
		job := deliveryJob(cronjob.Delivery{State: state, Reason: "disabled", Error: "bad progress", NextDue: timelineEpoch.Add(time.Hour)}, model.CronJobParent{Status: "open"})
		m := jobsPage(t, job)
		m.Jobs.Selected = "a"
		var found bool
		for _, f := range m.JobFacts(timelineEpoch) {
			if f.Label == "Delivery" {
				found = true
				if !f.Warn {
					t.Errorf("state %s: Delivery line %q is not a warning", state, f.Value)
				}
			}
		}
		if !found {
			t.Errorf("state %s: no Delivery line", state)
		}
	}
}

func TestADisabledJobKeepsReadingDisabledInACronPausedProject(t *testing.T) {
	enabled := namedJob("a", "job", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	disabled := namedJob("d", "off", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	disabled.Definition.Enabled = false
	closed := namedJob("c", "closed", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	closed.Parent = &model.CronJobParent{Status: "closed"}
	m := jobsPage(t, enabled, disabled, closed)
	m.Jobs.CronPause = &model.CronPause{}
	for job, want := range map[string]model.PauseReason{"a": model.PauseProjectCron, "d": model.PauseDisabled, "c": model.PauseProjectCron} {
		for _, j := range m.Jobs.Jobs {
			if j.UID == job {
				if got := m.JobPause(j); got != want {
					t.Errorf("job %s pause %q, want %q", job, got, want)
				}
			}
		}
	}
	for _, row := range m.JobRows(timelineEpoch) {
		if row.Job.UID == "d" && row.State != "disabled" {
			t.Errorf("disabled row reads %q", row.State)
		}
	}
}

func disabledJob(job model.CronJob) model.CronJob {
	job.Definition.Enabled = false
	return job
}

func TestAHubBindingDisabledReadsAheadOfTheCronPauseAndTheJobsOwnState(t *testing.T) {
	hub := deliveryJob(cronjob.Delivery{Authority: "hub_disabled"}, model.CronJobParent{Status: "closed"})
	m := jobsPage(t, hub)
	m.Jobs.CronPause = &model.CronPause{}
	if got := m.JobPause(hub); got != model.PauseHubDisabled {
		t.Errorf("pause %q, want the hub binding", got)
	}
}
