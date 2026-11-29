package model_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func intervalCard(opened model.CronJob) model.JobFormState {
	return model.JobFormState{Change: true, Opened: opened, Trigger: cronjob.TriggerInterval, Interval: "900"}
}

func TestThePreviewOfAnExistingIntervalJobWithoutAStartPointListsNoRunsAndSaysWhy(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	native := cronjob.Job{Definition: cronjob.Definition{
		Action: cronjob.Action{Kind: cronjob.ActionNotify},
		Issue:  &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun, ParentUID: "p"},
	}}
	adapter := cronjob.Job{}
	for name, opened := range map[string]model.CronJob{
		"native job with no readable progress": {Job: native},
		"adapter job with no creation time":    {Job: adapter},
	} {
		p := intervalCard(opened).Preview(model.PaneCalendar{}, now)
		if len(p.Runs) != 0 || p.Note == "" {
			t.Errorf("%s: runs %v, note %q; want no runs and a note", name, p.Runs, p.Note)
		}
	}
}

func TestThePreviewOfAnExistingIntervalJobWithAStartPointCountsFromIt(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	created := time.Date(2026, 10, 8, 11, 55, 0, 0, time.UTC)
	p := intervalCard(model.CronJob{Job: cronjob.Job{CreatedAt: created}}).Preview(model.PaneCalendar{}, now)
	if len(p.Runs) != 3 || p.Note != "" {
		t.Fatalf("runs %v, note %q", p.Runs, p.Note)
	}
	if want := "12:10"; p.Runs[0] != want {
		t.Errorf("first run %q, want %q", p.Runs[0], want)
	}
}

func TestThePreviewOfANewJobCountsAnIntervalFromNow(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for _, kind := range []string{"native", "prompt"} {
		card := model.JobFormState{Kind: kind, Trigger: cronjob.TriggerInterval, Interval: "900"}
		p := card.Preview(model.PaneCalendar{}, now)
		if len(p.Runs) != 3 || p.Runs[0] != "12:15" {
			t.Errorf("%s: runs %v, want three from 12:15", kind, p.Runs)
		}
	}
}

func TestThePreviewOfAnExistingNativeIntervalJobCountsFromItsParentsDeliveryAnchor(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	native := cronjob.Job{Definition: cronjob.Definition{
		Action: cronjob.Action{Kind: cronjob.ActionNotify},
		Issue:  &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun, ParentUID: "p"},
	}}
	opened := model.CronJob{Job: native, Parent: &model.CronJobParent{Progress: &cronjob.Progress{Anchor: time.Date(2026, 10, 8, 11, 50, 0, 0, time.UTC)}}}
	p := intervalCard(opened).Preview(model.PaneCalendar{}, now)
	if len(p.Runs) != 3 || p.Runs[0] != "12:05" {
		t.Errorf("runs %v, want three from 12:05", p.Runs)
	}
}

func TestThePreviewOfACronJobListsRunsInItsZone(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	card := model.JobFormState{Trigger: cronjob.TriggerCron, Cron: "0 9 * * *", Zone: "America/New_York"}
	p := card.Preview(model.PaneCalendar{}, now)
	if len(p.Runs) != 3 || p.Runs[0] != "09:00" || p.Runs[1] != "2026-10-09 09:00" {
		t.Errorf("runs %v, want 09:00 today, then dated runs", p.Runs)
	}
}

func TestThePreviewOfAZoneThatDoesNotReadListsNoRunsAndDoesNotPanic(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	card := model.JobFormState{Trigger: cronjob.TriggerCron, Cron: "0 9 * * *", Zone: `"America/New_York"`}
	p := card.Preview(model.PaneCalendar{}, now)
	if len(p.Runs) != 0 || p.Err == nil {
		t.Errorf("runs %v, err %v; want no runs and an error", p.Runs, p.Err)
	}
}

func TestThePreviewRefusesACronExpressionKataRefuses(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for expression, want := range map[string]string{
		"0 0 30 2 *":               "cron expression never fires: its day of month does not occur in its months",
		"@manual":                  "cron expression never fires",
		"@none":                    "cron expression never fires",
		"CRON_TZ=UTC @none":        "cron expression never fires",
		"TZ=Europe/Berlin @manual": "its cron expression names zone Europe/Berlin but the trigger's timezone is UTC",
		"TZ=UTC @manual":           "cron expression never fires",
		"0 9 * * 5#2":              "L, W, and # syntax is not supported",
	} {
		p := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: expression, Zone: "UTC"}.Preview(model.PaneCalendar{}, now)
		if p.Err == nil || !strings.Contains(p.Err.Error(), want) || len(p.Runs) != 0 {
			t.Errorf("%q: error %v, runs %v; want an error containing %q and no runs", expression, p.Err, p.Runs, want)
		}
	}
	prefixed := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: "CRON_TZ=Asia/Tokyo 0 7 * * *", Zone: "Asia/Tokyo"}.Preview(model.PaneCalendar{}, now)
	if prefixed.Err == nil || !strings.Contains(prefixed.Err.Error(), "TZ= prefix") {
		t.Errorf("a zone prefix on a valid expression: error %v, want the advice about the Time zone field", prefixed.Err)
	}
	conflicting := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: "CRON_TZ=Asia/Tokyo 0 7 * * *", Zone: "UTC"}.Preview(model.PaneCalendar{}, now)
	if conflicting.Err == nil || !strings.Contains(conflicting.Err.Error(), "names zone Asia/Tokyo but the trigger's timezone is UTC") {
		t.Errorf("a prefix that conflicts with the Time zone field: error %v, want kata's zone-conflict words", conflicting.Err)
	}
	p := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: "0 0 29 2 *", Zone: "UTC"}.Preview(model.PaneCalendar{}, now)
	if p.Err != nil || len(p.Runs) == 0 {
		t.Errorf("leap-day expression: error %v, runs %v; want runs", p.Err, p.Runs)
	}
}
