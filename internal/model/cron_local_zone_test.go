package model_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func localCron(cron, zone string) cronjob.Trigger {
	return cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: cron, Timezone: zone}
}

func jobsPage(t *testing.T, jobs ...model.CronJob) model.Model {
	t.Helper()
	m := model.Model{Bound: true, Project: model.Project{UID: "p", ID: 7, Name: "Work"}, Collection: model.ProjectCollection("p", "Work")}
	m, _ = model.Update(m, model.KeyMsg{Chord: "2"})
	m.Jobs = model.JobsState{ProjectID: 7, Jobs: jobs}
	return m
}

func namedJob(uid, name string, trigger cronjob.Trigger) model.CronJob {
	job := cronjob.NewNative(timelineEpoch, trigger)
	job.UID, job.Name, job.Definition.Enabled = uid, name, true
	return model.CronJob{Job: job, Parent: &model.CronJobParent{Status: "open"}}
}

// A stored Local job kata would refuse is no schedule in the daemon's zone: it is not listed as running there.
func TestALocalJobKataRefusesIsNotListedInTheDaemonsZone(t *testing.T) {
	for name, trigger := range map[string]cronjob.Trigger{
		"does not parse":         localCron("garbage", "Local"),
		"never fires":            localCron("0 0 30 2 *", "Local"),
		"conflicting prefix":     localCron("CRON_TZ=UTC 0 9 * * *", "Local"),
		"prefix conflict, other": localCron("TZ=Local 0 9 * * *", "UTC"),
		"Local, TZ=UTC":          localCron("TZ=UTC 0 9 * * *", "Local"),
		"Local, CRON_TZ=Berlin":  localCron("CRON_TZ=Europe/Berlin 0 9 * * *", "Local"),
	} {
		m := runsPageInTimeline(t, nil)
		m.Jobs = model.JobsState{ProjectID: 7, Jobs: []model.CronJob{namedJob("a", "job", trigger)}}
		for _, row := range m.Timeline(timelineEpoch).Upcoming {
			if row.InDaemonZone {
				t.Errorf("%s: Upcoming lists the job as in the daemon's zone", name)
			}
		}
		for _, f := range nextRunsFactsOf(namedJob("a", "job", trigger)) {
			if f.Value == "runs in the daemon's time zone" {
				t.Errorf("%s: the inspector says the job runs in the daemon's zone", name)
			}
		}
	}
}

// The positive control: the same loop does list a valid Local job as in the daemon's zone, so the refusals above are not
// passing because every row is dropped.
func TestAValidLocalJobIsListedInTheDaemonsZone(t *testing.T) {
	m := runsPageInTimeline(t, nil)
	m.Jobs = model.JobsState{ProjectID: 7, Jobs: []model.CronJob{namedJob("a", "job", localCron("0 9 * * *", "Local"))}}
	rows := m.Timeline(timelineEpoch).Upcoming
	if len(rows) != 1 || !rows[0].InDaemonZone {
		t.Fatalf("Upcoming %+v, want the Local job listed in the daemon's zone", rows)
	}
}

func TestAnInvalidCronJobSaysItIsNotAValidScheduleInTheInspector(t *testing.T) {
	for name, trigger := range map[string]cronjob.Trigger{
		"Local": localCron("garbage", "Local"),
		"UTC":   localCron("garbage", "UTC"),
	} {
		var schedule string
		for _, f := range nextRunsFactsOf(cronJob(true, trigger, nil)) {
			if f.Label == "Schedule" {
				schedule = f.Value
			}
		}
		if !strings.HasPrefix(schedule, "Not a valid schedule: ") {
			t.Errorf("%s: Schedule row %q, want it said not to be a valid schedule", name, schedule)
		}
	}
}

func nextRunsFactsOf(job model.CronJob) []model.JobFact {
	job.UID = "J"
	m := model.Model{Jobs: model.JobsState{Jobs: []model.CronJob{job}, Selected: "J"}}
	return m.JobFacts(timelineEpoch)
}

