package model_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

var timelineEpoch = time.Date(2026, 11, 7, 6, 0, 0, 0, time.UTC)

// endedRun is a Run of job that ended minute minutes after timelineEpoch.
func endedRun(uid, job string, status cronjob.RunStatus, minute int) model.Run {
	end := timelineEpoch.Add(time.Duration(minute) * time.Minute)
	return model.Run{Run: cronjob.Run{UID: uid, JobUID: job, Status: status, EndedAt: &end, UpdatedAt: end}}
}

// timelineOf is the since-you-last-looked rows of a Page holding runs, last marked seen at seen.
func timelineOf(runs []model.Run, seen time.Time) model.Timeline {
	return model.Model{Runs: model.RunsState{Runs: runs, Seen: seen}}.Timeline(timelineEpoch)
}

func runUIDs(groups []model.RunGroup) [][]string {
	var out [][]string
	for _, g := range groups {
		var uids []string
		for _, r := range g.Runs {
			uids = append(uids, r.UID)
		}
		out = append(out, uids)
	}
	return out
}

func TestFoldRuns(t *testing.T) {
	many := func(n int, job string, status cronjob.RunStatus) []model.Run {
		var runs []model.Run
		for i := range n {
			runs = append(runs, endedRun(fmt.Sprintf("%s%d", job, i), job, status, 100-i))
		}
		return runs
	}
	for name, tc := range map[string]struct {
		runs []model.Run
		want [][]string
	}{
		"eight are not folded": {runs: many(8, "a", cronjob.RunSucceeded), want: [][]string{{"a0"}, {"a1"}, {"a2"}, {"a3"}, {"a4"}, {"a5"}, {"a6"}, {"a7"}}},
		"nine fold per job": {
			runs: append(many(5, "a", cronjob.RunSucceeded), many(4, "b", cronjob.RunSucceeded)...),
			want: [][]string{{"a0", "a1", "a2", "a3", "a4"}, {"b0", "b1", "b2", "b3"}},
		},
		"failures stay listed one by one": {
			runs: []model.Run{
				endedRun("s1", "a", cronjob.RunSucceeded, 90), endedRun("f1", "a", cronjob.RunFailed, 80), endedRun("s2", "a", cronjob.RunSucceeded, 70),
				endedRun("f2", "a", cronjob.RunFailed, 60), endedRun("s3", "a", cronjob.RunSucceeded, 50), endedRun("s4", "a", cronjob.RunCancelled, 40),
				endedRun("s5", "a", cronjob.RunSucceeded, 30), endedRun("s6", "a", cronjob.RunSucceeded, 20), endedRun("s7", "a", cronjob.RunSucceeded, 10),
			},
			want: [][]string{{"s1", "s2", "s3", "s4", "s5", "s6", "s7"}, {"f1"}, {"f2"}},
		},
		"a job's lone run is not a summary": {
			runs: append(many(8, "a", cronjob.RunSucceeded), endedRun("b0", "b", cronjob.RunSucceeded, 1)),
			want: [][]string{{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7"}, {"b0"}},
		},
		"a run of no job or workflow never folds": {
			runs: append(many(8, "a", cronjob.RunSucceeded), endedRun("x", "", cronjob.RunSucceeded, 2), endedRun("y", "", cronjob.RunSucceeded, 1)),
			want: [][]string{{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7"}, {"x"}, {"y"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var groups []model.RunGroup
			for _, entry := range timelineOf(tc.runs, time.Time{}).Rows {
				groups = append(groups, entry.Group)
			}
			got := runUIDs(groups)
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("groups %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFoldedRunsCountByStatus(t *testing.T) {
	g := model.RunGroup{Runs: []model.Run{
		endedRun("1", "a", cronjob.RunSucceeded, 3), endedRun("2", "a", cronjob.RunCancelled, 2), endedRun("3", "a", cronjob.RunSucceeded, 1),
	}}
	if got, want := g.Counts(), "2 succeeded, 1 cancelled"; got != want {
		t.Errorf("counts %q, want %q", got, want)
	}
}

func TestTimelineListsRunsEndedSince(t *testing.T) {
	seen := timelineEpoch.Add(30 * time.Minute)
	running := model.Run{Run: cronjob.Run{UID: "run", JobUID: "a", Status: cronjob.RunRunning, UpdatedAt: timelineEpoch.Add(90 * time.Minute)}}
	noEnd := model.Run{Run: cronjob.Run{UID: "noend", Status: cronjob.RunUnknown, UpdatedAt: timelineEpoch.Add(50 * time.Minute)}}
	runs := []model.Run{
		running,
		endedRun("old", "a", cronjob.RunSucceeded, 10),
		endedRun("at", "a", cronjob.RunSucceeded, 30),
		endedRun("early", "a", cronjob.RunFailed, 40),
		noEnd,
		endedRun("late", "a", cronjob.RunSucceeded, 60),
	}
	for name, tc := range map[string]struct {
		seen time.Time
		want []string
	}{
		"after the last look, newest ended first": {seen: seen, want: []string{"late", "noend", "early"}},
		"never seen lists every ended run":        {want: []string{"late", "noend", "early", "at", "old"}},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, entry := range timelineOf(runs, tc.seen).Rows {
				got = append(got, entry.Group.Latest().UID)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("ended %v, want %v", got, tc.want)
			}
		})
	}
}

// runsPageInTimeline is a Pane bound to Project "p" on the Runs Page in the since-you-last-looked mode, with seen.toml read
// (empty, or failing with seenErr) and runs loaded.
func runsPageInTimeline(t *testing.T, seenErr error, runs ...model.Run) model.Model {
	t.Helper()
	m := model.WithSnapshotRead(model.Model{
		Bound: true, Project: model.Project{UID: "p", ID: 7, Name: "Work"}, Collection: model.ProjectCollection("p", "Work"),
	})
	m, _ = model.Update(m, model.KeyMsg{Chord: "3"})
	m, _ = model.Update(m, model.SeenLoaded{ProjectUID: m.Runs.ProjectUID, Timeline: true, Err: seenErr})
	m.Runs.Timeline = true
	m.Runs.Runs = runs
	return m
}

func TestSMarksTheNewestEndAmongTheLoadedRunsAsSeen(t *testing.T) {
	m := runsPageInTimeline(t, nil, endedRun("a", "j", cronjob.RunSucceeded, 10), endedRun("b", "j", cronjob.RunFailed, 40), endedRun("c", "j", cronjob.RunSucceeded, 20))
	// The clock is far ahead of every run; the mark must still be the newest end, so a run that ends a minute later is new.
	m.Now = timelineEpoch.Add(24 * time.Hour)
	m, cmds := model.Update(m, model.KeyMsg{Chord: "s"})
	want := timelineEpoch.Add(40 * time.Minute)
	if !m.Runs.Seen.Equal(want) {
		t.Fatalf("seen %v, want %v", m.Runs.Seen, want)
	}
	if len(cmds) != 1 || cmds[0] != (model.SaveSeen{ProjectUID: m.Runs.ProjectUID, SetSeen: true, Seen: want}) {
		t.Errorf("commands %#v", cmds)
	}
	if got := timelineOf(m.Runs.Runs, m.Runs.Seen); got.RunCount != 0 {
		t.Errorf("%d runs still new", got.RunCount)
	}
}

func TestSNeverMovesTheMarkBackAndKeepsItWithNoEndedRun(t *testing.T) {
	running := model.Run{Run: cronjob.Run{UID: "r", Status: cronjob.RunRunning, UpdatedAt: timelineEpoch}}
	m := runsPageInTimeline(t, nil, running, endedRun("old", "j", cronjob.RunSucceeded, 10))
	m.Runs.Seen = timelineEpoch.Add(30 * time.Minute)
	m, cmds := model.Update(m, model.KeyMsg{Chord: "s"})
	if !m.Runs.Seen.Equal(timelineEpoch.Add(30*time.Minute)) || savesSeen(cmds) {
		t.Errorf("seen %v, commands %#v", m.Runs.Seen, cmds)
	}
}

func savesSeen(cmds []model.Cmd) bool {
	return slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.SaveSeen); return ok })
}

func TestSIsNotOfferedWithoutTheModeOrWithAnUnreadableSeenFile(t *testing.T) {
	run := endedRun("a", "j", cronjob.RunSucceeded, 10)
	unreadable := runsPageInTimeline(t, errors.New("seen.toml: bad"), run)
	if m, cmds := model.Update(unreadable, model.KeyMsg{Chord: "s"}); savesSeen(cmds) || !m.Runs.Seen.IsZero() {
		t.Errorf("an unreadable seen.toml still marked seen: %v, %#v", m.Runs.Seen, cmds)
	}
	off := runsPageInTimeline(t, nil, run)
	off.Runs.Timeline = false
	if m, cmds := model.Update(off, model.KeyMsg{Chord: "s"}); savesSeen(cmds) || !m.Runs.Seen.IsZero() {
		t.Errorf("s marked seen outside the mode: %v, %#v", m.Runs.Seen, cmds)
	}
}

func TestEnteringTheModeForAnotherProjectDropsTheJobsOfTheFirst(t *testing.T) {
	native := cronjob.Job{UID: "jb", Name: "from B", Definition: cronjob.Definition{Enabled: true, Trigger: cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: "0 9 * * *", Timezone: "UTC"}}}
	m := model.WithSnapshotRead(model.Model{
		Bound: true, Project: model.Project{UID: "p", ID: 7, Name: "Work"}, Collection: model.ProjectCollection("p", "Work"),
	})
	m, _ = model.Update(m, model.KeyMsg{Chord: "3"})
	m, _ = model.Update(m, model.SeenLoaded{ProjectUID: m.Runs.ProjectUID, Timeline: true})
	m.Jobs = model.JobsState{ProjectID: 8, Jobs: []model.CronJob{{Job: native, Parent: &model.CronJobParent{}}}}
	m, cmds := model.Update(m, model.KeyMsg{Chord: "ctrl+r"})
	asked := false
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadJobs); ok && load.ProjectID == 7 {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("the Project's jobs were not asked for: %#v", cmds)
	}
	if got := m.Timeline(timelineEpoch).Upcoming; len(got) != 0 {
		t.Errorf("another Project's jobs listed before the answer: %v", got)
	}
	if _, loadingNext := m.TimelineLoading(); !loadingNext {
		t.Error("the next runs are not marked as loading")
	}
}

