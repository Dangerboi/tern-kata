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
	for _, tt := range []struct{ expression, want string }{
		{"0 0 30 2 *", "cron expression never fires: its day of month does not occur in its months"},
		{"@manual", "cron expression never fires"},
		{"@none", "cron expression never fires"},
		{"@triggered", "cron expression never fires"},
		{"CRON_TZ=UTC @none", "cron expression never fires"},
		{"CRON_TZ=UTC @triggered", "cron expression never fires"},
		{"TZ=Europe/Berlin @manual", "cron expression never fires"},
		{"TZ=UTC @manual", "cron expression never fires"},
		{"0 9 * * 5#2", "L, W, and # syntax is not supported"},
		{"0 0 15W * *", "L, W, and # syntax is not supported"},
		{"0 0 * * 5L", "L, W, and # syntax is not supported"},
		{"0 0 0 * * *", "kata uses five fields"},
		{"0 0 0 * * * 2026", "kata uses five fields"},
	} {
		p := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: tt.expression, Zone: "UTC"}.Preview(model.PaneCalendar{}, now)
		if p.Err == nil || !strings.Contains(p.Err.Error(), tt.want) || len(p.Runs) != 0 {
			t.Errorf("%q: error %v, runs %v; want an error containing %q and no runs", tt.expression, p.Err, p.Runs, tt.want)
		}
	}
	prefixed := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: "CRON_TZ=Asia/Tokyo 0 7 * * *", Zone: "Asia/Tokyo"}.Preview(model.PaneCalendar{}, now)
	if prefixed.Err == nil || !strings.Contains(prefixed.Err.Error(), "TZ= prefix") {
		t.Errorf("a zone prefix on a valid expression: error %v, want the advice about the Time zone field", prefixed.Err)
	}
	conflicting := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: "CRON_TZ=Asia/Tokyo 0 7 * * *", Zone: "UTC"}.Preview(model.PaneCalendar{}, now)
	if conflicting.Err == nil || !strings.Contains(conflicting.Err.Error(), "TZ= prefix") {
		t.Errorf("a prefix that disagrees with the Time zone field: error %v, want the advice about the Time zone field", conflicting.Err)
	}
	p := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: "0 0 29 2 *", Zone: "UTC"}.Preview(model.PaneCalendar{}, now)
	if p.Err != nil || len(p.Runs) == 0 {
		t.Errorf("leap-day expression: error %v, runs %v; want runs", p.Err, p.Runs)
	}
}

// A bad Time zone field is refused first (blank is UTC), whatever the expression. A prefixed expression is then refused in kata's
// order: the prefix's zone, whether the expression fires, and only then the card's advice to keep the zone in its own field.
func TestThePreviewRefusesABadZoneOrAPrefixedCronExpressionInKatasOrder(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct{ name, expression, zone, want, absent string }{
		{"never fires, zone field set", "CRON_TZ=UTC @none", "Asia/Tokyo", "cron expression never fires", ""},
		{"never fires, zone field blank", "CRON_TZ=UTC @none", "", "cron expression never fires", ""},
		{"bad zone field before never fires", "CRON_TZ=UTC @none", "Nowhere/Land", `unknown time zone "Nowhere/Land"; use an IANA name`, "never fires"},
		{"bad zone field before @every", "@every 5m", "Nowhere/Land", `unknown time zone "Nowhere/Land"; use an IANA name`, "Interval"},
		{"bad prefix zone before never fires", "CRON_TZ=Nowhere/Land @none", "UTC", `unknown time zone "Nowhere/Land".`, "never fires"},
		{"bad prefix zone gets no field advice", "CRON_TZ=Nowhere/Land 0 7 * * *", "UTC", `unknown time zone "Nowhere/Land"`, "use 5 fields"},
		{"prefix zone disagreeing with the field", "CRON_TZ=Asia/Tokyo 0 7 * * *", "", "put the zone in the Time zone field", ""},
		{"Local zone field", "0 7 * * *", "Local", `unknown time zone "Local"; use an IANA name`, ""},
		{"Local prefix zone", "CRON_TZ=Local 0 7 * * *", "UTC", `unknown time zone "Local".`, "TZ= prefix"},
		{"Local TZ prefix zone", "TZ=Local 0 7 * * *", "UTC", `unknown time zone "Local".`, "TZ= prefix"},
		{"W hint behind a prefix", "CRON_TZ=UTC 0 0 15W * *", "UTC", "L, W, and # syntax is not supported", ""},
	} {
		p := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: tt.expression, Zone: tt.zone}.Preview(model.PaneCalendar{}, now)
		if p.Err == nil || !strings.Contains(p.Err.Error(), tt.want) || len(p.Runs) != 0 {
			t.Errorf("%s: error %v, runs %v; want an error containing %q and no runs", tt.name, p.Err, p.Runs, tt.want)
		} else if tt.absent != "" && strings.Contains(p.Err.Error(), tt.absent) {
			t.Errorf("%s: error %v contains %q", tt.name, p.Err, tt.absent)
		}
	}
}

