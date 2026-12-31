package model

import (
	"slices"
	"testing"
	"time"
)

func stuckRun() (*CrunchRun, *CrunchIssue) {
	run := &CrunchRun{State: CrunchRunning, LeadBlock: "7", Issues: []CrunchIssue{
		{UID: "u1", Ref: "demo#ab12", Stage: CrunchWorking, Agent: "Crunch-ab12", LeadBlock: "7"},
	}}
	return run, &run.Issues[0]
}

func stuckNow(run *CrunchRun) int { return len(PlanCrunch(*run, nil).Stuck) }

func TestAnAgentIsStuckAfterTwoLooksWithoutProgress(t *testing.T) {
	run, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	for look, want := range []int{0, 0, 1} {
		issue.Look("same", at.Add(time.Duration(look)*CrunchLookEvery))
		if got := stuckNow(run); got != want {
			t.Fatalf("after look %d: %d stuck, want %d", look+1, got, want)
		}
	}
	issue.Look("moved", at.Add(3*CrunchLookEvery))
	if stuckNow(run) != 0 {
		t.Fatal("new work did not clear it")
	}
}

func TestAToolCallReportedAsRunningIsProgress(t *testing.T) {
	run, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	for minute := range 41 {
		now := at.Add(time.Duration(minute) * time.Minute)
		issue.Active(minute > 0, now)
		if issue.LookDue(now) {
			issue.Look("same", now)
		}
		if stuckNow(run) != 0 {
			t.Fatalf("stuck in minute %d of a running call", minute)
		}
	}
	// A report just before each look still holds, though the mark did not change since the look before it.
	now := at.Add(50 * time.Minute)
	issue.Active(true, now)
	issue.Look("same", now)
	issue.Look("same", now.Add(crunchRunningFresh-time.Second))
	if issue.Progress.Still != 0 {
		t.Fatalf("still %d", issue.Progress.Still)
	}
}

func TestActivityIsWrittenAtMostOnceAMinute(t *testing.T) {
	_, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	if !issue.Active(false, at) || issue.Active(true, at.Add(59*time.Second)) || !issue.Active(true, at.Add(time.Minute)) {
		t.Fatalf("progress %+v", issue.Progress)
	}
}

func TestTheFirstLookAfterASleepOnlyTakesAMark(t *testing.T) {
	run, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	issue.Look("same", at)
	issue.Look("same", at.Add(CrunchLookEvery))
	woke := at.Add(CrunchLookEvery + CrunchLookGap + time.Minute)
	issue.Look("same", woke)
	issue.Look("same", woke.Add(CrunchLookEvery))
	if stuckNow(run) != 0 {
		t.Fatal("the gap counted")
	}
	issue.Look("same", woke.Add(2*CrunchLookEvery))
	if stuckNow(run) != 1 {
		t.Fatal("not stuck after two looks past the gap")
	}
}

func TestAResumedRunTakesItsMarksAnew(t *testing.T) {
	run, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	for look := range 3 {
		issue.Look("same", at.Add(time.Duration(look)*CrunchLookEvery))
	}
	run.PauseFor(CrunchPauseAsked, "")
	if stuckNow(run) != 0 {
		t.Fatal("a paused run has no stuck agents")
	}
	if err := run.Resume(); err != nil {
		t.Fatal(err)
	}
	issue = &run.Issues[0]
	issue.Look("same", at.Add(3*CrunchLookEvery))
	issue.Look("same", at.Add(4*CrunchLookEvery))
	if stuckNow(run) != 0 {
		t.Fatal("marks from before the pause counted")
	}
}

func TestAStuckAgentHasOneRecovery(t *testing.T) {
	run, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	for look := range 3 {
		issue.Look("same", at.Add(time.Duration(look)*CrunchLookEvery))
	}
	first := PlanCrunch(*run, nil)
	if err := run.Recover("u1"); err != nil || stuckNow(run) != 0 {
		t.Fatal(err, stuckNow(run))
	}
	issue = &run.Issues[0]
	for look := range 3 {
		issue.Look("same", at.Add(time.Duration(look+3)*CrunchLookEvery))
	}
	second := PlanCrunch(*run, nil)
	if len(second.Stuck) != 1 || first.Key() == second.Key() {
		t.Fatalf("the lead is not told anew: %+v", second.Stuck)
	}
	if err := run.Recover("u1"); err == nil {
		t.Fatal("recovered twice")
	}
}

