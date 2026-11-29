package view_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestUpcomingRunsSayADaemonZoneJobRunsInTheDaemonsZoneAndAnInvalidOneDoesNot(t *testing.T) {
	native := func(uid, name, cron string) model.CronJob {
		job := cronjob.NewNative(testNow, cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: cron, Timezone: "Local"})
		job.UID, job.Name, job.Definition.Enabled = uid, name, true
		return model.CronJob{Job: job, Parent: &model.CronJobParent{Status: "open"}}
	}
	m := apply(model.Model{}, model.Start{Workspace: "/repo"}, model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}}, snap{model.SnapshotLoaded{}},
		model.KeyMsg{Chord: "3"})
	m, _ = step(m, model.SeenLoaded{ProjectUID: m.Runs.ProjectUID, Timeline: true})
	m.Runs.Timeline = true
	m.Now = testNow
	m.Jobs = model.JobsState{ProjectID: 7, Jobs: []model.CronJob{native("a", "daily", "0 9 * * *"), native("b", "broken", "garbage")}}

	nodes := render(t, m)
	var local, broken string
	for _, n := range nodes {
		if n.ID != "" && len(n.ID) > 5 && n.ID[len(n.ID)-5:] == ".name" {
			switch s := text(n); {
			case s == "daily in the daemon's time zone":
				local = s
			case s == "broken in the daemon's time zone":
				broken = s
			}
		}
	}
	if local == "" {
		t.Error("the valid Local job's row does not say it runs in the daemon's time zone")
	}
	if broken != "" {
		t.Errorf("the invalid Local job's row says %q", broken)
	}
}
