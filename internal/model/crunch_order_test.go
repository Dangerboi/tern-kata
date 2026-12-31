package model_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func orderIssue(id string, edits ...func(*model.CrunchCandidate)) model.CrunchCandidate {
	priority := 1
	c := model.CrunchCandidate{UID: id, Ref: "d#" + id, Ready: true, Priority: &priority}
	for _, edit := range edits {
		edit(&c)
	}
	return c
}

func childOf(uid string) func(*model.CrunchCandidate) {
	return func(c *model.CrunchCandidate) { c.ParentUID = uid }
}

func refsOf(issues []model.CrunchCandidate) []string {
	var out []string
	for _, c := range issues {
		out = append(out, c.UID)
	}
	return out
}

func waitingWhy(plan model.CrunchPlan, uid string) string {
	for _, w := range plan.Waiting {
		if w.UID == uid {
			return w.Why
		}
	}
	return ""
}

func orderEntry(id string, stage model.CrunchStage) model.CrunchIssue {
	return model.CrunchIssue{UID: id, Ref: "d#" + id, Stage: stage}
}

func TestPlanCrunchWorksAParentAfterItsChildren(t *testing.T) {
	issues := []model.CrunchCandidate{orderIssue("p"), orderIssue("c", childOf("p")), orderIssue("o")}
	plan := model.PlanCrunch(model.CrunchRun{}, issues)
	if !slices.Equal(refsOf(plan.Prepare), []string{"c", "o"}) || waitingWhy(plan, "p") != "waits for its child d#c" {
		t.Errorf("prepare %v, waiting %q", refsOf(plan.Prepare), waitingWhy(plan, "p"))
	}
	// The waiting parent does not hold up the first starts.
	run := model.CrunchRun{Issues: []model.CrunchIssue{orderEntry("c", model.CrunchPrepared), orderEntry("o", model.CrunchPrepared), orderEntry("p", model.CrunchPrepared)}}
	plan = model.PlanCrunch(run, issues)
	if !slices.Equal(refsOf(plan.Start), []string{"c", "o"}) || waitingWhy(plan, "p") == "" {
		t.Errorf("start %v, waiting %q", refsOf(plan.Start), waitingWhy(plan, "p"))
	}

	for _, c := range []struct {
		name  string
		child model.CrunchCandidate
		entry []model.CrunchIssue
		why   string
	}{
		{"finished and not merged", orderIssue("c", childOf("p"), func(c *model.CrunchCandidate) { c.Finished = true }), nil, "waits for d#c to be merged"},
		{"owned by another session", orderIssue("c", childOf("p"), func(c *model.CrunchCandidate) { c.Owner = "sam" }), nil, "waits for its child d#c: owned by sam"},
		{"skipped", orderIssue("c", childOf("p")), []model.CrunchIssue{orderEntry("c", model.CrunchSkipped)}, "waits for d#c, which was skipped"},
		{"below the floor", orderIssue("c", childOf("p"), func(c *model.CrunchCandidate) { c.Priority = nil }), nil, "waits for its child d#c, below the priority floor"},
	} {
		plan := model.PlanCrunch(model.CrunchRun{Issues: c.entry}, []model.CrunchCandidate{orderIssue("p"), c.child})
		if got := waitingWhy(plan, "p"); got != c.why || slices.Contains(refsOf(plan.Prepare), "p") != (c.why == "") {
			t.Errorf("%s: waiting %q, prepare %v", c.name, got, refsOf(plan.Prepare))
		}
	}
	closed := orderIssue("p", func(c *model.CrunchCandidate) { c.UnmergedChildren = []string{"d#x"} })
	if plan := model.PlanCrunch(model.CrunchRun{}, []model.CrunchCandidate{closed}); waitingWhy(plan, "p") != "waits for d#x to be merged" {
		t.Errorf("closed unmerged child: %+v", plan)
	}
	// With room for one, the children a prepared parent was split into get it.
	split := model.CrunchRun{Flags: model.CrunchFlags{Limit: 1}, Issues: []model.CrunchIssue{orderEntry("p", model.CrunchPrepared)}}
	if plan := model.PlanCrunch(split, issues[:2]); !slices.Equal(refsOf(plan.Prepare), []string{"c"}) {
		t.Errorf("split parent: prepare %v", refsOf(plan.Prepare))
	}
}

func TestPlanCrunchStartsOnlyConfirmedDesigns(t *testing.T) {
	unchecked := orderEntry("1", model.CrunchPrepared)
	unchecked.DesignCheck = "comment"
	run := model.CrunchRun{Issues: []model.CrunchIssue{unchecked, orderEntry("2", model.CrunchPrepared)},
		Questions: []model.CrunchQuestion{{ID: "Q1", IssueUID: "2", IssueRef: "d#2", State: model.CrunchWaiting}}}
	plan := model.PlanCrunch(run, []model.CrunchCandidate{orderIssue("1"), orderIssue("2"), orderIssue("3")})
	if !slices.Equal(refsOf(plan.Check), []string{"1"}) || len(plan.Start) != 0 || len(plan.Ask) != 0 || plan.Done {
		t.Errorf("check %v, start %v, ask %v, done %v", refsOf(plan.Check), refsOf(plan.Start), plan.Ask, plan.Done)
	}
}

func TestPlanCrunchNamesAScheduledIssueWithClosedBlockersAsScheduled(t *testing.T) {
	later := orderIssue("1", func(c *model.CrunchCandidate) {
		c.Ready, c.BlockedBy, c.ClosedBlockers = false, []string{"gone"}, []string{"gone"}
	})
	plan := model.PlanCrunch(model.CrunchRun{}, []model.CrunchCandidate{later})
	if got := waitingWhy(plan, "1"); got != "scheduled for later or for someday" {
		t.Errorf("waiting %q", got)
	}
}

func TestCrunchSummaryNamesOpenQuestionsAndAStop(t *testing.T) {
	held := orderEntry("2", model.CrunchSkipped)
	held.HeldFor = []string{"Q1"}
	run := model.CrunchRun{Stopped: true, Issues: []model.CrunchIssue{held},
		Questions: []model.CrunchQuestion{{ID: "Q1", IssueUID: "1", IssueRef: "d#1", Text: "Which format?", State: model.CrunchUnanswered}}}
	got := model.CrunchSummary(run, model.CrunchPlan{Holds: map[string][]string{"Q1": {"d#3"}},
		Start: []model.CrunchCandidate{{Ref: "d#4", Title: "left"}}})
	for _, want := range []string{"You stopped it", "- d#1: Which format? (holds up d#2, d#3)", "Not started when the run stopped:\n- d#4 left"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary lacks %q:\n%s", want, got)
		}
	}
}

func TestCheckCrunchDesignRefusesAcceptanceThatNamesNothing(t *testing.T) {
	design := "## Current code\nx\n## Files\n- a.go\n## Change\ny\n## Acceptance\n%s\n## Blockers\nnone\n## Open questions\nn/a\n"
	for _, nothing := range []string{"none", "- n/a", "-", "None.", "TBD", "```\n```"} {
		got := model.CheckCrunchDesign(strings.Replace(design, "%s", nothing, 1), []string{"a.go"})
		if len(got) != 1 || !strings.Contains(got[0], "Acceptance") {
			t.Errorf("%q: %q", nothing, got)
		}
	}
	if got := model.CheckCrunchDesign(strings.Replace(design, "%s", "- none of the tests fail", 1), []string{"a.go"}); got != nil {
		t.Errorf("a real criterion: %q", got)
	}
}
