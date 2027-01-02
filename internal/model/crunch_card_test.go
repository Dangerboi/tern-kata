package model_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// crunchPane lists the Project work, in a Pane that knows its agents.
func crunchPane(t *testing.T, leads ...model.AgentEntry) model.Model {
	t.Helper()
	m := cardModel()
	m.Actor, m.Cols = "dana", 160
	m.Bound, m.Project = true, model.Project{ID: 7, UID: "p", Name: "work"}
	m.Collection = model.Collection{View: "project", ProjectUID: "p", Title: "work"}
	m, _ = model.Update(m, model.AgentsPruned{Agents: leads})
	m, _ = model.Update(m, model.AgentStatesMsg{})
	return m
}

func crunchRun(state model.CrunchState, issues ...model.CrunchIssue) model.CrunchRun {
	return model.CrunchRun{IssueUID: "r", IssueRef: "work#r", ProjectID: 7, Project: "work", State: state, LeadBlock: "30", Issues: issues}
}

// openRun is the card open on run, whose lead is in block 30 and alive.
func openRun(t *testing.T, run model.CrunchRun) model.Model {
	t.Helper()
	m := crunchPane(t, entry("r", "30", 0))
	m.CrunchRuns = []model.CrunchRun{run}
	m, _ = press(m, "shift+z")
	return m
}

func typeInto(m model.Model, field model.Field, text string) model.Model {
	m, _ = model.Update(m, model.FocusFieldMsg{Field: field})
	for _, r := range text {
		m, _ = model.Update(m, model.KeyMsg{Chord: string(r), Text: string(r)})
	}
	return m
}

func TestShiftZOpensTheCrunchCardForTheProjectShownAtItsDefaults(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	want := model.CrunchValues{Priority: model.CrunchDefaultFloor}
	if m.TopCard() != model.CardCrunch || m.CurrentMode() != model.ModeCrunch || m.Crunch.ProjectID != 7 || m.Crunch.Values != want {
		t.Fatalf("card %v, mode %s, state %+v", m.TopCard(), m.CurrentMode(), m.Crunch)
	}
}

// threeProjects is a Pane with no folder's Project, on collection, with a run in play.
func threeProjects(t *testing.T, collection model.Collection) model.Model {
	t.Helper()
	m := crunchPane(t)
	m.Bound = false
	for i, name := range []string{"work", "play", "Art"} {
		m.Snapshot.Catalog = append(m.Snapshot.Catalog, model.CatalogProject{Project: model.Project{ID: int64(7 + i), UID: "p" + name, Name: name}})
	}
	m.Snapshot.Catalog = append(m.Snapshot.Catalog, model.CatalogProject{Project: model.Project{ID: 20, UID: "pold", Name: "old", Archived: true}})
	run := crunchRun(model.CrunchRunning)
	run.ProjectID, run.Project = 8, "play"
	m.CrunchRuns, m.Collection = []model.CrunchRun{run}, collection
	return m
}

func TestTheCardOpensWithNoProjectShownAndStartsNoneUntilOneIsChosen(t *testing.T) {
	m, cmds := press(threeProjects(t, model.InboxCollection()), "shift+z")
	set, _ := m.CardChoices(model.CardCrunch, model.CrunchCardProject)
	if want := []string{"Choose a Project", "Art", "work"}; m.TopCard() != model.CardCrunch || m.Crunch.Field != model.CrunchCardProject || !slices.Equal(set.Labels, want) || set.Chosen != 0 {
		t.Fatalf("card %v on %q, choices %+v, want %q", m.TopCard(), m.Crunch.Field, set, want)
	}
	if _, asked := agentCmd[model.LoadFieldLabels](cmds); asked {
		t.Error("labels were read with no Project")
	}
	for _, chord := range []string{"ctrl+t", "ctrl+r"} {
		after, cmds := press(m, chord)
		_, started := agentCmd[model.StartCrunch](cmds)
		_, previewed := agentCmd[model.PreviewCrunch](cmds)
		if started || previewed || !after.Crunch.Open || !strings.Contains(after.Notice, "hoose a Project first") {
			t.Errorf("%s with no Project: started %v, previewed %v, notice %q", chord, started, previewed, after.Notice)
		}
	}
}

func TestChoosingAProjectOnTheCardBringsItsLabelsAndDropsThePreview(t *testing.T) {
	m, _ := press(threeProjects(t, model.ProjectCollection("pwork", "work")), "shift+z")
	m, _ = model.Update(m, model.FieldLabelsLoaded{UID: "crunch-labels/0/7", Labels: []string{"bug"}})
	m, asked := press(m, "ctrl+r")
	ask, _ := agentCmd[model.PreviewCrunch](asked)
	m, cmds := model.Update(m, model.ChooseMsg{Field: model.CrunchCardProject, Index: 0})
	read, ok := agentCmd[model.LoadFieldLabels](cmds)
	if m.Crunch.Project != "Art" || m.Crunch.ProjectID != 9 || m.Crunch.Labels != nil || m.Crunch.Previewing || !ok || read.ProjectID != 9 {
		t.Fatalf("card %+v, labels read %+v (%v)", m.Crunch, read, ok)
	}
	late, _ := model.Update(m, model.CrunchPreviewed{ProjectID: 7, Flags: ask.Flags})
	late, _ = model.Update(late, model.FieldLabelsLoaded{UID: "crunch-labels/0/7", Labels: []string{"bug"}})
	if late.Crunch.Preview != nil || late.Crunch.Labels != nil {
		t.Errorf("the other Project's answers were taken: %+v", late.Crunch)
	}
	_, cmds = press(m, "ctrl+t")
	if start, ok := agentCmd[model.StartCrunch](cmds); !ok || start.ProjectID != 9 || start.ProjectName != "Art" || start.Workspace != "" {
		t.Errorf("start %+v (%v)", start, ok)
	}
}

