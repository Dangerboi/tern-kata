package model

import (
	"testing"
	"time"
)

func TestACrunchWaitKeepsItsLeadFromSilenceOnlyWhileItIsLive(t *testing.T) {
	const patience = 30 * time.Minute
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	told := func() CrunchRun { return CrunchRun{State: CrunchRunning, ToldAt: &start} }
	// held says every minute from the start to until that the lead waits.
	held := func(run *CrunchRun, until time.Duration) {
		for d := time.Duration(0); d <= until; d += time.Minute {
			run.Waits(at(d))
		}
	}

	run := told()
	held(&run, time.Hour)
	if run.LeadSilent(at(time.Hour), patience) {
		t.Error("silent while waiting")
	}
	run.WaitOver(at(time.Hour))
	if run.LeadSilent(at(time.Hour+29*time.Minute), patience) || !run.LeadSilent(at(time.Hour+30*time.Minute), patience) {
		t.Error("an ended wait does not give 30 minutes anew")
	}

	// Its end was never reported, as by a program that died or was started again.
	run = told()
	held(&run, time.Hour)
	if run.LeadSilent(at(time.Hour+29*time.Minute), patience) || !run.LeadSilent(at(time.Hour+31*time.Minute), patience) {
		t.Error("a wait that is heard of no more is not over 30 minutes later")
	}

	run = told()
	held(&run, CrunchWaitMost+patience)
	if !run.LeadSilent(at(CrunchWaitMost+patience), patience) {
		t.Error("a wait without end keeps the lead from silence for ever")
	}

	// A command that ran beside the wait drops the mark; the next report sets it again.
	run = told()
	run.Waits(at(0))
	run.Heard(at(time.Second))
	run.Waits(at(time.Minute))
	if !run.LeadExcused(at(time.Minute)) {
		t.Error("the report after a command does not count")
	}

	stuck, issue := stuckRun()
	stuck.ToldAt = &start
	issue.progress().Still = crunchStill
	held(stuck, patience)
	if !stuck.LeadSilent(at(patience), patience) {
		t.Error("a waiting lead with a stuck agent is never silent")
	}
}

// A run made before `finish` had a mark of its own kept the finished commit of an Issue it reopened.
func TestOnlyFinishMakesACrunchIssueWaitForItsPullRequest(t *testing.T) {
	run := CrunchRun{State: CrunchRunning, Issues: []CrunchIssue{{UID: "u", Ref: "demo#u", Stage: CrunchWorking, Commit: "abc"}}}
	issue := &run.Issues[0]
	if issue.AwaitsPR() || run.Work(issue) == CrunchAtRest {
		t.Fatal("work on an Issue with an old commit is taken for finished")
	}
	if err := run.Finish("u", "def"); err != nil || !issue.AwaitsPR() {
		t.Fatalf("finished: %v, %+v", err, issue)
	}
	if err := run.Reopen("u", "more", time.Now()); err != nil || issue.AwaitsPR() {
		t.Fatalf("reopened: %v, %+v", err, issue)
	}
}
