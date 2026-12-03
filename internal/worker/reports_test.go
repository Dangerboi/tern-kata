package worker

import (
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

// dropRecorder is a schedule's report seam in memory: the groups of each report and the checkpoint it carried.
type dropRecorder struct {
	groups []dropGroup
	after  map[string]checkpoint
}

func (d *dropRecorder) report(job cronjob.Job, groups []dropGroup, after checkpoint) error {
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