func TestANewRunIsOfferedBesideARunThatIsOn(t *testing.T) {
	m := threeProjects(t, model.ProjectCollection("pplay", "play"))
	m, _ = press(m, "7")
	shown, _ := press(m, "shift+z")
	if _, on := shown.CrunchRunShown(); !on {
		t.Error("shift+z does not show the Project's run")
	}
	fresh, _ := press(m, "n")
	if _, on := fresh.CrunchRunShown(); on || fresh.TopCard() != model.CardCrunch || fresh.Crunch.ProjectID != 0 {
		t.Errorf("n: card %v, %+v", fresh.TopCard(), fresh.Crunch)
	}
}

func TestTheMenuOffersCrunchWithAndWithoutAProjectShown(t *testing.T) {
	m := crunchPane(t)
	m.Collections = []model.Collection{model.InboxCollection(), m.Collection}
	has := func(m model.Model) bool {
		return slices.ContainsFunc(m.PickerEntries(), func(e model.PickerEntry) bool { return e.Kind == model.EntryCrunch })
	}
	if !has(m) {
		t.Fatal("no Crunch row in the Menu of a Project")
	}
	m, _ = model.Update(m, model.ActionMsg{Action: model.OpenPicker})
	if opened, _ := model.Update(m, model.PickerSelected{Key: "crunch"}); opened.TopCard() != model.CardCrunch {
		t.Errorf("picking the row opened %v", opened.TopCard())
	}
	m.Collection = model.InboxCollection()
	if !has(m) {
		t.Error("no Crunch row in the Menu of the Inbox")
	}
}

func TestEachPlacementStartsARunWithTheFormsFlags(t *testing.T) {
	for chord, placement := range map[string]model.AgentPlacement{"ctrl+s": model.AgentSplit, "ctrl+t": model.AgentTab, "ctrl+g": model.AgentBackground} {
		m, _ := press(crunchPane(t), "shift+z")
		after, cmds := press(m, chord)
		start, ok := agentCmd[model.StartCrunch](cmds)
		if !ok || start.Placement != placement || start.ProjectID != 7 || start.ProjectName != "work" || start.Resume || start.Flags != (model.CrunchFlags{}) {
			t.Fatalf("%s: start %+v (%v)", chord, start, ok)
		}
		if after.TopCard() == model.CardCrunch {
			t.Errorf("%s: the card stayed open", chord)
		}
	}
	m, _ := press(crunchPane(t), "shift+z")
	m = typeInto(m, model.CrunchCardLabel, "ui")
	m, _ = model.Update(m, model.ChooseMsg{Field: model.CrunchCardPriority, Index: 1})
	m = typeInto(typeInto(m, model.CrunchCardLimit, "5"), model.CrunchCardParallel, "2")
	m, _ = model.Update(m, model.SwitchMsg{Field: model.CrunchCardVerify, On: true})
	_, cmds := press(m, "ctrl+t")
	start, _ := agentCmd[model.StartCrunch](cmds)
	one := 1
	if want := (model.CrunchFlags{Label: "ui", Priority: &one, Limit: 5, Parallel: 2, Verify: true}); !reflect.DeepEqual(start.Flags, want) {
		t.Errorf("flags %+v, want %+v", start.Flags, want)
	}
}

func TestTheCardsPullRequestMergeAndAgentChoicesReachTheStart(t *testing.T) {
	for field, want := range map[model.Field]model.CrunchFlags{
		model.CrunchCardPR: {PR: true}, model.CrunchCardMerge: {PR: true, Merge: true}, model.CrunchCardFull: {FullAgents: true},
	} {
		m, _ := press(crunchPane(t), "shift+z")
		m, _ = model.Update(m, model.SwitchMsg{Field: field, On: true})
		_, cmds := press(m, "ctrl+t")
		start, _ := agentCmd[model.StartCrunch](cmds)
		start.Flags.Priority = nil
		if !reflect.DeepEqual(start.Flags, want) {
			t.Errorf("%s: flags %+v, want %+v", field, start.Flags, want)
		}
	}
}

func TestEveryPriorityTurnsThePriorityFieldOff(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m, _ = model.Update(m, model.ChooseMsg{Field: model.CrunchCardPriority, Index: 0})
	m, _ = model.Update(m, model.SwitchMsg{Field: model.CrunchCardAll, On: true})
	m, _ = model.Update(m, model.FocusFieldMsg{Field: model.CrunchCardLabel})
	m, _ = press(m, "tab")
	if m.Crunch.Field != model.CrunchCardAll {
		t.Errorf("tab from the label reached %s", m.Crunch.Field)
	}
	_, cmds := press(m, "ctrl+t")
	if start, _ := agentCmd[model.StartCrunch](cmds); !start.Flags.All || start.Flags.Priority != nil {
		t.Errorf("flags %+v", start.Flags)
	}
}

func TestAFieldThatDoesNotReadIsNamedAndNothingIsSent(t *testing.T) {
	for _, field := range []model.Field{model.CrunchCardLimit, model.CrunchCardParallel} {
		for _, bad := range []string{"0", "x", "-1"} {
			m, _ := press(crunchPane(t), "shift+z")
			m = typeInto(m, field, bad)
			for _, chord := range []string{"ctrl+s", "ctrl+r"} {
				after, cmds := press(m, chord)
				if len(cmds) != 0 || after.Crunch.BadField != field || after.Crunch.Err == nil || after.Crunch.Field != field {
					t.Errorf("%s %q %s: cmds %#v, bad field %q, err %v", field, bad, chord, cmds, after.Crunch.BadField, after.Crunch.Err)
				}
			}
		}
	}
}

func TestSplitIsRefusedWithoutAPaneBlock(t *testing.T) {
	m := crunchPane(t)
	m.PaneBlock = ""
	m, _ = press(m, "shift+z")
	if got := m.CrunchUnavailable(model.CrunchCardSplit); got != model.CrunchNoSplitReason {
		t.Errorf("split says %q", got)
	}
	after, cmds := press(m, "ctrl+s")
	if len(cmds) != 0 || after.TopCard() != model.CardCrunch || after.Notice == "" {
		t.Errorf("cmds %#v, card %v, notice %q", cmds, after.TopCard(), after.Notice)
	}
}

