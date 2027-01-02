package model_test

import (
	"errors"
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

func TestTheCrunchPageIsThereWithAndWithoutARun(t *testing.T) {
	m := crunchPane(t)
	inBar := slices.ContainsFunc(m.PageBar(), func(e model.PageBarEntry) bool { return e.ID == "crunch" })
	m, cmds := press(m, "7")
	load, asked := agentCmd[model.LoadCrunch](cmds)
	if !inBar || m.Page != model.PageCrunch || !asked || load.ProjectID != 7 {
		t.Fatalf("in the Page bar %v, page %v, read %+v (%v)", inBar, m.Page, load, asked)
	}

	m = onCrunchPage(t, crunchAsking())
	m, _ = model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: m.CrunchRuns})
	m.CrunchPage.EarlierOf = 7 // read before the run started
	m, cmds = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{}})
	if _, again := agentCmd[model.LoadCrunch](cmds); !again {
		t.Error("the earlier runs are not read again once the run ended")
	}
	if _, read, _ := m.CrunchEarlierRuns(); read {
		t.Error("the list from before the run is still shown")
	}
	if m.Page != model.PageCrunch || !strings.Contains(m.Notice, "ended") || len(m.CrunchQuestions()) != 0 {
		t.Errorf("after the run ended: page %v, notice %q", m.Page, m.Notice)
	}
}

func inOtherProject() model.CrunchRun {
	run := crunchAsking()
	run.IssueUID, run.IssueRef, run.ProjectID, run.Project = "r8", "play#r8", 8, "play"
	return run
}

// idleCrunchPage is the Page of work, which has no run but two earlier ones, while play has one.
func idleCrunchPage(t *testing.T) model.Model {
	t.Helper()
	m := crunchPane(t)
	m.Snapshot.Catalog = []model.CatalogProject{{Project: model.Project{ID: 7, UID: "p", Name: "work"}}, {Project: model.Project{ID: 8, UID: "p8", Name: "play"}}}
	m.Collection = model.ProjectCollection("p", "work")
	m.CrunchRuns = []model.CrunchRun{inOtherProject()}
	m, _ = press(m, "7")
	m, _ = model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: m.CrunchRuns, EarlierOf: 7,
		Earlier: []model.CrunchEarlier{{UID: "e1", Ref: "work#e1"}, {UID: "e2", Ref: "work#e2"}}})
	return m
}

func TestTheCursorOfAPageWithoutARunMovesOverOtherAndEarlierRuns(t *testing.T) {
	m := idleCrunchPage(t)
	for _, want := range []string{"r8", "e1", "e2", "e2"} {
		if got := m.SelectedCrunchPlace(); got != want {
			t.Fatalf("on %q, want %q", got, want)
		}
		m, _ = press(m, "down")
	}
	opened, cmds := press(m, "enter")
	if open, ok := agentCmd[model.OpenIssue](cmds); opened.Page != model.PageIssues || !ok || open.Ref != "work/e2" {
		t.Errorf("enter on an earlier run: page %v, open %+v (%v)", opened.Page, open, ok)
	}
}

func TestARunOfAnotherProjectIsShownOnThePage(t *testing.T) {
	for name, open := range map[string]func(model.Model) (model.Model, []model.Cmd){
		"enter": func(m model.Model) (model.Model, []model.Cmd) { return press(m, "enter") },
		"click": func(m model.Model) (model.Model, []model.Cmd) {
			return model.Update(m, model.CrunchPlaceSelectMsg{UID: "r8"})
		},
		"s": func(m model.Model) (model.Model, []model.Cmd) { return press(m, "s") },
	} {
		m, cmds := open(idleCrunchPage(t))
		if load, ok := agentCmd[model.LoadCrunch](cmds); !ok || load.ProjectID != 8 {
			t.Errorf("%s: read %+v (%v)", name, load, ok)
		}
		if run, on := m.CrunchPageRun(); m.Page != model.PageCrunch || !on || run.Project != "play" || len(m.CrunchQuestions()) == 0 {
			t.Errorf("%s: page %v, run %q (%v), %d questions", name, m.Page, run.Project, on, len(m.CrunchQuestions()))
		}
		for _, chord := range []string{"enter", "a"} { // pressed once more
			if _, cmds := press(m, chord); slices.ContainsFunc(cmds, isCrunchAnswer) {
				t.Errorf("%s, then %s: a question was answered before the person moved", name, chord)
			}
		}
		if moved, _ := press(m, "down"); moved.CrunchPageRefusal(model.CrunchTakeAll) != "" {
			t.Errorf("%s: after moving: %q", name, moved.CrunchPageRefusal(model.CrunchTakeAll))
		}
	}
}