func TestSubagentsOfAGoneLeadAreNotStuck(t *testing.T) {
	run, issue := stuckRun()
	issue.Progress = &CrunchProgress{Still: crunchStill}
	run.LeadBlock = "9"
	if stuckNow(run) != 0 {
		t.Fatal("work nobody does was called stuck")
	}
	run.Flags.FullAgents = true
	if stuckNow(run) != 1 {
		t.Fatal("a full agent goes on without its lead")
	}
}

func TestAnAgentsIDFindsItsIssue(t *testing.T) {
	run, _ := stuckRun()
	for id, want := range map[string]bool{
		"Crunch-ab12": true, "crunch-AB12-2": true, "Crunch-ab12-2-3": true, "Crunch-ab12.Scout": true, "Crunch-ab12-2.Scout-2": true,
		"Crunch-ab123": false, "Crunch-ab12-fix": false, "Scout": false, "": false,
	} {
		if got := run.AgentIssue(id) != nil; got != want {
			t.Errorf("%q: %t, want %t", id, got, want)
		}
	}
}

func TestOnlyAnIssueAnAgentIsToWorkOnIsStuck(t *testing.T) {
	still := func() *CrunchProgress { return &CrunchProgress{Still: crunchStill} }
	unread, told, mending := still(), still(), still()
	unread.Report = "c1"
	told.Report, told.Told = "c1", "c1"
	mending.Mend, mending.MendLead = "abc", "7"
	behind := func() *CrunchPR { return &CrunchPR{Head: "abc", Behind: true} }
	run := &CrunchRun{State: CrunchRunning, LeadBlock: "7", Issues: []CrunchIssue{
		{UID: "quiet", Stage: CrunchWorking, Progress: still()},
		{UID: "unread", Stage: CrunchWorking, Progress: unread},
		{UID: "told", Stage: CrunchWorking, Progress: told},
		{UID: "finished", Stage: CrunchWorking, Commit: "abc", PRPending: true, Progress: still()},
		{UID: "mending", Stage: CrunchMerging, Commit: "abc", PR: behind(), Progress: mending},
		{UID: "no mend told", Stage: CrunchMerging, Commit: "abc", PR: behind(), Progress: still()},
		{UID: "aside", Stage: CrunchAside, Progress: still()},
	}}
	var stuck []string
	for _, s := range run.stuckIssues() {
		stuck = append(stuck, s.UID)
	}
	if !slices.Equal(stuck, []string{"quiet", "told", "mending"}) {
		t.Errorf("stuck %q", stuck)
	}
}

func TestAReportStopsTheStuckRuleOnlyUntilTheLeadIsTold(t *testing.T) {
	run, issue := stuckRun()
	at := time.Unix(1_000_000, 0)
	issue.Progress = &CrunchProgress{Report: "c1"}
	for look := range 3 {
		issue.Look("same", at.Add(time.Duration(look)*CrunchLookEvery))
	}
	if stuckNow(run) != 0 || !run.Quiet(issue) {
		t.Fatal("an unread report was called stuck, or a silent agent is still waited for")
	}
	issue.ReportTold()
	if stuckNow(run) != 0 {
		t.Fatal("told and stuck at once: the looks did not start again")
	}
	for look := 3; look < 5; look++ {
		issue.Look("same", at.Add(time.Duration(look)*CrunchLookEvery))
	}
	if stuckNow(run) != 1 {
		t.Fatal("a report kept a hung agent from being stuck for good")
	}
}

func TestAMendIsRecoveredLikeFirstWork(t *testing.T) {
	run, issue := stuckRun()
	issue.Stage, issue.Commit, issue.PR = CrunchMerging, "abc", &CrunchPR{Head: "abc", Failing: []string{"test"}}
	issue.MendTold(run.LeadBlock, time.Now())
	if run.AgentIssue("Crunch-ab12") == nil {
		t.Fatal("the activity of the agent that mends is dropped")
	}
	issue.Progress.Still = crunchStill
	if err := run.Recover("u1"); err != nil {
		t.Fatal(err)
	}
	// An open question stops the work, so nothing is looked at.
	run.Questions = []CrunchQuestion{{ID: "Q1", IssueUID: "u1", State: CrunchWaiting}}
	if issue = &run.Issues[0]; run.Work(issue) != CrunchAtRest {
		t.Fatal("work beside an open question", run.Work(issue))
	}
	run.Questions = nil
	// A push ends the mend.
	issue = &run.Issues[0]
	issue.PR.Head, issue.PR.Failing = "def", nil
	if run.Work(issue) != CrunchAtRest {
		t.Fatal("work", run.Work(issue))
	}
}