func TestAPreviewIsAskedShownAndDroppedWhenAFieldChanges(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m, cmds := press(m, "ctrl+r")
	ask, ok := agentCmd[model.PreviewCrunch](cmds)
	if !ok || ask.ProjectID != 7 || !m.Crunch.Previewing {
		t.Fatalf("ask %+v (%v), previewing %v", ask, ok, m.Crunch.Previewing)
	}
	plan := model.CrunchPlan{
		Prepare:    []model.CrunchCandidate{{UID: "x", Ref: "work#x", Title: "first\x1b[31m\nline"}, {UID: "y", Ref: "work#y", Title: "second", BlockedBy: []string{"x"}}},
		Waiting:    []model.CrunchLeft{{UID: "w", Ref: "work#w", Why: "waits for work#z"}},
		LeftOut:    []model.CrunchLeft{{UID: "o", Ref: "work#o", Why: "owned by sam"}},
		BelowFloor: 2,
	}
	answer := model.CrunchPreviewed{ProjectID: 7, Flags: ask.Flags, Plan: plan}
	stale := answer
	stale.ProjectID = 8
	if after, _ := model.Update(m, stale); after.Crunch.Preview != nil {
		t.Error("an answer for another Project was taken")
	}
	m, _ = model.Update(m, answer)
	var rows []string
	for _, r := range m.CrunchRows() {
		rows = append(rows, strings.Join(strings.Fields(r.Ref+" "+r.Title+" "+r.Detail), " "))
	}
	want := []string{"Would be worked (2)", "#x first [31m line", "#y second after #x", "Waiting (1)", "#w waits for work#z", "Left out (1)", "#o owned by sam"}
	if !slices.Equal(rows, want) {
		t.Errorf("rows %q, want %q", rows, want)
	}
	if got := m.CrunchBelowFloor(); got != "2 Issues below P3 left out." {
		t.Errorf("below the floor %q", got)
	}
	changed, _ := model.Update(m, model.SwitchMsg{Field: model.CrunchCardVerify, On: true})
	if changed.Crunch.Preview != nil || len(changed.CrunchRows()) != 0 {
		t.Error("the preview outlived a changed field")
	}
	if typed := typeInto(m, model.CrunchCardLabel, "a"); typed.Crunch.Preview != nil {
		t.Error("the preview outlived typing")
	}
}

func TestAPreviewThatFailsSaysSoOnTheCard(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m, cmds := press(m, "ctrl+r")
	ask, _ := agentCmd[model.PreviewCrunch](cmds)
	m, _ = model.Update(m, model.CrunchPreviewed{ProjectID: 7, Flags: ask.Flags, Err: errors.New("no daemon")})
	if m.Crunch.Previewing || m.Crunch.Err == nil || !strings.Contains(m.Crunch.Err.Error(), "no daemon") {
		t.Errorf("previewing %v, err %v", m.Crunch.Previewing, m.Crunch.Err)
	}
}

func TestAStartThatFindsAnotherRunNamesItAndShowsIt(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m, _ = press(m, "ctrl+t")
	other := crunchRun(model.CrunchRunning)
	m, _ = model.Update(m, model.CrunchStarted{Run: other, Existing: &other, Runs: []model.CrunchRun{other}})
	if !strings.Contains(m.Notice, "#r") || len(m.CrunchRuns) != 1 {
		t.Errorf("notice %q, runs %v", m.Notice, m.CrunchRuns)
	}
	m, _ = press(m, "shift+z")
	if m.CurrentMode() != model.ModeCrunchRun {
		t.Errorf("mode %s, want the run's", m.CurrentMode())
	}
}

func TestPauseAndContinueWithALiveLead(t *testing.T) {
	m := openRun(t, crunchRun(model.CrunchRunning))
	m, cmds := press(m, "p")
	if set, ok := agentCmd[model.SetCrunchState](cmds); !ok || set.Stop || set.IssueUID != "r" || !m.Crunch.Saving {
		t.Fatalf("set %+v (%v), saving %v", set, ok, m.Crunch.Saving)
	}
	paused := crunchRun(model.CrunchPaused)
	paused.Pause = model.CrunchPauseAsked
	m, _ = model.Update(m, model.CrunchStateSet{IssueRef: "work#r", Runs: []model.CrunchRun{paused}})
	if m.TopCard() != model.CardCrunch || m.Crunch.Saving || model.CrunchStateText(m.CrunchRuns[0]) != "Paused: you paused it." {
		t.Fatalf("card %v, state %+v", m.TopCard(), m.Crunch)
	}
	if _, cmds := press(m, "s"); len(cmds) != 0 {
		t.Errorf("a place was offered with the lead there: %#v", cmds)
	}
	_, cmds = press(m, "p")
	if start, ok := agentCmd[model.StartCrunch](cmds); !ok || !start.Resume {
		t.Errorf("continue sent %+v (%v)", start, ok)
	}
}

func TestContinueOffersThreePlacesWhenTheLeadIsGone(t *testing.T) {
	paused := crunchRun(model.CrunchPaused)
	paused.Pause, paused.LeadBlock = model.CrunchPauseLeadGone, ""
	paused.Flags.Limit = 3
	for chord, placement := range map[string]model.AgentPlacement{"s": model.AgentSplit, "t": model.AgentTab, "g": model.AgentBackground} {
		m := openRun(t, paused)
		if reason := m.CrunchUnavailable(model.CrunchCardPause); reason == "" {
			t.Fatal("plain Continue is on offer with no lead")
		}
		if reason := m.CrunchUnavailable(model.CrunchCardGo); reason != model.CrunchLeadGoneReason {
			t.Fatalf("go to the lead says %q", reason)
		}
		_, cmds := press(m, chord)
		start, ok := agentCmd[model.StartCrunch](cmds)
		if !ok || !start.Resume || start.Placement != placement || start.Flags.Limit != 3 {
			t.Errorf("%s: %+v (%v)", chord, start, ok)
		}
	}
}