func TestEarlierRunsOfAnotherProjectAreNotShown(t *testing.T) {
	m := idleCrunchPage(t)
	if runs, read, _ := m.CrunchEarlierRuns(); !read || len(runs) != 2 {
		t.Fatalf("the shown Project's earlier runs: %v, read %v", runs, read)
	}
	m.CrunchPage.EarlierOf = 8
	if runs, read, _ := m.CrunchEarlierRuns(); read || len(runs) != 0 {
		t.Errorf("the earlier runs of another Project are listed: %v", runs)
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
	refusal := model.CrunchSettled{Connection: m.Connection, QuestionID: "Q2", Runs: []model.CrunchRun{now}, Err: &model.CrunchMoveError{Reason: "Question Q2 is answered already: Slow"}}
	after, _ := model.Update(m, refusal)
	if !strings.Contains(after.Notice, "answered already: Slow") || len(after.CrunchQuestions()) != 1 {
		t.Errorf("notice %q, questions %d", after.Notice, len(after.CrunchQuestions()))
	}
	switched, ask := switchDaemon(t, m)
	switched, _ = model.Update(switched, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", UID: "uidB"}})
	// Nothing of it is applied; the Notice says what was not done.
	if late, cmds := model.Update(switched, refusal); !strings.Contains(late.Notice, "question Q2") || len(cmds) != 0 {
		t.Errorf("an answer of the daemon left behind: notice %q, cmds %#v", late.Notice, cmds)
	}
}

func writing(m model.Model, text string) model.Model {
	m, _ = press(m, "o")
	for _, r := range text {
		m, _ = model.Update(m, model.KeyMsg{Chord: string(r), Text: string(r)})
	}
	return m
}

func sent(t *testing.T, cmds []model.Cmd) model.AnswerCrunch {
	t.Helper()
	got, ok := agentCmd[model.AnswerCrunch](cmds)
	if !ok {
		t.Fatalf("nothing was sent: %#v", cmds)
	}
	return got
}

func TestTheCrunchCursorStaysOnItsQuestion(t *testing.T) {
	m := onCrunchPage(t, crunchAsking())
	m, _ = model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: m.CrunchRuns,
		Outlooks: map[string]model.CrunchOutlook{"r": {Holds: map[string][]string{"Q1": {"work#c", "work#x", "work#y", "work#z"}}}}})
	m, _ = press(m, "right")
	_, cmds := press(m, "enter")
	if got := sent(t, cmds); got.QuestionID != "Q2" || got.Text != "Slow" {
		t.Errorf("after the list reordered: %#v", got)
	}

	// Q2 is answered elsewhere while its choice 2 is highlighted.
	now := crunchAsking()
	now.Questions[1].State = model.CrunchAnswered
	m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{now}})
	m, _ = model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: []model.CrunchRun{now}})
	for _, chord := range []string{"enter", "p", "o"} {
		after, cmds := press(m, chord)
		if len(cmds) != 0 || after.CrunchPage.Own.Open || !strings.Contains(after.Notice, "no question is selected") {
			t.Errorf("%s with the question gone: notice %q, cmds %#v", chord, after.Notice, cmds)
		}
	}
	_, cmds = press(m, "j", "enter")
	if got := sent(t, cmds); got.QuestionID != "Q1" || got.Text != "Right" {
		t.Errorf("after moving: %#v", got)
	}
}

