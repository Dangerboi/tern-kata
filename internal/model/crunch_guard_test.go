package model

import (
	"slices"
	"testing"
)

func TestCrunchWorkSetAsideHoldsItsFiles(t *testing.T) {
	run := CrunchRun{State: CrunchRunning, Started: 1,
		Issues:    []CrunchIssue{planEntry("1", CrunchAside, "a.go"), planEntry("2", CrunchPrepared, "a.go")},
		Questions: []CrunchQuestion{{ID: "Q1", IssueUID: "1", IssueRef: "abc#1", State: CrunchWaiting}},
	}
	plan := PlanCrunch(run, []CrunchCandidate{{UID: "1", Ref: "abc#1", Ready: true}, {UID: "2", Ref: "abc#2", Ready: true}})
	if len(plan.Start) != 0 {
		t.Errorf("start %+v", plan.Start)
	}
}

func TestCrunchWorkMergedButNotPulledHoldsItsFilesAndItsParent(t *testing.T) {
	run := CrunchRun{State: CrunchRunning, Started: 1,
		Issues: []CrunchIssue{
			{UID: "1", Ref: "abc#1", Stage: CrunchHanded, Finished: true, Files: []string{"a.go"}},
			planEntry("2", CrunchPrepared, "a.go"), planEntry("3", CrunchPrepared, "b.go"),
		}}
	done := CrunchCandidate{UID: "1", Ref: "abc#1", Ready: true, ParentUID: "3", Finished: true, Merged: true, Unpulled: true, ChangesAsked: true}
	plan := PlanCrunch(run, []CrunchCandidate{done, {UID: "2", Ref: "abc#2", Ready: true}, {UID: "3", Ref: "abc#3", Ready: true}})
	if len(plan.Start) != 0 {
		t.Errorf("start %+v, waiting %+v", plan.Start, plan.Waiting)
	}
}

func TestCrunchPutBackLeavesAnIssueStartedAgain(t *testing.T) {
	r := crunchRunAt(CrunchPrepared)
	r.Issues[0].Stage, r.Issues[0].LeadBlock, r.Issues[0].Agent = CrunchWorking, "old", "Crunch-a"
	seen := r.Issues[0]
	r.Issues[0].LeadBlock, r.Issues[0].Agent = "new", "Crunch-a-2"
	if err := r.PutBack(seen); !isMoveError(err) || !slices.Equal([]CrunchStage{r.Issues[0].Stage}, []CrunchStage{CrunchWorking}) {
		t.Errorf("put back: %v, %+v", err, r.Issues[0])
	}
}