func TestUpcomingListsADaemonZoneNativeJobWithoutATimeAfterTheTimedOnes(t *testing.T) {
	native := func(uid, name, cron, zone string) model.CronJob {
		job := cronjob.NewNative(timelineEpoch, cronjob.Trigger{Kind: cronjob.TriggerCron, Cron: cron, Timezone: zone})
		job.UID, job.Name, job.Definition.Enabled = uid, name, true
		return model.CronJob{Job: job, Parent: &model.CronJobParent{Status: "open"}}
	}
	m := runsPageInTimeline(t, nil)
	m.Jobs = model.JobsState{ProjectID: 7, Jobs: []model.CronJob{
		native("a", "aaa local", "0 9 * * *", "Local"),
		native("b", "bbb utc", "0 9 * * *", "UTC"),
	}}
	got := m.Timeline(timelineEpoch).Upcoming
	if len(got) != 2 {
		t.Fatalf("%d upcoming rows, want 2: %v", len(got), got)
	}
	if got[0].Job.UID != "b" || got[0].Next == "" || got[0].InDaemonZone {
		t.Errorf("first row %+v, want the UTC job with a time", got[0])
	}
	if got[1].Job.UID != "a" || got[1].Next != "" || !got[1].InDaemonZone {
		t.Errorf("second row %+v, want the Local job without a time", got[1])
	}
}