func TestStopAsksOnlyWhileIssuesAreBeingWorked(t *testing.T) {
	idle := openRun(t, crunchRun(model.CrunchRunning, model.CrunchIssue{UID: "x", Ref: "work#x", Stage: model.CrunchClosed}))
	_, cmds := press(idle, "x")
	if set, ok := agentCmd[model.SetCrunchState](cmds); !ok || !set.Stop {
		t.Fatalf("stop with nothing worked sent %#v", cmds)
	}
	busy := openRun(t, crunchRun(model.CrunchRunning, model.CrunchIssue{UID: "x", Ref: "work#x", Stage: model.CrunchWorking}))
	asked, cmds := press(busy, "x")
	if len(cmds) != 0 || asked.CurrentMode() != model.ModeCrunchStop {
		t.Fatalf("mode %s, cmds %#v", asked.CurrentMode(), cmds)
	}
	if kept, cmds := press(asked, "n"); len(cmds) != 0 || kept.CurrentMode() != model.ModeCrunchRun {
		t.Errorf("n: mode %s, cmds %#v", kept.CurrentMode(), cmds)
	}
	_, cmds = press(asked, "y")
	if set, ok := agentCmd[model.SetCrunchState](cmds); !ok || !set.Stop {
		t.Errorf("y sent %#v", cmds)
	}
}

func TestEnterGoesToTheLead(t *testing.T) {
	m := openRun(t, crunchRun(model.CrunchRunning))
	after, cmds := press(m, "enter")
	if focus, ok := agentCmd[model.FocusAgent](cmds); !ok || focus.Block != "30" || after.TopCard() == model.CardCrunch {
		t.Errorf("cmds %#v", cmds)
	}
}

func TestTheRunsIssuesAreListedByWhereTheyStand(t *testing.T) {
	run := crunchRun(model.CrunchRunning,
		model.CrunchIssue{UID: "a", Ref: "work#a", Title: "A", Stage: model.CrunchWorking, Agent: "Crunch-a"},
		model.CrunchIssue{UID: "b", Ref: "work#b", Title: "B", Stage: model.CrunchPrepared, HeldFor: []string{"q1"}},
		model.CrunchIssue{UID: "c", Ref: "work#c", Title: "C", Stage: model.CrunchClosed},
		model.CrunchIssue{UID: "d", Ref: "work#d", Title: "D", Stage: model.CrunchHanded, Finished: true, Branch: "dana/d"},
		model.CrunchIssue{UID: "e", Ref: "work#e", Title: "E", Stage: model.CrunchSkipped, Reason: "tests failed"},
	)
	run.Questions = []model.CrunchQuestion{{ID: "q1", IssueRef: "work#b", Text: "Which\ttable?", State: model.CrunchWaiting}, {ID: "q0", IssueRef: "work#c", Text: "old", State: model.CrunchAnswered}}
	var rows []string
	for _, r := range openRun(t, run).CrunchRows() {
		rows = append(rows, strings.Join(strings.Fields(r.Ref+" "+r.Title+" "+r.Detail), " "))
	}
	want := []string{"Open questions (1)", "#b Which table?", "Being worked (1)", "#a A Crunch-a", "Waiting (1)", "#b B waits for the answer to a question",
		"Closed (1)", "#c C", "Handed over (1)", "#d D finished, waits for a merge of dana/d", "Skipped (1)", "#e E tests failed"}
	if !slices.Equal(rows, want) {
		t.Errorf("rows %q, want %q", rows, want)
	}
}

func TestAReadOnlyPaneOffersOnlyThePreview(t *testing.T) {
	m, _ := press(readOnly(crunchPane(t)), "shift+z")
	for _, chord := range []string{"ctrl+s", "ctrl+t", "ctrl+g"} {
		after, cmds := press(m, chord)
		if len(cmds) != 0 || after.Notice != model.ReadOnlyRefusal {
			t.Errorf("%s: cmds %#v, notice %q", chord, cmds, after.Notice)
		}
	}
	_, cmds := press(m, "ctrl+r")
	if _, ok := agentCmd[model.PreviewCrunch](cmds); !ok {
		t.Errorf("preview refused: %#v", cmds)
	}
	run := readOnly(openRun(t, crunchRun(model.CrunchRunning)))
	for _, chord := range []string{"p", "x", "enter"} {
		if _, cmds := press(run, chord); len(cmds) != 0 {
			t.Errorf("%s sent %#v", chord, cmds)
		}
	}
}

func TestThePaneDrivesRunsOneAtATimeAndOnARelayOnlyWithARun(t *testing.T) {
	m := crunchPane(t)
	m, cmds := model.Update(m, model.AgentStatesMsg{})
	if _, driven := agentCmd[model.DriveCrunch](cmds); driven {
		t.Fatal("a relay drove with no run recorded")
	}
	m.CrunchRuns = []model.CrunchRun{crunchRun(model.CrunchRunning)}
	m, cmds = model.Update(m, model.AgentStatesMsg{})
	if drive, driven := agentCmd[model.DriveCrunch](cmds); !driven || drive.Actor != "dana" {
		t.Fatalf("relay cmds %#v", cmds)
	}
	m, cmds = model.Update(m, model.AgentStatesMsg{})
	if _, driven := agentCmd[model.DriveCrunch](cmds); driven {
		t.Fatal("a second drive went out while one was in flight")
	}
	_, cmds = model.Update(m, model.CrunchDriven{Runs: m.CrunchRuns})
	if _, driven := agentCmd[model.DriveCrunch](cmds); !driven {
		t.Errorf("the owed drive was not sent: %#v", cmds)
	}
}

