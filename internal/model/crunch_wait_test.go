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
			run.Waits(at(d), false)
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
	run.Waits(at(0), false)
	run.Heard(at(time.Second))
	run.Waits(at(time.Minute), false)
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

	// Found stuck long into the wait: the lead is told first and has its 30 minutes from then.
	stuck, issue = stuckRun()
	stuck.ToldAt = &start
	held(stuck, 2*time.Hour)
	for look := range crunchStill + 1 {
		issue.Look("same", at(2*time.Hour-time.Duration(crunchStill-look)*CrunchLookEvery))
	}
	if stuck.LeadSilent(at(2*time.Hour), patience) {
		t.Error("silent in the moment the agent is found stuck")
	}
	held(stuck, 2*time.Hour+patience)
	if !stuck.LeadSilent(at(2*time.Hour+patience), patience) {
		t.Error("not silent 30 minutes after the agent was found stuck")
	}

	// The person takes their time over a form, whatever the agents do.
	stuck, issue = stuckRun()
	stuck.ToldAt = &start
	issue.progress().Still = crunchStill
	for d := time.Duration(0); d <= time.Hour; d += time.Minute {
		stuck.Waits(at(d), true)
	}
	if stuck.LeadSilent(at(time.Hour), patience) {
		t.Error("a stuck agent ended the excuse of an open form")
	}
}

// A stopping run keeps that its lead is silent; a wait shows the lead is there, and the run must not end without it.
func TestACrunchWaitTakesBackAKeptSilence(t *testing.T) {
	now := time.Now()
	for name, wait := range map[string]func(*CrunchRun){
		"begun": func(r *CrunchRun) { r.Waits(now, false) },
		"over":  func(r *CrunchRun) { r.LeadWait = &CrunchWait{}; r.WaitOver(now) },
	} {
		run := CrunchRun{Unheard: "silent"}
		wait(&run)
		if run.Unheard != "" {
			t.Errorf("%s: still %q", name, run.Unheard)
		}
		run = CrunchRun{Unheard: "no message could be delivered", UnsentSince: &now}
		wait(&run)
		if run.Unheard == "" {
			t.Errorf("%s: a lead out of reach is taken to be reached", name)
		}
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
	issue.Stage = CrunchAside
	if err := run.Begin("u", CrunchBegin{}, time.Now()); err != nil || issue.AwaitsPR() {
		t.Fatalf("started again: %v, %+v", err, issue)
	}
	issue.PRPending = true
	if err := run.Reopen("u", "more", time.Now()); err != nil || issue.AwaitsPR() {
		t.Fatalf("reopened: %v, %+v", err, issue)
	}
}

// A form and a wait for a subagent ran together; once the form is answered, the agent found stuck long before does not make
// the lead silent at once.
func TestACrunchLeadsSilenceCountsFromAWaitBegunAfterAStuckAgent(t *testing.T) {
	const patience = 30 * time.Minute
	start := time.Unix(1_000_000, 0)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	run, issue := stuckRun()
	run.ToldAt = &start
	issue.progress().Still, issue.progress().StuckAt = crunchStill, &start
	for d := time.Duration(0); d <= time.Hour; d += time.Minute {
		run.Waits(at(d), true)
	}
	run.Waits(at(time.Hour), false)
	if run.LeadSilent(at(time.Hour+patience-time.Second), patience) || !run.LeadSilent(at(time.Hour+patience), patience) {
		t.Error("not counted from the answer of the form")
	}
}

func TestACrunchLeadsSilenceTimesStartOverAfterAGapBetweenDrives(t *testing.T) {
	start := time.Unix(1_000_000, 0)
	run := CrunchRun{ToldAt: &start, UnsentSince: &start, LeadWait: &CrunchWait{Since: start, Said: start}}
	run.Drove(start, 5*time.Minute)
	if run.Drove(start.Add(10*time.Second), 5*time.Minute) {
		t.Error("every drive writes the record")
	}
	if !run.Drove(start.Add(5*time.Minute), 5*time.Minute) || !run.ToldAt.Equal(start) {
		t.Errorf("a short gap counted as time nobody looked: told %v", run.ToldAt)
	}
	woke := start.Add(time.Hour)
	run.Drove(woke, 5*time.Minute)
	if !run.ToldAt.Equal(woke) || !run.UnsentSince.Equal(woke) || !run.LeadWait.Since.Equal(woke) {
		t.Errorf("told %v, unsent %v, waiting since %v", run.ToldAt, run.UnsentSince, run.LeadWait.Since)
	}
}

func TestACrunchWaitForABlockerGivesOnlyThatBlockersReason(t *testing.T) {
	c := CrunchCandidate{Unmerged: []string{"demo#a", "other#b"}}
	c.CannotCheck("other#b", "`gh` cannot tell whether it is: not logged in")
	if got := c.unmergedWhy("demo#a"); got != "waits for demo#a to be merged" {
		t.Errorf("why %q", got)
	}
	if got, want := c.unmergedWhy("other#b"), "waits for other#b to be merged (`gh` cannot tell whether it is: not logged in)"; got != want {
		t.Errorf("why %q, want %q", got, want)
	}
}
