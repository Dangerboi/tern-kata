package worker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// dropRecorder is a schedule's report seam in memory: the groups of each report and the checkpoint it carried.
type dropRecorder struct {
	groups []dropGroup
	after  map[string]checkpoint
	fail   error // the next reports fail with it, saving nothing
}

func (d *dropRecorder) report(job cronjob.Job, groups []dropGroup, after checkpoint) error {
	if d.fail != nil {
		return d.fail
	}
	d.groups = append(d.groups, groups...)
	d.after[job.UID] = after
	return nil
}

func reportingSchedule(store checkpointStore, drops *dropRecorder, gate *bool) *projectSchedule {
	s := newMemSchedule(store)
	s.reportDrops = drops.report
	s.dropCheckpoint = func(jobUID string) (checkpoint, bool) { c, ok := drops.after[jobUID]; return c, ok }
	s.gateClosed = func(string) bool { return *gate }
	s.setAside = func(string) bool { return false }
	return s
}

func TestOccurrencesDroppedInOnePlanAreReportedGroupedByWhyTheyWereDropped(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := pausedHourlyJob(created, "skip")
	job.Definition.Overlap = "forbid"
	drops := &dropRecorder{after: map[string]checkpoint{}}
	gate := false
	s := reportingSchedule(&memCheckpoints{saved: map[string]checkpoint{}}, drops, &gate)

	s.planAll([]cronjob.Job{job}, nil, created)
	s.planAll([]cronjob.Job{job}, nil, created.Add(time.Hour)) // the 01:00 occurrence waits, on time
	if len(drops.groups) != 0 {
		t.Fatalf("an occurrence still waiting was reported dropped: %+v", drops.groups)
	}
	gate = true // the job's own run holds its gate while 01:00 waits and 02:00 is missed
	now := created.Add(3 * time.Hour)
	s.planAll([]cronjob.Job{job}, nil, now)

	if len(drops.groups) != 2 {
		t.Fatalf("groups %+v, want one overlap_skipped and one catchup_missed", drops.groups)
	}
	for i, want := range []string{
		"reason: overlap_skipped\n1 occurrence at 2026-01-01T01:00:00Z",
		"reason: catchup_missed\n1 occurrence at 2026-01-01T02:00:00Z",
	} {
		if got := drops.groups[i].message(); got != want {
			t.Errorf("report %d is %q, want %q", i+1, got, want)
		}
	}
	if after := drops.after[job.UID]; !after.Through.Equal(now) || len(after.Pending) != 1 || !after.Pending[0].Equal(now) {
		t.Fatalf("the report carries checkpoint %+v, want through %s with %s pending", after, now, now)
	}
}

func TestACrashAfterADroppedReportStartsFromItsCheckpointAndReportsNothingAgain(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := pausedHourlyJob(created, "skip")
	store := &memCheckpoints{saved: map[string]checkpoint{}}
	drops := &dropRecorder{after: map[string]checkpoint{}}
	gate := false
	first := reportingSchedule(store, drops, &gate)
	first.planAll([]cronjob.Job{job}, nil, created)

	store.crashed = true // the report is saved, then the process dies before the checkpoint is
	now := created.Add(5 * time.Hour)
	first.planAll([]cronjob.Job{job}, nil, now)
	if len(drops.groups) != 1 || drops.groups[0].count != 4 {
		t.Fatalf("groups %+v, want the four missed occurrences in one report", drops.groups)
	}
	if want := "reason: catchup_missed\n4 occurrences from 2026-01-01T01:00:00Z to 2026-01-01T04:00:00Z"; drops.groups[0].message() != want {
		t.Fatalf("report %q, want %q", drops.groups[0].message(), want)
	}

	store.crashed = false
	second := reportingSchedule(store, drops, &gate)
	second.planAll([]cronjob.Job{job}, nil, now)
	if len(drops.groups) != 1 {
		t.Fatalf("after the restart the same drops were reported again: %+v", drops.groups)
	}
	if got := store.saved[job.UID].Pending; len(got) != 1 || !got[0].Equal(now) {
		t.Fatalf("pending %v after the restart, want the occurrence that was on time", got)
	}
}

func TestReportStoreMakesEachReportOnce(t *testing.T) {
	s := &reportStore{dir: t.TempDir()}
	r := report{Kind: reportUnsupported, JobUID: "J", Observation: Observation{RunUID: "R", Message: "reason: unsupported\nx"}}
	name := reportName(reportUnsupported, "J", "ev1", "", "x")
	if added, err := s.add(name, r); !added || err != nil {
		t.Fatalf("first add: %v %v", added, err)
	}
	if added, err := s.add(name, r); added || err != nil {
		t.Fatalf("second add of the same report: %v %v, want nothing written", added, err)
	}
	if other := reportName(reportUnsupported, "J", "ev2", "", "x"); other == name {
		t.Fatal("a changed job version names the same report")
	}
	reports, bad := s.all()
	if len(reports) != 1 || len(bad) != 0 || reports[0].State != reportPending || reports[0].Observation.Message != r.Observation.Message {
		t.Fatalf("reports %+v bad %v, want the one pending report as saved", reports, bad)
	}
}