func TestARunThatPausedOrEndedWhileTheCardIsClosedIsNoticed(t *testing.T) {
	driving := func() model.Model {
		m := crunchPane(t)
		m.CrunchRuns = []model.CrunchRun{crunchRun(model.CrunchRunning)}
		m, _ = model.Update(m, model.AgentStatesMsg{})
		return m
	}
	paused := crunchRun(model.CrunchPaused)
	paused.Pause = model.CrunchPauseQuota
	for name, tt := range map[string]struct {
		answer model.CrunchDriven
		want   string
	}{
		"the drive's line": {model.CrunchDriven{Runs: []model.CrunchRun{paused}, Lines: []string{"Crunch on work paused."}}, "Crunch on work paused."},
		"paused elsewhere": {model.CrunchDriven{Runs: []model.CrunchRun{paused}}, "quota"},
		"ended elsewhere":  {model.CrunchDriven{}, "ended"},
		"a failure":        {model.CrunchDriven{Failures: []string{"Cannot end the run."}}, "Cannot end the run."},
	} {
		if m, _ := model.Update(driving(), tt.answer); !strings.Contains(m.Notice, tt.want) {
			t.Errorf("%s: notice %q, want %q", name, m.Notice, tt.want)
		}
	}

	silent := crunchRun(model.CrunchPaused)
	silent.Pause = model.CrunchPauseLeadSilent
	m := driving()
	m.CrunchRuns = []model.CrunchRun{silent}
	m, _ = model.Update(m, model.CrunchDriven{Runs: []model.CrunchRun{paused}})
	if want := "The Crunch run on work paused: the model provider's quota is used up."; m.Notice != want {
		t.Errorf("another reason: notice %q, want %q", m.Notice, want)
	}
}

func TestAnswersAfterADaemonSwitchChangeNothing(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m, _ = press(m, "ctrl+t")
	m.CrunchRuns = []model.CrunchRun{crunchRun(model.CrunchRunning)}
	m, _ = model.Update(m, model.AgentStatesMsg{})
	m, ask := switchDaemon(t, m)
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other", UID: "uidB"}})
	notice, runs := m.Notice, len(m.CrunchRuns)
	for _, answer := range []model.Msg{
		model.CrunchStateSet{IssueRef: "work#r", Runs: []model.CrunchRun{crunchRun(model.CrunchPaused)}},
		model.CrunchDriven{Lines: []string{"late"}},
		model.CrunchPreviewed{ProjectID: 7},
	} {
		after, cmds := model.Update(m, answer)
		if after.Notice != notice || len(after.CrunchRuns) != runs || after.Crunch.Open || len(cmds) != 0 {
			t.Errorf("%T: notice %q, runs %d, cmds %#v", answer, after.Notice, len(after.CrunchRuns), cmds)
		}
	}
}

func TestAStartAnswerReachesAPaneThatDoesNotKnowItsDaemonsUID(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m, _ = press(m, "ctrl+t")
	run := crunchRun(model.CrunchRunning)
	run.DaemonUID = "daemon-1"
	m, _ = model.Update(m, model.CrunchStarted{Run: run, Runs: []model.CrunchRun{run}})
	if len(m.CrunchRuns) != 1 || !strings.Contains(m.Notice, "Started Crunch") {
		t.Errorf("notice %q, runs %v", m.Notice, m.CrunchRuns)
	}
}

func TestTheCardNamesTheClosesThatWaitToBeAccepted(t *testing.T) {
	run := crunchRun(model.CrunchRunning)
	run.Issues = append(run.Issues, model.CrunchIssue{UID: "c", Ref: "work#c", Title: "C", Stage: model.CrunchClosed, Owed: model.CrunchOwesAccept})
	var rows []string
	for _, r := range openRun(t, run).CrunchRows() {
		rows = append(rows, strings.TrimSpace(r.Ref+" "+r.Title+" "+r.Detail))
	}
	if want := []string{"To be accepted (1)", "#c C closed, waits for the lead's `finish`"}; !slices.Equal(rows, want) {
		t.Errorf("rows %q", rows)
	}
}

func TestAStartWithNothingToWorkOnOpensTheCardAgainAtTheLabel(t *testing.T) {
	for name, focus := range map[string]model.Column{"list": model.ColumnList, "detail": model.ColumnDetail} {
		t.Run(name, func(t *testing.T) { startsWithNothing(t, focus) })
	}
}

func TestARefusedStartOpensTheCardAgainOverTheCollectionsColumn(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m = typeInto(m, model.CrunchCardLabel, "crunch-trail")
	m, _ = press(m, "ctrl+t")
	m.Focus = model.ColumnCollections
	m, _ = model.Update(m, model.CrunchStarted{Err: &model.CrunchNoWorkError{Why: "nothing", Unlabelled: true}})
	if m.CurrentMode() != model.ModeCrunch || m.Crunch.Values.Label != "crunch-trail" {
		t.Errorf("mode %s, form %+v, notice %q", m.CurrentMode(), m.Crunch, m.Notice)
	}
}

// onDaemonB switches the Pane to a daemon that does not tell its uid, and shows its Project work.
func onDaemonB(t *testing.T, m model.Model) model.Model {
	t.Helper()
	m, ask := switchDaemon(t, m)
	m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other"}})
	m.Bound, m.Project = true, model.Project{ID: 7, UID: "p", Name: "work"}
	m.Collection = model.Collection{View: "project", ProjectUID: "p", Title: "work"}
	m, _ = model.Update(m, model.AgentStatesMsg{})
	// The records of the daemon left would show its run on the card here, since neither daemon's uid is known.
	m.CrunchRuns = nil
	return m
}