// Run at 06:00 UTC on 7 Nov: a zone from -12h to +14h puts "9 o'clock on 7 November" at 21:00 on the 6th at the earliest and
// 19:00 on the 7th at the latest, so progress an hour back with that occurrence ahead can still owe it, and a yearly 1 January
// one cannot.
func TestADaemonZoneJobReadsMissedUnknownOnlyWhereAnOccurrenceCouldHaveFallenInTheSpan(t *testing.T) {
	// An hour and seven minutes back is no occurrence of any of these at a UTC offset in 15-minute steps, so any offset is possible.
	progress := &cronjob.Progress{Through: timelineEpoch.Add(-67 * time.Minute)}
	for cron, want := range map[string]bool{
		"0 9 7 11 *": true,
		"0 9 * * *":  true,
		"0 9 1 1 *":  false,
		"0 9 1 * *":  false,
	} {
		job := namedJob("a", "job", localCron(cron, "Local"))
		job.Parent.Progress = progress
		if got := job.MissedUnknown(timelineEpoch); got != want {
			t.Errorf("%s: MissedUnknown %v, want %v", cron, got, want)
		}
		var shown bool
		for _, f := range nextRunsFactsOf(job) {
			shown = shown || f.Label == "Missed"
		}
		if shown != want {
			t.Errorf("%s: Missed row shown %v, want %v", cron, shown, want)
		}
	}
}

func TestMissedRunsOfADaemonZoneJobAreNotCountedInThePanesZone(t *testing.T) {
	progress := &cronjob.Progress{Through: timelineEpoch.Add(-72 * time.Hour)}
	for name, trigger := range map[string]cronjob.Trigger{
		"timezone Local": localCron("0 9 * * *", "Local"),
		"CRON_TZ=Local":  localCron("CRON_TZ=Local 0 9 * * *", "Local"),
		"TZ=Local":       localCron("TZ=Local 0 9 * * *", "Local"),
	} {
		job := namedJob("a", "job", trigger)
		job.Parent.Progress = progress
		if n := job.Missed(timelineEpoch); n != 0 {
			t.Errorf("%s: Missed %d, want none counted", name, n)
		}
		if !job.MissedUnknown(timelineEpoch) {
			t.Errorf("%s: the missed count is not reported unknown", name)
		}
		var missed string
		m := model.Model{Jobs: model.JobsState{Jobs: []model.CronJob{job}, Selected: "a"}}
		for _, f := range m.JobFacts(timelineEpoch) {
			if f.Label == "Missed" {
				missed = f.Value
			}
		}
		if missed != "unknown: runs in the daemon's time zone" {
			t.Errorf("%s: Missed fact %q, want it said to be unknown", name, missed)
		}
	}
	utc := namedJob("b", "utc", localCron("0 9 * * *", "UTC"))
	utc.Parent.Progress = progress
	if n := utc.Missed(timelineEpoch); n != 3 || utc.MissedUnknown(timelineEpoch) {
		t.Errorf("UTC job: Missed %d, unknown %v, want 3 counted", n, utc.MissedUnknown(timelineEpoch))
	}
}

func TestSearchingLocalFindsALocalCronJob(t *testing.T) {
	m := jobsPage(t,
		namedJob("a", "daily", localCron("0 9 * * *", "Local")),
		namedJob("b", "hourly", localCron("0 * * * *", "UTC")))
	m.PageSearch.Text = "Local"
	rows := m.JobRows(timelineEpoch)
	if len(rows) != 1 || rows[0].Job.UID != "a" {
		t.Fatalf("rows %+v, want the Local job alone", rows)
	}
}

func TestSearchingForUTCFindsOnlyAJobStoredInUTC(t *testing.T) {
	m := jobsPage(t,
		namedJob("a", "explicit", localCron("0 9 * * *", "UTC")),
		namedJob("b", "prefixed", localCron("CRON_TZ=UTC 0 9 * * *", "")),
		namedJob("c", "bare, worded as UTC", localCron("0 9 * * *", "")),
		namedJob("d", "every", localCron("@every 15m", "")),
		namedJob("e", "berlin", localCron("0 9 * * *", "Europe/Berlin")))
	m.PageSearch.Text = "UTC"
	var got []string
	for _, row := range m.JobRows(timelineEpoch) {
		got = append(got, row.Job.UID)
	}
	if !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("rows %v, want the jobs whose words or stored zone say UTC, not the @every or Berlin ones", got)
	}
}

func TestSearchingLocalFindsAJobWhoseZoneIsAPrefix(t *testing.T) {
	m := jobsPage(t,
		namedJob("a", "cron tz", localCron("CRON_TZ=Local 0 9 * * *", "Local")),
		namedJob("b", "tz", localCron("TZ=Local 0 9 * * *", "Local")),
		namedJob("c", "other", localCron("0 9 * * *", "UTC")))
	m.PageSearch.Text = "Local"
	var got []string
	for _, row := range m.JobRows(timelineEpoch) {
		got = append(got, row.Job.UID)
	}
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("rows %v, want both prefixed Local jobs", got)
	}
}

