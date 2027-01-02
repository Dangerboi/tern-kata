package driver_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

func crunchCardOpen(t *testing.T) driver.State {
	t.Helper()
	return step(t, projectPane(t, 160, agentIssue("t1")), key("shift+z")).State
}

func TestTheIssueListDrawsACrunchButtonThatOpensTheCard(t *testing.T) {
	s := projectPane(t, 160, agentIssue("t1"))
	const id = "main.filters.crunch"
	var act string
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if n.ID == id {
			actions, _ := n.P["actions"].(map[string]any)
			act, _ = actions["click"].(string)
		}
	}
	if act == "" {
		t.Fatalf("no button %s on the list", id)
	}
	narrow := step(t, s, resize(model.FoldedLegendCols-1)).State
	for _, n := range wireNodes(t, view.Render(narrow.Model, now)) {
		if n.ID == id {
			t.Error("a narrow Pane draws the button")
		}
	}
	if got := step(t, s, click(id, act)).State.Model.TopCard(); got != model.CardCrunch {
		t.Errorf("the button opened %v", got)
	}
}

func TestTheStartCardShowsEveryOptionAndNothingOfWhatIsNotAvailable(t *testing.T) {
	s := crunchCardOpen(t)
	text := wireTextOf(t, s)
	wantText(t, "the start card", text, "Label", "Lowest priority", "Every priority", "Limit", "Parallel", "Verify", "Split", "Tab", "Background", "Preview")
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		// projectPane has no Pane block, so Split is off.
		if n.ID == "layer.crunch.foot.split" && n.P["disabled"] == nil {
			t.Error("Split is on with no Pane block")
		}
	}
	for _, hidden := range []string{"--pr", "--merge", "full agents"} {
		if strings.Contains(text, hidden) {
			t.Errorf("the card mentions %q", hidden)
		}
	}
}

func TestAFieldsErrorIsDrawnUnderIt(t *testing.T) {
	s := feed(t, crunchCardOpen(t), model.FocusFieldMsg{Field: model.CrunchCardLimit}, key("x"), key("ctrl+t")).State
	if _, ok := nodeText(t, s, "layer.crunch.limit-error"); !ok {
		t.Errorf("no error beside the limit: %q", wireTextOf(t, s))
	}
}

func TestALongPreviewScrollsInANarrowAndAShortPane(t *testing.T) {
	long := strings.Repeat("a very long Issue title ", 20)
	plan := model.CrunchPlan{}
	for i := range 200 {
		plan.Prepare = append(plan.Prepare, model.CrunchCandidate{UID: fmt.Sprint(i), Ref: fmt.Sprintf("work#i%d", i), Title: long + "\x1b]0;x\a"})
	}
	for name, size := range map[string]model.ResizeMsg{"narrow": {Cols: 50, Rows: 40}, "short": {Cols: 160, Rows: 12}} {
		out := step(t, step(t, crunchCardOpen(t), size).State, key("ctrl+r"))
		if len(out.Cmds) != 1 {
			t.Fatalf("%s: cmds %#v", name, out.Cmds)
		}
		ask := out.Cmds[0].(model.PreviewCrunch)
		s := step(t, out.State, model.CrunchPreviewed{ProjectID: ask.ProjectID, Flags: ask.Flags, Plan: plan}).State
		for range 150 {
			s = step(t, s, key("down")).State
		}
		var selected string
		for _, n := range wireNodes(t, view.Render(s.Model, now)) {
			if n.ID == view.CrunchListID {
				selected, _ = n.P["selected"].(string)
			}
		}
		// The first row is the section's heading, so the row under the cursor is one further.
		if want := view.CrunchListID + ".r151"; selected != want {
			t.Errorf("%s: selected %q, want %q", name, selected, want)
		}
		if text := wireTextOf(t, s); strings.ContainsAny(text, "\x1b\a") {
			t.Errorf("%s: a control character from a title is drawn", name)
		}
	}
}