func TestTakeAllCrunchSendsTheQuestionsShown(t *testing.T) {
	_, cmds := press(onCrunchPage(t, crunchAsking()), "a")
	if got := sent(t, cmds); !slices.Equal(got.IDs, []string{"Q1"}) {
		t.Errorf("ids %v", got.IDs)
	}
}

func TestAFailedCrunchAnswerKeepsWhatWasWritten(t *testing.T) {
	m := writing(onCrunchPage(t, crunchAsking()), "mine")
	m, cmds := press(m, "enter")
	sent(t, cmds)
	if m, cmds = press(m, "escape"); !m.CrunchPage.Own.Open || len(cmds) != 0 {
		t.Fatalf("while sending: card %+v", m.CrunchPage.Own)
	}
	failed, _ := model.Update(m, model.CrunchSettled{Connection: m.Connection, Runs: m.CrunchRuns, QuestionID: "Q2", Err: &model.CrunchMoveError{Reason: "the daemon is gone"}})
	if own := failed.CrunchPage.Own; !own.Open || own.Text != "mine" || own.Err == nil {
		t.Errorf("after a refusal: %+v", own)
	}
	landed, _ := model.Update(m, model.CrunchSettled{Connection: m.Connection, Runs: m.CrunchRuns, IDs: []string{"Q2"}})
	if landed.CrunchPage.Own.Open {
		t.Error("the card stayed after the answer landed")
	}
}

func TestAWrittenCrunchAnswerOutlivesItsRun(t *testing.T) {
	m := writing(onCrunchPage(t, crunchAsking()), "mine")
	m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{}})
	if own := m.CrunchPage.Own; m.Page != model.PageCrunch || !own.Open || own.Text != "mine" || own.Err == nil {
		t.Fatalf("page %v, card %+v", m.Page, own)
	}
	m, cmds := press(m, "enter")
	if len(cmds) != 0 || m.CrunchPage.Own.Text != "mine" {
		t.Errorf("send into an ended run: %#v, %+v", cmds, m.CrunchPage.Own)
	}
	if m, _ = press(m, "escape"); m.Page != model.PageCrunch || m.CrunchPage.Own.Open {
		t.Errorf("after closing the card: page %v, card %+v", m.Page, m.CrunchPage.Own)
	}
}

func TestADaemonSwitchNamesAWrittenCrunchAnswer(t *testing.T) {
	m, ask := switchDaemon(t, onCrunchPage(t, crunchAsking()))
	// The switch is still out.
	m, _ = press(m, "7")
	m = writing(m, "mine")
	if !m.CrunchPage.Own.Open {
		t.Fatalf("no card: %v %q", m.Page, m.Notice)
	}
	switched := model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", UID: "uidB"}}
	after, _ := model.Update(m, switched)
	if !strings.Contains(after.Notice, "the answer to question Q2") {
		t.Errorf("unsent: notice %q", after.Notice)
	}

	m, _ = press(m, "enter")
	m, _ = model.Update(m, switched)
	late, _ := model.Update(m, model.CrunchSettled{Connection: m.Connection - 1, QuestionID: "Q2", Err: &model.CrunchMoveError{Reason: "refused"}})
	if !strings.Contains(late.Notice, "question Q2") || !strings.Contains(late.Notice, "failed") {
		t.Errorf("refused after the switch: notice %q", late.Notice)
	}
}

func TestACrunchReadSaysARunEndedAndAnOvertakenOneIsDropped(t *testing.T) {
	m := onCrunchPage(t, crunchAsking())
	ended, _ := model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: []model.CrunchRun{}})
	if !strings.Contains(ended.Notice, "ended") {
		t.Errorf("notice %q", ended.Notice)
	}

	// The read that is out started before the answer was written.
	old := m.CrunchRuns
	m, _ = press(m, "enter")
	now := crunchAsking()
	now.Questions[1].State = model.CrunchAnswered
	m, _ = model.Update(m, model.CrunchSettled{Connection: m.Connection, Runs: []model.CrunchRun{now}, IDs: []string{"Q2"}})
	m, cmds := model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: old})
	if n := len(m.CrunchQuestions()); n != 1 {
		t.Errorf("%d questions after the older read", n)
	}
	if _, again := agentCmd[model.LoadCrunch](cmds); !again {
		t.Errorf("nothing read again: %#v", cmds)
	}
}

