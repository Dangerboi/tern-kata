package model_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func nextRunsFacts(job model.CronJob) []model.JobFact {
	job.UID = "J"
	m := model.Model{Jobs: model.JobsState{Jobs: []model.CronJob{job}, Selected: "J"}}
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	var facts []model.JobFact
	for _, f := range m.JobFacts(now) {
		if f.Label == "Next runs" || (len(facts) > 0 && f.Label == "") && len(facts) < 3 {
			facts = append(facts, f)
		}
	}
	return facts
}

func cronJob(enabled bool, trigger cronjob.Trigger, parent *model.CronJobParent) model.CronJob {
	return model.CronJob{
		Job:    cronjob.Job{Definition: cronjob.Definition{Enabled: enabled, Trigger: trigger}},
		Parent: parent,
	}
}

func TestTheJobInspectorListsTheNextThreeRunsOfACronJob(t *testing.T) {
	facts := nextRunsFacts(cronJob(true, cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "UTC"}, nil))
	var got []string
	for _, f := range facts {
		got = append(got, f.Value)
	}
	want := []string{"2026-10-09 09:00", "2026-10-10 09:00", "2026-10-11 09:00"}
	if !slices.Equal(got, want) {
		t.Errorf("runs %v, want %v", got, want)
	}
	if len(facts) == 0 || facts[0].Label != "Next runs" {
		t.Errorf("first fact %+v, want the Next runs label", facts)
	}
}

func TestTheJobInspectorListsRunsOfAQuotedZoneDirectiveInThatZone(t *testing.T) {
	facts := nextRunsFacts(cronJob(true, cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: `CRON_TZ="America/New_York" 0 9 * * *`}, nil))
	var got []string
	for _, f := range facts {
		got = append(got, f.Value)
	}
	want := []string{"09:00", "2026-10-09 09:00", "2026-10-10 09:00"}
	if !slices.Equal(got, want) {
		t.Errorf("runs %v, want %v", got, want)
	}
}

func TestTheJobInspectorCountsAnAdapterEveryJobFromItsCreation(t *testing.T) {
	job := cronJob(true, cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "@every 1h", Timezone: "UTC"}, nil)
	job.CreatedAt = time.Date(2026, 10, 8, 11, 20, 0, 0, time.UTC)
	facts := nextRunsFacts(job)
	if len(facts) == 0 || facts[0].Value != "12:20" {
		t.Errorf("facts %+v, want the first run at 12:20, as the list row has it", facts)
	}
}

func TestTheJobInspectorSaysWhyAJobHasNoNextRuns(t *testing.T) {
	cron := cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "UTC"}
	for name, c := range map[string]struct {
		job  model.CronJob
		want string
	}{
		"paused":        {cronJob(false, cron, nil), "none while paused"},
		"closed parent": {cronJob(true, cron, &model.CronJobParent{Status: "closed"}), "none while the parent is closed"},
		"manual":        {cronJob(true, cronjob.Trigger{Kind: cronjob.TriggerManual}, nil), ""},
	} {
		facts := nextRunsFacts(c.job)
		if c.want == "" {
			if len(facts) != 0 {
				t.Errorf("%s: facts %+v, want no Next runs fact", name, facts)
			}
			continue
		}
		if len(facts) != 1 || facts[0].Label != "Next runs" || facts[0].Value != c.want {
			t.Errorf("%s: facts %+v, want one Next runs fact %q", name, facts, c.want)
		}
	}
}

func TestTheJobInspectorDoesNotListRunsOfATriggerThatCannotBeRead(t *testing.T) {
	for name, trigger := range map[string]cronjob.Trigger{
		"cron with no expression":  {Kind: cronjob.TriggerCron},
		"cron that does not parse": {Kind: cronjob.TriggerCron, Cron: "not a schedule"},
		"cron in an unknown zone":  {Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "Nowhere/Land"},
		"interval of no seconds":   {Kind: cronjob.TriggerInterval},
	} {
		job := cronJob(true, trigger, nil)
		job.CreatedAt = time.Date(2026, 10, 8, 11, 0, 0, 0, time.UTC)
		facts := nextRunsFacts(job)
		if len(facts) != 1 || facts[0].Value != "unavailable" {
			t.Errorf("%s: facts %+v, want one Next runs fact \"unavailable\"", name, facts)
		}
	}
}

func TestTheJobInspectorListsNoRunsOfACronJobInTheDaemonsZoneAndSaysSo(t *testing.T) {
	for name, trigger := range map[string]cronjob.Trigger{
		"timezone Local": {Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "Local"},
		"CRON_TZ=Local":  {Kind: cronjob.TriggerCron, Cron: "CRON_TZ=Local 0 9 * * *"},
		"TZ=Local":       {Kind: cronjob.TriggerCron, Cron: "TZ=Local 0 9 * * *"},
	} {
		facts := nextRunsFacts(cronJob(true, trigger, nil))
		if len(facts) != 1 || facts[0].Value != "runs in the daemon's time zone" {
			t.Errorf("%s: facts %+v, want the daemon's-zone wording alone", name, facts)
		}
		job := cronJob(true, trigger, nil)
		if _, ok := job.NextRun(time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC), false); ok {
			t.Errorf("%s: NextRun reported a time", name)
		}
	}
}

func TestTheJobInspectorStillListsRunsOfUTCAndNewYorkCronJobs(t *testing.T) {
	for _, zone := range []string{"UTC", "America/New_York"} {
		facts := nextRunsFacts(cronJob(true, cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: zone}, nil))
		if len(facts) != 3 {
			t.Errorf("%s: facts %+v, want three runs", zone, facts)
		}
	}
}