func TestSRefusesWhileAJobFilterHidesRuns(t *testing.T) {
	m := runsPageInTimeline(t, nil, endedRun("a", "j1", cronjob.RunSucceeded, 10))
	m.Runs.JobUID = "j1"
	m, cmds := model.Update(m, model.KeyMsg{Chord: "s"})
	if !m.Runs.Seen.IsZero() || len(cmds) != 0 || m.Notice == "" {
		t.Fatalf("seen %v, commands %#v, notice %q", m.Runs.Seen, cmds, m.Notice)
	}
}

func TestSRefusesWhileTheSearchHidesRuns(t *testing.T) {
	a := endedRun("a", "j1", cronjob.RunSucceeded, 10)
	a.JobName = "backup"
	b := endedRun("b", "j2", cronjob.RunFailed, 20)
	b.JobName = "deploy"
	m := runsPageInTimeline(t, nil, a, b)
	m.PageSearch.Text = "backup"
	m, cmds := model.Update(m, model.KeyMsg{Chord: "s"})
	if !m.Runs.Seen.IsZero() || len(cmds) != 0 || m.Notice == "" {
		t.Fatalf("seen %v, commands %#v, notice %q", m.Runs.Seen, cmds, m.Notice)
	}
	m.PageSearch.Text = ""
	if got := m.Timeline(timelineEpoch).RunCount; got != 2 {
		t.Errorf("%d runs new after the search ended, want 2", got)
	}
}