func TestTheScheduleWordsNameTheDaemonsZoneOfALocalJobExceptForAnInterval(t *testing.T) {
	m := jobsPage(t,
		namedJob("a", "daily", localCron("0 9 * * *", "Local")),
		namedJob("b", "tz", localCron("TZ=Local 0 9 * * *", "Local")),
		namedJob("c", "every", localCron("@every 15m", "Local")))
	want := map[string]string{
		"a": "every day at 09:00 in the daemon's time zone",
		"b": "every day at 09:00 in the daemon's time zone",
		"c": "every 15 minutes",
	}
	for _, row := range m.JobRows(timelineEpoch) {
		if row.Schedule != want[row.Job.UID] {
			t.Errorf("%s: schedule %q, want %q", row.Job.UID, row.Schedule, want[row.Job.UID])
		}
		if row.Job.UID != "c" && row.Next != "" {
			t.Errorf("%s: next run %q, want none for a daemon-zone job", row.Job.UID, row.Next)
		}
	}
}

func TestAnEveryExpressionInLocalIsStillTimedFromCreation(t *testing.T) {
	job := namedJob("c", "every", localCron("@every 15m", "Local"))
	if _, ok := job.NextRun(timelineEpoch, false); !ok {
		t.Error("an @every job in Local has no next run")
	}
	for _, f := range nextRunsFacts(cronJob(true, localCron("@every 15m", "Local"), nil)) {
		if f.Value == "runs in the daemon's time zone" {
			t.Error("an @every job in Local is said to run in the daemon's zone")
		}
	}
}

// Progress is the clock of the sweep that delivered an occurrence, a few seconds after it, so only the offsets at which an
// occurrence fell just before it count: a daily job delivered a minute ago owes nothing at any of them, and one delivered three
// days ago owes at most three runs.
func TestADaemonZoneJobsMissedBoundKeepsOnlyTheOffsetsAtWhichProgressIsAnOccurrence(t *testing.T) {
	now := timelineEpoch
	daily := func(through time.Time) model.CronJob {
		job := namedJob("a", "job", localCron("0 9 * * *", "Local"))
		job.Parent.Progress = &cronjob.Progress{Through: through}
		return job
	}
	const sweepLag = 7 * time.Second
	fresh := daily(now.Add(sweepLag)) // 09:00 at an offset of +3h, swept a few seconds after it
	later := now.Add(time.Minute)
	if n := fresh.MissedAtMost(later); n != 0 || fresh.MissedUnknown(later) {
		t.Errorf("delivered a minute ago: at most %d, unknown %v, want none", n, fresh.MissedUnknown(later))
	}
	for _, f := range (model.Model{Jobs: model.JobsState{Jobs: []model.CronJob{fresh}, Selected: "a"}}).JobFacts(later) {
		if f.Label == "Missed" {
			t.Errorf("a daily job delivered a minute ago shows a Missed row %q", f.Value)
		}
	}
	old := daily(now.Add(-72*time.Hour + sweepLag))
	if n := old.MissedAtMost(now); n < 2 || n > 3 {
		t.Errorf("delivered three days ago: at most %d, want 2 or 3", n)
	}
	off := daily(now.Add(-67 * time.Minute))
	if n := off.MissedAtMost(now); n == 0 {
		t.Error("progress that is no occurrence at any offset counted none: the wide window must apply")
	}
}

func TestAnAdapterJobsPrefixNamingAnotherZoneThanItsTimezoneIsAValidSchedule(t *testing.T) {
	job := cronJob(true, localCron("CRON_TZ=Europe/Berlin 0 9 * * *", "UTC"), nil)
	var schedule string
	for _, f := range nextRunsFactsOf(job) {
		if f.Label == "Schedule" {
			schedule = f.Value
		}
	}
	if strings.HasPrefix(schedule, "Not a valid schedule") || !strings.Contains(schedule, "Europe/Berlin") {
		t.Errorf("Schedule row %q, want the prefix's zone and no refusal", schedule)
	}
	native := namedJob("n", "native", localCron("CRON_TZ=Europe/Berlin 0 9 * * *", "UTC"))
	schedule = ""
	for _, f := range nextRunsFactsOf(native) {
		if f.Label == "Schedule" {
			schedule = f.Value
		}
	}
	if !strings.HasPrefix(schedule, "Not a valid schedule: ") {
		t.Errorf("a native job's Schedule row %q, want kata's refusal of its conflicting zones", schedule)
	}
}