func TestARunsCardOffersItsActionsInTheFoot(t *testing.T) {
	s := projectPane(t, 160, agentIssue("t1"))
	s.Model.CrunchRuns = []model.CrunchRun{{IssueUID: "r", IssueRef: "work#r", ProjectID: 7, Project: "work", State: model.CrunchPaused, Pause: model.CrunchPauseLeadGone,
		Issues: []model.CrunchIssue{{UID: "a", Ref: "work#a", Title: "Held", Stage: model.CrunchWorking}}}}
	s = step(t, s, key("shift+z")).State
	wantText(t, "a paused run", wireTextOf(t, s), "Paused: its lead is gone.", "Being worked (1)", "Held", "Continue in a split", "Continue in a tab",
		"Continue in the background", "Stop", "Go to the lead")
	asked := step(t, s, key("x")).State
	wantText(t, "the question", wireTextOf(t, asked), "Stop the Crunch run?", "Keep running")
	stop := step(t, asked, click("layer.crunch.foot.stop-yes", footButton(t, asked, "layer.crunch.foot.stop-yes")))
	if len(stop.Cmds) != 1 || !stop.Cmds[0].(model.SetCrunchState).Stop {
		t.Errorf("cmds %#v", stop.Cmds)
	}
}

// A run whose lead works without something says so on its card.
func TestARunsCardNamesWhatItsLeadWorksWithout(t *testing.T) {
	s := projectPane(t, 200, agentIssue("t1"))
	s.Model.CrunchRuns = []model.CrunchRun{{IssueUID: "r", IssueRef: "work#r", ProjectID: 7, Project: "work", State: model.CrunchRunning, LeadProgram: program.Pi}}
	s = step(t, s, key("shift+z")).State
	wantText(t, "a pi run", wireTextOf(t, s), "pi has no subagents")
}

func TestAPreviewIsBroughtIntoView(t *testing.T) {
	work := model.CrunchPlan{Prepare: []model.CrunchCandidate{{UID: "a", Ref: "work#a", Title: "Fix it"}}}
	for name, tc := range map[string]struct {
		answer model.CrunchPreviewed
		want   []tern.Op
	}{
		"work":    {model.CrunchPreviewed{Plan: work}, []tern.Op{tern.OpReveal("layer.crunch.list", "start")}},
		"merging": {model.CrunchPreviewed{Plan: work, Merging: "It merges into main."}, []tern.Op{tern.OpReveal("layer.crunch.merging", "start")}},
		"nothing": {model.CrunchPreviewed{}, []tern.Op{tern.OpReveal("layer.crunch.nothing", "start")}},
		"failed":  {model.CrunchPreviewed{Err: errors.New("no daemon")}, nil},
	} {
		out := step(t, crunchCardOpen(t), key("ctrl+r"))
		ask := out.Cmds[0].(model.PreviewCrunch)
		tc.answer.ProjectID, tc.answer.Flags = ask.ProjectID, ask.Flags
		got := step(t, out.State, tc.answer)
		wantOps(t, got, tc.want...)
		for _, op := range got.Ops {
			if !slices.ContainsFunc(wireNodes(t, *got.View), func(n tern.WireNode) bool { return n.ID == op[1] }) {
				t.Errorf("%s: %v names a node that is not drawn", name, op)
			}
		}
		// A run that started meanwhile is what the card shows now.
		running := out.State
		running.Model.CrunchRuns = []model.CrunchRun{{IssueUID: "r", IssueRef: "work#r", ProjectID: ask.ProjectID, State: model.CrunchRunning}}
		if ops := step(t, running, tc.answer).Ops; slices.ContainsFunc(ops, func(op tern.Op) bool { return op[0] == "reveal" }) {
			t.Errorf("%s: a run's card was scrolled: %v", name, ops)
		}
		// The card may be closed before Tern gets to the reveal.
		if gone := step(t, got.State, &tern.ErrorEvent{Msg: "unknown id layer.crunch.list"}); gone.Err != nil {
			t.Errorf("%s: %v", name, gone.Err)
		}
	}
}
