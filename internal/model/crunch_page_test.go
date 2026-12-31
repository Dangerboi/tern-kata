package model_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func crunchAsking() model.CrunchRun {
	run := crunchRun(model.CrunchRunning,
		model.CrunchIssue{UID: "a", Ref: "work#a", Stage: model.CrunchPrepared, HeldFor: []string{"Q2"}},
		model.CrunchIssue{UID: "b", Ref: "work#b", Stage: model.CrunchPrepared, HeldFor: []string{"Q2"}})
	run.Actor = "dana"
	run.Questions = []model.CrunchQuestion{
		{ID: "Q1", IssueUID: "c", IssueRef: "work#c", Text: "Left or right?", Options: []string{"Left", "Right"}, Recommendation: "Right", State: model.CrunchWaiting},
		{ID: "Q2", IssueUID: "d", IssueRef: "work#d", Text: "Fast or slow?", Options: []string{"Fast", "Slow"}, State: model.CrunchWaiting},
		{ID: "Q3", IssueUID: "e", IssueRef: "work#e", Text: "Done already", State: model.CrunchAnswered},
	}
	return run
}

func onCrunchPage(t *testing.T, run model.CrunchRun) model.Model {
	t.Helper()
	m := crunchPane(t)
	m.CrunchRuns = []model.CrunchRun{run}
	m, _ = press(m, "7")
	if m.Page != model.PageCrunch {
		t.Fatalf("page %v", m.Page)
	}
	return m
}

func hasCrunchEntry(m model.Model) (bar, menu bool) {
	bar = slices.ContainsFunc(m.PageBar(), func(e model.PageBarEntry) bool { return e.ID == "crunch" })
	m, _ = press(m, "escape")
	menu = slices.ContainsFunc(m.PickerEntries(), func(e model.PickerEntry) bool { return e.Kind == model.EntryLettered && e.Page == model.PageCrunch })
	return bar, menu
}

func TestTheCrunchPageExistsOnlyWhileARunOfTheShownProjectDoes(t *testing.T) {
	m := crunchPane(t)
	m.Collections = []model.Collection{m.Collection}
	other := crunchAsking()
	other.ProjectID = 8
	for name, runs := range map[string][]model.CrunchRun{"no run": nil, "another Project's run": {other}} {
		m.CrunchRuns = runs
		if bar, menu := hasCrunchEntry(m); bar || menu {
			t.Errorf("%s: in the Page bar %v, in the Menu %v", name, bar, menu)
		}
		if after, _ := press(m, "7"); after.Page == model.PageCrunch {
			t.Errorf("%s: 7 opened the Page", name)
		}
	}
	m.CrunchRuns = []model.CrunchRun{crunchRun(model.CrunchPaused)}
	if bar, menu := hasCrunchEntry(m); !bar || !menu {
		t.Errorf("paused run: in the Page bar %v, in the Menu %v", bar, menu)
	}

	m = onCrunchPage(t, crunchAsking())
	m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{}})
	if m.Page != model.PageIssues || !strings.Contains(m.Notice, "ended") {
		t.Errorf("after the run ended: page %v, notice %q", m.Page, m.Notice)
	}
}

func TestCrunchQuestionsThatHoldUpMostComeFirst(t *testing.T) {
	m := onCrunchPage(t, crunchAsking())
	ids := func() (out []string) {
		for _, q := range m.CrunchQuestions() {
			out = append(out, q.ID)
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"Q2", "Q1"}) {
		t.Fatalf("from the record: %v", got)
	}
	m, _ = model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: m.CrunchRuns,
		Outlooks: map[string]model.CrunchOutlook{"r": {Holds: map[string][]string{"Q1": {"work#c", "work#x", "work#y", "work#z"}}}}})
	if got := ids(); !slices.Equal(got, []string{"Q1", "Q2"}) {
		t.Errorf("with what Kata says they hold up: %v", got)
	}
}

func TestEachCrunchAnswerAsksTheGatewayOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		keys     []string
		kind     model.CrunchAnswerKind
		id, text string
	}{
		"the highlighted choice": {[]string{"j", "enter"}, model.CrunchAnswerText, "Q1", "Right"},
		"another choice":         {[]string{"right", "enter"}, model.CrunchAnswerText, "Q2", "Slow"},
		"put off":                {[]string{"p"}, model.CrunchAnswerPutOff, "Q2", ""},
		"all recommendations":    {[]string{"a"}, model.CrunchAnswerRecommend, "", ""},
		"own words":              {[]string{"o", "n", "o", "enter"}, model.CrunchAnswerText, "Q2", "no"},
	} {
		m := onCrunchPage(t, crunchAsking())
		var cmds []model.Cmd
		for _, chord := range tt.keys {
			m, cmds = model.Update(m, model.KeyMsg{Chord: chord, Text: map[bool]string{true: chord}[len(chord) == 1]})
		}
		got, ok := agentCmd[model.AnswerCrunch](cmds)
		if !ok || got.Kind != tt.kind || got.QuestionID != tt.id || got.Text != tt.text || got.RunUID != "r" || got.Actor != "dana" {
			t.Errorf("%s: %#v", name, cmds)
			continue
		}
		if _, again := press(m, "p"); len(again) != 0 {
			t.Errorf("%s: a second answer was sent: %#v", name, again)
		}
	}
}

func TestAReadOnlyPaneAndAnotherActorSeeTheCrunchPageButCannotAnswer(t *testing.T) {
	theirs := crunchAsking()
	theirs.Actor = "sam"
	readOnlyPage := onCrunchPage(t, crunchAsking())
	readOnlyPage.ReadOnly = true
	for name, tt := range map[string]struct {
		m    model.Model
		want string
	}{"read-only": {readOnlyPage, model.ReadOnlyRefusal}, "another actor": {onCrunchPage(t, theirs), "sam"}} {
		for _, chord := range []string{"enter", "o", "p", "a"} {
			after, cmds := press(tt.m, chord)
			if len(cmds) != 0 || !strings.Contains(after.Notice, tt.want) || after.CrunchPage.Own.Open {
				t.Errorf("%s, %s: notice %q, cmds %#v", name, chord, after.Notice, cmds)
			}
		}
	}
}

func TestARefusedCrunchAnswerRedrawsAndOneFromTheOldDaemonIsDropped(t *testing.T) {
	m, _ := press(onCrunchPage(t, crunchAsking()), "p")
	now := crunchAsking()
	now.Questions = now.Questions[:1]
	refusal := model.CrunchSettled{Connection: m.Connection, Runs: []model.CrunchRun{now}, Err: &model.CrunchMoveError{Reason: "Question Q2 is answered already: Slow"}}
	after, _ := model.Update(m, refusal)
	if !strings.Contains(after.Notice, "answered already: Slow") || len(after.CrunchQuestions()) != 1 {
		t.Errorf("notice %q, questions %d", after.Notice, len(after.CrunchQuestions()))
	}
	switched, ask := switchDaemon(t, m)
	switched, _ = model.Update(switched, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", UID: "uidB"}})
	before := switched.Notice
	if late, cmds := model.Update(switched, refusal); late.Notice != before || len(cmds) != 0 {
		t.Errorf("an answer of the daemon left behind: notice %q, cmds %#v", late.Notice, cmds)
	}
}