func TestTheCrunchPageSaysADesignWaitsAndOpensReadOnlyWithoutAnActor(t *testing.T) {
	run := crunchRun(model.CrunchRunning, model.CrunchIssue{UID: "a", Ref: "work#a", Stage: model.CrunchPrepared, DesignCheck: "c"})
	m := onCrunchPage(t, run)
	if !slices.ContainsFunc(m.CrunchStateRows(), func(r model.CrunchRow) bool { return r.Detail == "its design waits to be checked" }) {
		t.Errorf("rows %+v", m.CrunchStateRows())
	}
	m = crunchPane(t)
	m.Actor, m.ReadOnly = "", true
	_, cmds := press(m, "w")
	if _, ok := agentCmd[model.LoadCrunch](cmds); !ok {
		t.Errorf("no read without an actor: %#v", cmds)
	}
}

func TestPuttingACrunchQuestionOffIsNotAskingIt(t *testing.T) {
	ask := func(run model.CrunchRun, working bool) []string {
		issue := model.CrunchIssue{UID: "w", Ref: "work#w", Stage: model.CrunchWorking}
		if working {
			run.Issues = append(slices.Clone(run.Issues), issue)
		}
		var open []model.CrunchCandidate
		if working {
			open = append(open, model.CrunchCandidate{UID: "w", Ref: "work#w"})
		}
		for _, uid := range []string{"a", "b", "c", "d"} {
			priority := 1
			open = append(open, model.CrunchCandidate{UID: uid, Ref: "work#" + uid, Ready: true, Priority: &priority})
		}
		return model.PlanCrunch(run, open).Ask
	}
	run := crunchAsking()
	run.Questions = run.Questions[:2]
	run.Issues = append(run.Issues, model.CrunchIssue{UID: "c", Ref: "work#c", Stage: model.CrunchPrepared},
		model.CrunchIssue{UID: "d", Ref: "work#d", Stage: model.CrunchPrepared})
	if err := run.PutOffQuestion("Q1"); err != nil {
		t.Fatal(err)
	}
	if got := ask(run, true); !slices.Equal(got, []string{"Q2"}) {
		t.Errorf("the first round: %v", got)
	}
	// The form that was open while it was put off counts once, also when nothing else could start.
	run.FormShown([]string{"Q1"}, true)
	if q := run.Question("Q1"); q.State != model.CrunchWaiting || q.Asked != 1 {
		t.Errorf("after one form: %+v", q)
	}
	if got := ask(run, false); !slices.Contains(got, "Q1") {
		t.Errorf("at the end: %v", got)
	}
}

func TestTheCrunchPageOpensWithNoProjectAndListsEveryRun(t *testing.T) {
	m := idleCrunchPage(t)
	m, _ = press(m, "1")
	m.Bound, m.Collection = false, model.InboxCollection()
	m, _ = press(m, "7")
	if runs := m.CrunchOtherRuns(); m.Page != model.PageCrunch || len(runs) != 1 || m.SelectedCrunchPlace() != "r8" {
		t.Errorf("page %v, runs %+v, on %q", m.Page, runs, m.SelectedCrunchPlace())
	}
}

// readAgain answers the reads the Page has out with run: the first is dropped when newer records came while it was out.
func readAgain(m model.Model, run model.CrunchRun) model.Model {
	for range 2 {
		m, _ = model.Update(m, model.CrunchLoaded{Connection: m.Connection, Runs: []model.CrunchRun{run}})
	}
	return m
}