func TestOccurrencesLostOnlyToTheCatchupWindowAreStillReported(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		trigger cronjob.Trigger
		now     time.Time
		want    string
	}{
		{"a daily job off ten days", cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 86400},
			created.Add(10*24*time.Hour + time.Hour),
			"reason: catchup_missed\noccurrences from 2026-01-02T00:00:00Z to before 2026-01-04T01:00:00Z are not counted"},
		{"a monthly job missed nine days ago", cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 0 1 * *", Timezone: "UTC"},
			time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC),
			"reason: catchup_missed\noccurrences from 2026-02-01T00:00:00Z to before 2026-02-03T00:00:00Z are not counted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := pausedHourlyJob(created, "all")
			job.Definition.Trigger = tc.trigger
			drops := &dropRecorder{after: map[string]checkpoint{}}
			gate := false
			s := reportingSchedule(&memCheckpoints{saved: map[string]checkpoint{}}, drops, &gate)
			s.planAll([]cronjob.Job{job}, nil, created)
			s.planAll([]cronjob.Job{job}, nil, tc.now)
			if len(drops.groups) != 1 || drops.groups[0].count != 0 {
				t.Fatalf("groups %+v, want one report of the span lost to the window", drops.groups)
			}
			if got := drops.groups[0].message(); got != tc.want {
				t.Fatalf("report %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAJobProblemNamesTheFirstUnavailableSecretWhateverTheMapOrder(t *testing.T) {
	cfg := Config{
		Profiles: map[string]Profile{"default": {}},
		Secrets:  map[string]SecretSource{"a": {}, "b": {}, "c": {}},
	}
	pc := ProjectConfig{Name: "demo"}
	job := cronjob.Job{CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Definition: cronjob.Definition{
		Enabled:    true,
		Trigger:    cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 60},
		Action:     cronjob.Action{Kind: cronjob.ActionExecute, Prompt: "Do it."},
		Issue:      &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun},
		SecretRefs: map[string]string{"Z_ONE": "c", "A_ONE": "b", "M_ONE": "a"},
	}}
	first, _, _ := jobProblem(cfg, pc, job, nil, nil, nil)
	if first == "" {
		t.Fatal("a job naming secrets its Project does not list was not set aside")
	}
	for range 30 {
		if got, _, _ := jobProblem(cfg, pc, job, nil, nil, nil); got != first {
			t.Fatalf("reason %q, then %q for the same job", first, got)
		}
	}
	if want := `it names secret "b"`; !strings.HasPrefix(first, want) {
		t.Fatalf("reason %q, want it to name the secret of the first env name, %q", first, want)
	}
}

func TestAJobPromptTooLongForAnHCCommandLineIsSetAsideOnlyOnAnHCProfile(t *testing.T) {
	pc := ProjectConfig{Name: "demo"}
	job := cronjob.Job{CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Definition: cronjob.Definition{
		Enabled: true,
		Trigger: cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 60},
		Action:  cronjob.Action{Kind: cronjob.ActionExecute, Prompt: strings.Repeat("x", MaxHCPromptBytes+1)},
		Issue:   &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun},
	}}
	hc := Config{Profiles: map[string]Profile{"default": {Kind: ProfileKindHC, Argv: []string{"claude"}}}}
	if why, _, _ := jobProblem(hc, pc, job, nil, nil, nil); !strings.Contains(why, "the most an hc agent takes") {
		t.Fatalf("hc profile: reason %q", why)
	}
	omp := Config{Profiles: map[string]Profile{"default": {}}}
	if why, _, _ := jobProblem(omp, pc, job, nil, nil, nil); why != "" {
		t.Fatalf("omp profile set the job aside: %q", why)
	}
}

func TestTheNotCountedNoteNamesTheSpanWhenSomeOccurrencesWereCounted(t *testing.T) {
	g := dropGroup{reason: cronjob.ReasonCatchupMissed, count: 1, first: time.Date(2026, 1, 1, 5, 0, 0, 0, time.UTC),
		firstClipped: time.Date(2026, 1, 1, 6, 0, 0, 0, time.UTC), clipped: time.Date(2026, 1, 4, 1, 0, 0, 0, time.UTC)}
	want := "reason: catchup_missed\n1 occurrence at 2026-01-01T05:00:00Z; occurrences from 2026-01-01T06:00:00Z to before 2026-01-04T01:00:00Z are not counted"
	if got := g.message(); got != want {
		t.Fatalf("report %q, want %q", got, want)
	}
}