func TestAFailedTimeoutRunReadsTimedOutInItsRowAndItsInspector(t *testing.T) {
	run := model.Run{Run: cronjob.Run{UID: "r", Status: cronjob.RunFailed, Summary: "reason: timeout\ntimed out after 1m0s", UpdatedAt: timelineEpoch}}
	m := runsPageInTimeline(t, nil, run)
	m.Runs.Timeline = false
	m.Runs.Selected = "r"
	rows := m.RunRows(timelineEpoch)
	if len(rows) != 1 || rows[0].Reason != "Timed out" {
		t.Fatalf("rows %+v, want the reason Timed out", rows)
	}
	var why string
	for _, f := range m.RunFacts(timelineEpoch) {
		if f.Label == "Why" {
			why = f.Value
		}
	}
	if why != "Timed out" {
		t.Fatalf("Why reads %q, want Timed out", why)
	}
}

func i64(n int64) *int64 { return &n }

func factsOf(m model.Model) map[string]model.RunFact {
	out := map[string]model.RunFact{}
	for _, f := range m.RunFacts(timelineEpoch) {
		out[f.Label] = f
	}
	return out
}

func selectedRunPane(t *testing.T, run model.Run) model.Model {
	t.Helper()
	m := runsPageInTimeline(t, nil, run)
	m.Runs.Timeline = false
	m.Runs.Selected = run.UID
	return m
}

func TestARunWithEveryStructuredMemberShowsThemInItsInspector(t *testing.T) {
	exit := int32(2)
	run := model.Run{Run: cronjob.Run{
		UID: "r", Status: cronjob.RunFailed, Summary: "reason: timeout\nran out of time", SummaryReason: "timeout", Trigger: "catchup",
		Steps: []cronjob.RunStep{
			{Key: "build", Status: "succeeded", Attempts: i64(1)},
			{Key: "test", Status: "failed", Attempts: i64(3), ExitCode: &exit, Reason: "timeout", Message: "first line\nsecond"},
		},
		Usage:  &cronjob.RunUsage{Model: "opus", Currency: "USD", CostMicros: i64(41250), CacheReadTokens: i64(900), CacheWriteTokens: i64(10)},
		LogRef: "worker/run.log", UpdatedAt: timelineEpoch,
	}}
	f := factsOf(selectedRunPane(t, run))
	want := map[string][2]string{
		"Trigger": {"catchup", ""}, "Why": {"Timed out", ""}, "Summary": {"ran out of time", ""},
		"Step build": {"succeeded", ""}, "Step test": {"failed", "3 attempts · exit 2 · Timed out · first line"},
		"Model": {"opus", ""}, "Cost": {"0.04125 USD", ""}, "Cache read": {"900", ""}, "Cache write": {"10", ""}, "Log": {"worker/run.log", ""},
	}
	for label, w := range want {
		if got := f[label]; got.Value != w[0] || got.Detail != w[1] {
			t.Errorf("%s = %+v, want %q / %q", label, got, w[0], w[1])
		}
	}
}

