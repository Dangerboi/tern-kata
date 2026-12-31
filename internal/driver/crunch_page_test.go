package driver_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func crunchPageOpen(t *testing.T, question model.CrunchQuestion) driver.State {
	t.Helper()
	s := projectPane(t, 160, agentIssue("t1"))
	s.Model.CrunchRuns = []model.CrunchRun{{IssueUID: "r", IssueRef: "work#r", ProjectID: 7, Project: "work", State: model.CrunchRunning,
		Issues:    []model.CrunchIssue{{UID: "a", Ref: "work#a", Title: "Merging", Stage: model.CrunchParked}},
		Questions: []model.CrunchQuestion{question}}}
	s = step(t, s, key("7")).State
	if !s.Model.OnCrunch() {
		t.Fatalf("7 did not open the Page")
	}
	return s
}

func TestTheCrunchPageDrawsAQuestionAndAClickAnswersIt(t *testing.T) {
	s := crunchPageOpen(t, model.CrunchQuestion{ID: "Q1", IssueRef: "work#c", Text: "Left or right?\x1b]0;x\a", Findings: "Both\x07 work.\nPick one.",
		Options: []string{"Left\x1b", "Right"}, Recommendation: "Right", State: model.CrunchWaiting})
	for name, size := range map[string]model.ResizeMsg{"wide": {Cols: 160, Rows: 40}, "narrow": {Cols: 40, Rows: 40}, "short": {Cols: 160, Rows: 10}} {
		shown := step(t, s, size).State
		text := wireTextOf(t, shown)
		wantText(t, name, text, "Left or right?", "Holds up:", "Pick one.", "Right (recommended)", "Own words", "Put off", "Take all recommendations",
			"Waiting on pull requests (1)")
		if strings.ContainsAny(text, "\x1b\a") {
			t.Errorf("%s: a control character from the question is drawn", name)
		}
	}
	out := step(t, s, click("main.columns.list.crunch.Q1.choices.choice0", view.CrunchOptionClick("Q1", 0)))
	if len(out.Cmds) != 1 {
		t.Fatalf("cmds %#v", out.Cmds)
	}
	if got := out.Cmds[0].(model.AnswerCrunch); got.QuestionID != "Q1" || got.Text != "Left\x1b" {
		t.Errorf("the click answered %#v", got)
	}
}