func TestAParkedOccurrenceReplacedByANewerOneIsNotReportedAsMissed(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := pausedHourlyJob(created, "skip")
	drops := &dropRecorder{after: map[string]checkpoint{}}
	gate := false
	s := reportingSchedule(&memCheckpoints{saved: map[string]checkpoint{}}, drops, &gate)

	s.planAll([]cronjob.Job{job}, nil, created)
	for h := 1; h <= 4; h++ {
		s.planAll([]cronjob.Job{job}, nil, created.Add(time.Duration(h)*time.Hour))
		// admission found the job's Issue parked and marked the waiting occurrence
		s.jobs[job.UID].parked = append([]time.Time(nil), s.jobs[job.UID].pending...)
	}
	if len(drops.groups) != 0 {
		t.Fatalf("occurrences that only replaced a parked one were reported: %+v", drops.groups)
	}
}

func TestAParkedOccurrenceThatAgesOutOfTheCatchupWindowIsReported(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := pausedHourlyJob(created, "skip")
	job.Definition.Trigger = cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 30 * 86400}
	drops := &dropRecorder{after: map[string]checkpoint{}}
	gate := false
	s := reportingSchedule(&memCheckpoints{saved: map[string]checkpoint{}}, drops, &gate)

	s.planAll([]cronjob.Job{job}, nil, created)
	s.planAll([]cronjob.Job{job}, nil, created.Add(30*24*time.Hour))
	s.jobs[job.UID].parked = append([]time.Time(nil), s.jobs[job.UID].pending...)
	if len(s.jobs[job.UID].parked) != 1 {
		t.Fatalf("pending %v, want the occurrence waiting on the parked Issue", s.jobs[job.UID].pending)
	}
	s.planAll([]cronjob.Job{job}, nil, created.Add(38*24*time.Hour))
	if len(drops.groups) != 1 || drops.groups[0].reason != cronjob.ReasonCatchupMissed || drops.groups[0].count != 1 {
		t.Fatalf("groups %+v, want one catchup_missed report of the occurrence that aged out", drops.groups)
	}
}

func TestParkedOccurrencesOverflowingACatchupAllBacklogAreReported(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := pausedHourlyJob(created, "all")
	drops := &dropRecorder{after: map[string]checkpoint{}}
	gate := false
	s := reportingSchedule(&memCheckpoints{saved: map[string]checkpoint{}}, drops, &gate)

	s.planAll([]cronjob.Job{job}, nil, created)
	for h := 1; h <= 105; h++ {
		s.planAll([]cronjob.Job{job}, nil, created.Add(time.Duration(h)*time.Hour))
		s.jobs[job.UID].parked = append([]time.Time(nil), s.jobs[job.UID].pending...)
	}
	n := 0
	for _, g := range drops.groups {
		if g.reason == cronjob.ReasonCatchupMissed {
			n += g.count
		}
	}
	if n != 5 {
		t.Fatalf("%d occurrences reported missed (%+v), want the 5 that overflowed the backlog", n, drops.groups)
	}
}

func TestADropThatCannotBeReportedLeavesTheCheckpointBehindSoTheNextPlanReportsIt(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	job := pausedHourlyJob(created, "skip")
	drops := &dropRecorder{after: map[string]checkpoint{}}
	gate := false
	store := &memCheckpoints{saved: map[string]checkpoint{}}
	s := reportingSchedule(store, drops, &gate)
	s.planAll([]cronjob.Job{job}, nil, created)
	before := store.saved[job.UID]

	drops.fail = errors.New("disk full")
	s.planAll([]cronjob.Job{job}, nil, created.Add(3*time.Hour))
	if got := store.saved[job.UID]; !got.Through.Equal(before.Through) {
		t.Fatalf("the checkpoint moved to %s past occurrences whose report was not saved, want %s", got.Through, before.Through)
	}

	drops.fail = nil
	s.planAll([]cronjob.Job{job}, nil, created.Add(3*time.Hour))
	if len(drops.groups) != 1 || drops.groups[0].reason != cronjob.ReasonCatchupMissed || drops.groups[0].count != 2 {
		t.Fatalf("groups %+v, want one catchup_missed report of the 2 occurrences dropped before", drops.groups)
	}
	if got := store.saved[job.UID]; !got.Through.Equal(created.Add(3 * time.Hour)) {
		t.Fatalf("the checkpoint is at %s after the report was saved", got.Through)
	}
}

func TestAGroupOfReportsIsSavedAllOrNone(t *testing.T) {
	s := &reportStore{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.dir, "sub.json"), nil, 0o600); err != nil { // a name below a file cannot be saved
		t.Fatal(err)
	}
	_, err := s.addAll([]namedReport{{name: "a", r: report{Kind: reportDropped}}, {name: "sub.json/b", r: report{Kind: reportDropped}}})
	if err == nil {
		t.Fatal("the second save did not fail")
	}
	if _, statErr := os.Stat(s.path("a")); !os.IsNotExist(statErr) {
		t.Fatalf("the first report was left behind: %v", statErr)
	}
	if reports, _ := s.all(); len(reports) != 0 {
		t.Fatalf("reports %+v, want none", reports)
	}
}