func TestAStructuredReasonOverridesADifferentFirstLineAndHidesAMatchingOne(t *testing.T) {
	differs := model.Run{Run: cronjob.Run{UID: "r", Status: cronjob.RunFailed, Summary: "boom happened", SummaryReason: "timeout", UpdatedAt: timelineEpoch}}
	f := factsOf(selectedRunPane(t, differs))
	if f["Why"].Value != "Timed out" || f["Summary"].Value != "boom happened" {
		t.Errorf("a different first line: Why %q, Summary %q", f["Why"].Value, f["Summary"].Value)
	}
	matches := model.Run{Run: cronjob.Run{UID: "r", Status: cronjob.RunFailed, Summary: "reason: timeout\ndetail here", SummaryReason: "timeout", UpdatedAt: timelineEpoch}}
	if f := factsOf(selectedRunPane(t, matches)); f["Summary"].Value != "detail here" {
		t.Errorf("a matching first line: Summary %q, want the detail alone", f["Summary"].Value)
	}
}

func TestATriggerNobodyRecordedIsDerivedFromTheOccurrenceKey(t *testing.T) {
	started := func(d time.Duration) *time.Time { t := timelineEpoch.Add(d); return &t }
	occ := timelineEpoch.Format(time.RFC3339Nano)
	for _, tc := range []struct {
		name string
		run  cronjob.Run
		want string
	}{
		{"request", cronjob.Run{OccurrenceKey: "request:abc"}, "request (derived)"},
		{"manual", cronjob.Run{OccurrenceKey: "manual:abc"}, "request (derived)"},
		{"on time", cronjob.Run{OccurrenceKey: occ, StartedAt: started(120 * time.Second)}, "scheduled (derived)"},
		{"late", cronjob.Run{OccurrenceKey: occ, StartedAt: started(121 * time.Second)}, "catchup (derived)"},
		{"no start", cronjob.Run{OccurrenceKey: occ}, ""},
		{"empty request key", cronjob.Run{OccurrenceKey: "request:"}, ""},
		{"explicit wins", cronjob.Run{OccurrenceKey: "request:x", Trigger: "scheduled"}, "scheduled"},
	} {
		if got := (model.Run{Run: tc.run}).TriggerWords(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func runningStaleRun(stale bool) model.Run {
	return model.Run{Run: cronjob.Run{UID: "r", Status: cronjob.RunRunning, Stale: stale, Revision: 4, UpdatedAt: timelineEpoch}}
}

func TestShiftXReapsOnlyAStaleRunningRunOnAKataThatCan(t *testing.T) {
	m := selectedRunPane(t, runningStaleRun(true))
	m.Daemon.Version, m.Actor = "v0.26.0", "me"
	m, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"})
	want := model.ReapRun{ProjectID: 7, RunUID: "r", ExpectedRevision: 4, Actor: "me", Workspace: m.Workspace, Token: 1}
	if len(cmds) != 1 || cmds[0] != want {
		t.Fatalf("commands %#v, want %#v", cmds, want)
	}
	for _, tc := range []struct {
		name, version, notice string
		run                   model.Run
	}{
		{"not running", "v0.26.0", "it is not running", model.Run{Run: cronjob.Run{UID: "r", Status: cronjob.RunFailed, UpdatedAt: timelineEpoch}}},
		{"not stale", "v0.26.0", "kata does not mark it stale", runningStaleRun(false)},
		{"old kata", "v0.25.0", "this needs kata v0.26 or newer", runningStaleRun(true)},
	} {
		m := selectedRunPane(t, tc.run)
		m.Daemon.Version = tc.version
		m, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"})
		if len(cmds) != 0 || !strings.Contains(m.Notice, tc.notice) {
			t.Errorf("%s: commands %#v, notice %q, want %q", tc.name, cmds, m.Notice, tc.notice)
		}
	}
}

func TestAJobsUpdatedFactNamesWhoEditedIt(t *testing.T) {
	updatedFact := func(by string) string {
		job := cronJob(true, cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 900}, nil)
		job.UpdatedBy = by
		for _, f := range nextRunsFactsOf(job) {
			if f.Label == "Updated" {
				return f.Value
			}
		}
		return ""
	}
	if got := updatedFact("dana"); !strings.HasSuffix(got, " · dana") {
		t.Errorf("Updated %q, want it to end with the editor", got)
	}
	if got := updatedFact(""); strings.Contains(got, "·") {
		t.Errorf("Updated %q with no editor, want the time alone", got)
	}
}