func TestALateStartAnswerOfTheDaemonLeftIsNotTakenForTheNewStarts(t *testing.T) {
	a := crunchRun(model.CrunchRunning)
	a.IssueRef = "work#a"
	b := crunchRun(model.CrunchRunning)
	b.IssueRef = "work#b"
	for _, late := range []struct {
		name   string
		resume bool
		answer model.CrunchStarted
		notice string
	}{
		{"start failed", false, model.CrunchStarted{Err: errors.New("boom")}, "Starting a Crunch run on work (boom) failed on the old daemon."},
		{"start landed", false, model.CrunchStarted{Run: a, Runs: []model.CrunchRun{a}}, ""},
		{"start met a run", false, model.CrunchStarted{Existing: &a, Runs: []model.CrunchRun{a}}, "Starting a Crunch run on work was not done on the old daemon: it had changed."},
		{"resume failed", true, model.CrunchStarted{Err: errors.New("boom")}, "Continuing the Crunch run on work (boom) failed on the old daemon."},
		{"resume landed", true, model.CrunchStarted{Run: a, Resumed: true, Runs: []model.CrunchRun{a}}, ""},
	} {
		t.Run(late.name, func(t *testing.T) {
			var m model.Model
			var cmds []model.Cmd
			if late.resume {
				m, cmds = press(openRun(t, crunchRun(model.CrunchPaused)), "p")
			} else {
				m, _ = press(crunchPane(t), "shift+z")
				m, cmds = press(m, "ctrl+t")
			}
			first, ok := agentCmd[model.StartCrunch](cmds)
			if !ok || first.Resume != late.resume {
				t.Fatalf("cmds %#v", cmds)
			}
			m = onDaemonB(t, m)
			m, _ = press(m, "shift+z")
			m, cmds = press(m, "ctrl+t")
			second, ok := agentCmd[model.StartCrunch](cmds)
			if !ok {
				t.Fatalf("no start on the new daemon: %#v", cmds)
			}

			answer := late.answer
			answer.Connection = first.Connection
			before := m.Notice
			m, cmds = model.Update(m, answer)
			want := before
			if late.notice != "" {
				want = late.notice
			}
			if !strings.HasSuffix(m.Notice, want) || len(m.CrunchRuns) != 0 || len(cmds) != 0 {
				t.Errorf("after A's answer: notice %q, want %q; runs %v, cmds %#v", m.Notice, want, m.CrunchRuns, cmds)
			}

			m, _ = model.Update(m, model.CrunchStarted{Connection: second.Connection, Run: b, Runs: []model.CrunchRun{b}})
			if len(m.CrunchRuns) != 1 || m.CrunchRuns[0].IssueRef != "work#b" || !strings.Contains(m.Notice, "Started Crunch") {
				t.Errorf("B's answer: notice %q, runs %v", m.Notice, m.CrunchRuns)
			}
		})
	}
}

func startsWithNothing(t *testing.T, focus model.Column) {
	m := crunchPane(t)
	m.Focus = focus
	m, _ = press(m, "shift+z")
	m = typeInto(m, model.CrunchCardLabel, "crunch-trail")
	m, _ = model.Update(m, model.SwitchMsg{Field: model.CrunchCardVerify, On: true})
	// The preview is still out when the start goes, and its answer finds no card.
	m, _ = press(m, "ctrl+r")
	m, _ = press(m, "ctrl+t")
	none := model.CrunchStarted{Err: &model.CrunchNoWorkError{Why: `no open Issue has the label "crunch-trail"`, Unlabelled: true}}
	// Looking at the other column meanwhile is not going on to something else.
	m.Focus = model.ColumnList + model.ColumnDetail - focus
	again, _ := model.Update(m, none)
	form := again.Crunch
	if again.CurrentMode() != model.ModeCrunch || form.Values.Label != "crunch-trail" || !form.Values.Verify || form.Field != model.CrunchCardLabel || form.BadField != model.CrunchCardLabel {
		t.Fatalf("mode %s, form %+v", again.CurrentMode(), form)
	}
	if want := `no open Issue has the label "crunch-trail"`; form.Err == nil || !strings.Contains(form.Err.Error(), want) || !strings.Contains(again.Notice, want) {
		t.Errorf("error %v, notice %q", form.Err, again.Notice)
	}
	if _, cmds := press(again, "ctrl+t"); len(cmds) == 0 {
		t.Error("the card cannot start again")
	}
	if _, cmds := press(again, "ctrl+r"); len(cmds) == 0 {
		t.Error("the card cannot preview again")
	}

	// Nor does it open over another Project opened from Collections meanwhile.
	elsewhere := m
	elsewhere.Focus = model.ColumnCollections
	elsewhere.Project = model.Project{ID: 8, UID: "q", Name: "other"}
	elsewhere.Collection = model.Collection{View: "project", ProjectUID: "q", Title: "other"}
	moved, _ := model.Update(elsewhere, none)
	if moved.Crunch.Open || !strings.Contains(moved.Notice, "crunch-trail") {
		t.Errorf("over another Project: form %+v, notice %q", moved.Crunch, moved.Notice)
	}

	// A person who went on to something else keeps it.
	busy, _ := press(m, "n")
	if busy.CurrentMode() == m.CurrentMode() {
		t.Fatal("no other card opened")
	}
	after, _ := model.Update(busy, none)
	if after.Crunch.Open || after.CurrentMode() != busy.CurrentMode() || !strings.Contains(after.Notice, "crunch-trail") {
		t.Errorf("mode %s, notice %q", after.CurrentMode(), after.Notice)
	}
}

func TestAPreviewWithNothingToWorkOnSaysWhy(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m = typeInto(m, model.CrunchCardLabel, "crunch-trail")
	m, cmds := press(m, "ctrl+r")
	ask, _ := agentCmd[model.PreviewCrunch](cmds)
	m, _ = model.Update(m, model.CrunchPreviewed{ProjectID: 7, Flags: ask.Flags, Plan: model.CrunchPlan{Unlabelled: true,
		Close: []model.CrunchCandidate{{UID: "m", Ref: "work#m", Title: "merged"}}}})
	if rows := m.CrunchRows(); len(rows) != 0 {
		t.Errorf("the preview lists %v, which the start would not close", rows)
	}
	if got := m.CrunchNothing(); got != `Nothing to work on: no open Issue has the label "crunch-trail".` {
		t.Errorf("preview says %q", got)
	}
}

