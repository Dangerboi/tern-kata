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

func TestAProjectCronPauseIsEveryJobsPauseAheadOfItsOwnStateButNotAnArchivedProjects(t *testing.T) {
	adapter := model.CronJob{Job: cronjob.Job{UID: "b", Name: "prompt", Definition: cronjob.Definition{Enabled: true, Trigger: cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *"}}}}
	native := namedJob("a", "job", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600})
	disabled := native
	disabled.Definition.Enabled = false
	m := jobsPage(t, adapter, native, disabled)
	m.Jobs.CronPause = &model.CronPause{Reason: "maintenance"}
	for name, job := range map[string]model.CronJob{"adapter": adapter, "native": native, "disabled": disabled} {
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
		"purged parent":             {deliveryJob(paused("parent_missing"), model.CronJobParent{Deleted: true}), model.PauseParentMissing},
		"purged parent, older kata": {namedJobWith(model.CronJobParent{Deleted: true}), model.PauseParentDeleted},
		"deleted parent":            {deliveryJob(paused("parent_deleted"), model.CronJobParent{Deleted: true}), model.PauseParentDeleted},
		"hub binding":               {deliveryJob(paused("not_owning_hub"), model.CronJobParent{Status: "open"}), model.PauseHubDisabled},
		"reopened since the read":   {deliveryJob(paused("parent_not_open"), model.CronJobParent{Status: "open"}), model.NotPaused},
		"enabled since the read":    {deliveryJob(paused("disabled"), model.CronJobParent{Status: "open"}), model.NotPaused},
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