func TestAKeyOnItsWayAnswersNoQuestionOfARunThatJustAppeared(t *testing.T) {
	next := crunchAsking()
	next.IssueUID, next.IssueRef = "r2", "work#r2"
	replaced := onCrunchPage(t, crunchAsking())
	idle := idleCrunchPage(t)
	idle.CrunchRuns = nil
	for name, m := range map[string]model.Model{"in place of another": replaced, "on an idle Page": idle} {
		if name == "on an idle Page" {
			m, _ = press(m, "n")
			m, _ = press(m, "escape")
			m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{next}})
		} else {
			m = readAgain(m, next)
		}
		if run, on := m.CrunchPageRun(); !on || run.IssueUID != "r2" {
			t.Fatalf("%s: fixture: run %+v (%v)", name, run, on)
		}
		for _, chord := range []string{"enter", "a"} {
			if _, cmds := press(m, chord); slices.ContainsFunc(cmds, isCrunchAnswer) {
				t.Errorf("%s: %s answered", name, chord)
			}
		}
		moved, _ := press(m, "down")
		if _, ok := moved.SelectedCrunchQuestion(); !ok {
			t.Errorf("%s: no question is selected after moving", name)
		}
	}
}

func TestAnAnswerWrittenForAnEndedRunDoesNotGoToTheNextOne(t *testing.T) {
	m := writing(onCrunchPage(t, crunchAsking()), "my words")
	next := crunchAsking()
	next.IssueUID, next.IssueRef = "r2", "work#r2"
	m = readAgain(m, next)
	m, cmds := press(m, "enter")
	if _, sent := agentCmd[model.AnswerCrunch](cmds); sent || !m.CrunchPage.Own.Open || m.CrunchPage.Own.Text != "my words" || m.CrunchPage.Own.Err == nil {
		t.Errorf("sent %v, card %+v", sent, m.CrunchPage.Own)
	}
}

func TestEarlierRunsThatCouldNotBeReadAreAskedForAgainOnceKataAnswers(t *testing.T) {
	m := idleCrunchPage(t)
	m.CrunchPage.Earlier, m.CrunchPage.EarlierErr = nil, errors.New("down")
	m.Collections = []model.Collection{m.Collection}
	m, asked := model.Update(m, model.CollectionSelected{Collection: m.Collection})
	read, _ := agentCmd[model.ReadSnapshot](asked)
	m, cmds := model.Update(m, model.SnapshotLoaded{Request: read.Request, Query: read.Query, Snapshot: m.Snapshot})
	if _, again := agentCmd[model.LoadCrunch](cmds); m.Loading || !again {
		t.Errorf("loading %v, asked again %v", m.Loading, again)
	}
}

func isCrunchAnswer(cmd model.Cmd) bool { _, ok := cmd.(model.AnswerCrunch); return ok }

func TestTheCursorStaysOnItsRowWhenARunOfAnotherProjectIsListedAboveIt(t *testing.T) {
	for _, before := range []string{"", "a row of another Project"} {
		cursorStays(t, before)
	}
}

func cursorStays(t *testing.T, before string) {
	t.Helper()
	m := idleCrunchPage(t)
	m.CrunchRuns, m.CrunchPage.Place = []model.CrunchRun{}, before
	m, _ = press(m, "n")
	m, _ = press(m, "escape")
	if at := m.SelectedCrunchPlace(); at != "e1" {
		t.Fatalf("fixture: on %q", at)
	}
	m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{inOtherProject()}})
	if at := m.SelectedCrunchPlace(); at != "e1" {
		t.Errorf("from %q the cursor went to %q by itself", before, at)
	}
}

func TestTheCursorStaysOnItsRowWithNoProjectShown(t *testing.T) {
	m := idleCrunchPage(t)
	m, _ = press(m, "1")
	m.Bound, m.Collection, m.CrunchPage.Place = false, model.InboxCollection(), "e1"
	m, _ = press(m, "7")
	above := inOtherProject()
	above.IssueUID, above.ProjectID, above.Project = "r9", 9, "acme"
	m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{inOtherProject(), above}})
	if runs := m.CrunchOtherRuns(); len(runs) != 2 || runs[0].IssueUID != "r9" {
		t.Fatalf("fixture: runs %+v", runs)
	}
	if at := m.SelectedCrunchPlace(); at != "r8" {
		t.Errorf("the cursor went to %q by itself", at)
	}
}