// A pause or stop asked of the daemon left must not answer the one that is out on the new daemon.
func TestALateStateAnswerOfTheDaemonLeftIsNotTakenForTheNewOnes(t *testing.T) {
	a := crunchRun(model.CrunchRunning)
	a.IssueRef = "work#a"
	m, cmds := press(openRun(t, a), "p")
	first, ok := agentCmd[model.SetCrunchState](cmds)
	if !ok {
		t.Fatalf("cmds %#v", cmds)
	}
	m, _ = press(m, "escape")
	m = onDaemonB(t, m)
	b := crunchRun(model.CrunchRunning)
	b.IssueRef = "work#b"
	m, _ = model.Update(m, model.AgentsPruned{Agents: []model.AgentEntry{entry("r", "30", 0)}})
	m.CrunchRuns = []model.CrunchRun{b}
	m, _ = press(m, "shift+z")
	m, cmds = press(m, "p")
	second, ok := agentCmd[model.SetCrunchState](cmds)
	if !ok {
		t.Fatalf("no pause on the new daemon: %#v, notice %q", cmds, m.Notice)
	}

	m, _ = model.Update(m, model.CrunchStateSet{Connection: first.Connection, IssueRef: a.IssueRef, Runs: []model.CrunchRun{a}})
	if len(m.CrunchRuns) != 1 || m.CrunchRuns[0].IssueRef != "work#b" || !m.Crunch.Saving {
		t.Errorf("after A's answer: saving %v, runs %v", m.Crunch.Saving, m.CrunchRuns)
	}
	m, _ = model.Update(m, model.CrunchStateSet{Connection: second.Connection, IssueRef: b.IssueRef, Runs: []model.CrunchRun{b}})
	if !strings.Contains(m.Notice, "Paused the Crunch run") || m.Crunch.Saving {
		t.Errorf("B's answer: notice %q, saving %v", m.Notice, m.Crunch.Saving)
	}
}

// A Crunch command the Gateway did not send is not a failure, and the switch that follows says it was not sent.
func TestANotSentCrunchCommandIsSaidNotSentAtTheSwitch(t *testing.T) {
	for _, tc := range []struct {
		name, phrase string
		ask          func(*testing.T) (model.Model, model.Msg)
	}{
		{"start", "starting a Crunch run on work", func(t *testing.T) (model.Model, model.Msg) {
			m, _ := press(crunchPane(t), "shift+z")
			m, _ = press(m, "ctrl+t")
			return m, model.CrunchStarted{NotSent: true, Err: errors.New("the connection changed")}
		}},
		{"pause", "pausing the Crunch run", func(t *testing.T) (model.Model, model.Msg) {
			m, _ := press(openRun(t, crunchRun(model.CrunchRunning)), "p")
			return m, model.CrunchStateSet{NotSent: true, Err: errors.New("the connection changed")}
		}},
		{"answer", "the answer to question Q2", func(t *testing.T) (model.Model, model.Msg) {
			m, _ := press(onCrunchPage(t, crunchAsking()), "enter")
			return m, model.CrunchSettled{NotSent: true, QuestionID: "Q2", Err: errors.New("the connection changed")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, answer := tc.ask(t)
			before := m.Notice
			m, cmds := model.Update(m, answer)
			if m.Notice != before || len(cmds) != 0 || m.CrunchPage.Sending || m.Crunch.Saving {
				t.Errorf("notice %q, cmds %#v, sending %v, saving %v", m.Notice, cmds, m.CrunchPage.Sending, m.Crunch.Saving)
			}
			if m.Crunch.Open {
				m, _ = press(m, "escape")
			}
			m, ask := switchDaemon(t, m)
			m, _ = model.Update(m, model.DaemonSwitched{Request: ask.Request, Name: "other", Daemon: model.Daemon{Name: "other"}})
			if !strings.Contains(m.Notice, tc.phrase) || !strings.Contains(m.Notice, "not sent") {
				t.Errorf("switch notice %q", m.Notice)
			}
		})
	}
}

// labelledCard is the card open on a Project with the labels bug, build and crunch-trial, as kata answered the card's own read.
func labelledCard(t *testing.T) model.Model {
	t.Helper()
	m, cmds := press(crunchPane(t), "shift+z")
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadFieldLabels); ok && load.ProjectID == 7 {
			m, _ = model.Update(m, model.FieldLabelsLoaded{UID: load.UID, Labels: []string{"crunch-trial", "build", "bug"}})
			return m
		}
	}
	t.Fatalf("the card reads no labels: %v", cmds)
	return m
}