// An expression kata gives a hint for is refused in kata's message alone; the card's own advice on the fields is only for a parse
// failure kata gives no hint for. A blank Time zone field is UTC.
func TestThePreviewShowsKatasHintAloneAndItsOwnAdviceOnlyWithoutOne(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct{ name, expression, zone, want string }{
		{"reboot", "@reboot", "UTC", `Cron expression: "@reboot": unrecognized descriptor: "@reboot"; @reboot is not supported; use a schedule or interval trigger.`},
		{"hash", "H 9 * * *", "UTC", `Cron expression: "H 9 * * *": hashed schedules (H) are not supported; choose a fixed value.`},
		{"weekday", "0 0 15W * *", "UTC", `Cron expression: "0 0 15W * *": L, W, and # syntax is not supported.`},
		{"six fields", "0 0 0 * * *", "UTC", `Cron expression: "0 0 0 * * *": expected exactly 5 fields, found 6: [0 0 0 * * *]; kata uses five fields: minute, hour, day of month, month, and day of week.`},
		{"garbage", "garbage", "UTC", `Cron expression: "garbage" is not a valid expression (expected exactly 5 fields, found 1: [garbage]); use 5 fields like 0 9 * * 1-5, or a descriptor like @daily.`},
		{"blank expression, bad zone", "", "Nowhere/Land", `Time zone: unknown time zone "Nowhere/Land"; use an IANA name like Europe/Berlin or UTC.`},
	} {
		p := model.JobFormState{Kind: "prompt", Trigger: cronjob.TriggerCron, Cron: tt.expression, Zone: tt.zone}.Preview(model.PaneCalendar{}, now)
		if p.Err == nil || p.Err.Error() != tt.want {
			t.Errorf("%s: error %v, want %q", tt.name, p.Err, tt.want)
		}
	}
}

func TestThePreviewRefusesALocalZoneSoNoRunsAreListed(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for name, card := range map[string]model.JobFormState{
		"timezone Local": {Trigger: cronjob.TriggerCron, Cron: "0 9 * * *", Zone: "Local"},
		"CRON_TZ=Local":  {Trigger: cronjob.TriggerCron, Cron: "CRON_TZ=Local 0 9 * * *", Zone: "UTC"},
		"TZ=Local":       {Trigger: cronjob.TriggerCron, Cron: "TZ=Local 0 9 * * *", Zone: "UTC"},
	} {
		if p := card.Preview(model.PaneCalendar{}, now); len(p.Runs) != 0 || p.Err == nil {
			t.Errorf("%s: runs %v, err %v; want no runs and the card's refusal", name, p.Runs, p.Err)
		}
	}
}

// kata refuses a native job's TZ= prefix that differs from its timezone, and the card says so in the words of 0.18.0; an
// adapter job's prefix is no conflict (the zone belongs in the Time zone field).
func TestThePreviewWordsANativeJobsPrefixNamingAnotherZoneAsKatasRefusal(t *testing.T) {
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct{ kind, zone, want string }{
		{"native", "UTC", `its cron expression names zone Asia/Tokyo but the trigger's timezone is UTC`},
		{"native", "", `its cron expression names zone Asia/Tokyo but the trigger's timezone is UTC`},
		{"native", "Asia/Tokyo", "put the zone in the Time zone field"},
		{"prompt", "UTC", "put the zone in the Time zone field"},
	} {
		p := model.JobFormState{Kind: tt.kind, Trigger: cronjob.TriggerCron, Cron: "CRON_TZ=Asia/Tokyo 0 7 * * *", Zone: tt.zone}.Preview(model.PaneCalendar{}, now)
		if p.Err == nil || !strings.Contains(p.Err.Error(), tt.want) {
			t.Errorf("%s job, zone %q: error %v, want one containing %q", tt.kind, tt.zone, p.Err, tt.want)
		}
	}
}