func TestTheCrunchCardSuggestsTheProjectsLabels(t *testing.T) {
	m := labelledCard(t)
	if labels, _ := m.CrunchLabels(); !slices.Equal(labels, []string{"bug", "build", "crunch-trial"}) {
		t.Fatalf("an empty field suggests %v", labels)
	}
	m = typeInto(m, model.CrunchCardLabel, "B")
	m, _ = press(m, "down")
	m, _ = press(m, "down") // stays on the last
	if labels, picked := m.CrunchLabels(); !slices.Equal(labels, []string{"bug", "build"}) || picked != 1 {
		t.Fatalf("B suggests %v, on %d", labels, picked)
	}
	// The pick is a label, not a place: it stays on build as the list around it changes, and goes with it.
	longer := m
	longer.Crunch.Labels = []string{"blue", "bug", "build"}
	if labels, picked := longer.CrunchLabels(); labels[picked] != "build" {
		t.Errorf("with one label more the pick is %s", labels[picked])
	}
	if other := typeInto(m, model.CrunchCardLabel, "ug"); other.Crunch.Values.Label != "Bug" {
		t.Fatalf("typed %q", other.Crunch.Values.Label)
	} else if labels, picked := other.CrunchLabels(); labels[picked] != "bug" {
		t.Errorf("for Bug the pick is %s", labels[picked])
	}
	on := typeInto(m, model.CrunchCardLabel, "u")
	back, _ := press(on, "backspace")
	for _, m := range []model.Model{on, back} {
		if labels, picked := m.CrunchLabels(); labels[picked] != "build" {
			t.Errorf("for %q the pick is %s", m.Crunch.Values.Label, labels[picked])
		}
	}
	if up, _ := press(m, "up"); up.Crunch.Suggestion != "bug" {
		t.Errorf("up left the pick on %s", up.Crunch.Suggestion)
	}
	m.Crunch.BadField, m.Crunch.Err = model.CrunchCardLabel, errors.New("no open Issue has it")
	m, _ = press(m, "ctrl+space")
	if m.Crunch.Values.Label != "build" || m.Crunch.Err != nil || m.Crunch.BadField != "" {
		t.Fatalf("completed to %q", m.Crunch.Values.Label)
	}
	// In another field the keys leave the label alone.
	m = typeInto(m, model.CrunchCardLabel, "x")
	m = typeInto(m, model.CrunchCardLimit, "2")
	m, _ = press(m, "ctrl+space")
	if labels, _ := m.CrunchLabels(); len(labels) != 0 || m.Crunch.Values.Label != "buildx" || m.Crunch.Values.Limit != "2" {
		t.Errorf("suggests %v, values %+v", labels, m.Crunch.Values)
	}
}

func TestLabelsReadForAnotherProjectOrDaemonAreNotSuggested(t *testing.T) {
	for name, change := range map[string]func(*model.Model){
		"Project": func(m *model.Model) { m.Crunch.ProjectID = 8 },
		"daemon":  func(m *model.Model) { m.Connection++ },
	} {
		m, cmds := press(crunchPane(t), "shift+z")
		change(&m)
		for _, cmd := range cmds {
			if load, ok := cmd.(model.LoadFieldLabels); ok {
				m, _ = model.Update(m, model.FieldLabelsLoaded{UID: load.UID, Labels: []string{"bug"}})
			}
		}
		if m.Crunch.Labels != nil {
			t.Errorf("%s: took %v", name, m.Crunch.Labels)
		}
	}
}

// The labels arrive while a start is out and the card closed; the refused start opens it again, which reads them again.
func TestACardOpenedAgainByARefusedStartReadsItsLabels(t *testing.T) {
	m, _ := press(crunchPane(t), "shift+z")
	m = typeInto(m, model.CrunchCardLabel, "crunch-trail")
	m, _ = press(m, "ctrl+g")
	m, cmds := model.Update(m, model.CrunchStarted{Connection: m.Connection, Err: &model.CrunchNoWorkError{Why: "no open Issue has the label", Unlabelled: true}})
	uid := ""
	for _, cmd := range cmds {
		if load, ok := cmd.(model.LoadFieldLabels); ok {
			uid = load.UID
			m, _ = model.Update(m, model.FieldLabelsLoaded{UID: uid, Err: errors.New("down")})
		}
	}
	if !m.Crunch.Open || m.Crunch.LabelsErr == nil {
		t.Fatalf("open %v, labels %v, %v", m.Crunch.Open, m.Crunch.Labels, m.Crunch.LabelsErr)
	}
	// A later read that fails leaves the labels there are.
	known := labelledCard(t)
	known, _ = model.Update(known, model.FieldLabelsLoaded{UID: uid, Err: errors.New("down")})
	if labels, _ := known.CrunchLabels(); len(labels) != 3 || known.Crunch.LabelsErr != nil {
		t.Errorf("after a failed read: %v, %v", labels, known.Crunch.LabelsErr)
	}
	// Labels that could not be read keep no run from starting.
	if _, cmds = press(m, "ctrl+g"); !slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.StartCrunch); return ok }) {
		t.Errorf("no start: %v", cmds)
	}
}

func TestTheArrowsScrollTheCrunchPreviewWhileItIsShown(t *testing.T) {
	m := labelledCard(t)
	m.Crunch.Preview = &model.CrunchPlan{Start: []model.CrunchCandidate{{UID: "a", Ref: "work#a"}, {UID: "b", Ref: "work#b"}}}
	m.Crunch.PreviewOf = m.Crunch.Values
	m, _ = press(m, "down")
	if _, picked := m.CrunchLabels(); m.Crunch.Cursor != 1 || picked != 0 {
		t.Errorf("cursor %d, picked %d", m.Crunch.Cursor, picked)
	}
}

func TestTheProjectFieldNamesTheHeldProjectAlsoWhenItLeftTheCatalog(t *testing.T) {
	m, _ := press(threeProjects(t, model.ProjectCollection("pwork", "work")), "shift+z")
	m.Snapshot.Catalog[0].Project.Archived = true
	if set, _ := m.CardChoices(model.CardCrunch, model.CrunchCardProject); set.Labels[set.Chosen] != "work" {
		t.Errorf("the field shows %q while the card holds work: %q", set.Labels[set.Chosen], set.Labels)
	}
}

func TestShiftZInTheInboxShowsTheRunOfTheFoldersProject(t *testing.T) {
	m := crunchPane(t)
	m.Bound, m.Collection = true, model.InboxCollection()
	m.CrunchRuns = []model.CrunchRun{{IssueUID: "r", ProjectID: m.Project.ID, Project: m.Project.Name, State: model.CrunchRunning}}
	m, _ = press(m, "shift+z")
	if _, on := m.CrunchRunShown(); m.TopCard() != model.CardCrunch || !on {
		t.Errorf("card %v, run shown %v, Project %d", m.TopCard(), on, m.Crunch.ProjectID)
	}
}
