package model_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
)

func reapPane(t *testing.T, runs ...model.Run) model.Model {
	t.Helper()
	m := runsPageInTimeline(t, nil, runs...)
	m.Runs.Timeline = false
	m.Runs.Selected, m.Runs.Loading = "old", false
	m.Daemon.Version = "v0.26.0"
	return m
}

func staleOld() model.Run {
	r := runningStaleRun(true)
	r.UID = "old"
	return r
}

func newerRun() model.Run {
	return model.Run{Run: cronjob.Run{UID: "new", Status: cronjob.RunSucceeded, UpdatedAt: timelineEpoch.Add(time.Hour)}}
}

// loadRunsOf is the Runs read among the commands, if any.
func loadRunsOf(cmds []model.Cmd) (model.LoadRuns, bool) {
	for _, c := range cmds {
		if load, ok := c.(model.LoadRuns); ok {
			return load, true
		}
	}
	return model.LoadRuns{}, false
}

// askReap presses shift+x on the selected run and returns the ReapRun it sent.
func askReap(t *testing.T, m model.Model) (model.Model, model.ReapRun) {
	t.Helper()
	m, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"})
	for _, c := range cmds {
		if r, ok := c.(model.ReapRun); ok {
			return m, r
		}
	}
	t.Fatalf("no ReapRun sent: %#v", cmds)
	return m, model.ReapRun{}
}

func TestAReapedRunStaysSelectedAndShowsUnknownWhileTheNewestPageIsReadAgain(t *testing.T) {
	m := reapPane(t, newerRun(), staleOld())
	after := staleOld()
	after.Status, after.Revision = cronjob.RunUnknown, 5
	m, ask := askReap(t, m)
	m, cmds := model.Update(m, model.RunReaped{Token: ask.Token, Run: &after})
	got := m.SelectedRun()
	if got == nil || got.UID != "old" || got.Status != cronjob.RunUnknown || got.Revision != 5 {
		t.Fatalf("selected run after the reap: %+v", got)
	}
	if !strings.Contains(m.Notice, "Marked the run unknown") {
		t.Errorf("notice %q", m.Notice)
	}
	if !slices.ContainsFunc(cmds, func(c model.Cmd) bool { _, ok := c.(model.LoadWorker); return ok }) {
		t.Fatalf("commands %#v, want the worker asked", cmds)
	}
	read, ok := loadRunsOf(cmds)
	if !ok || !read.Refresh {
		t.Fatalf("commands %#v, want a Runs read that keeps the older pages", cmds)
	}
	// The newest-page read that follows keeps the older page: the reaped run is still listed.
	m, _ = model.Update(m, model.RunsLoaded{Request: read.Request, Refresh: true, Runs: []model.Run{newerRun()}})
	if got := m.SelectedRun(); got == nil || got.Status != cronjob.RunUnknown {
		t.Errorf("after the refresh the selected run is %+v", got)
	}
}

func TestAFailedReapReadsTheRunsAgainSoTheNextOneSendsTheCurrentRevision(t *testing.T) {
	m := reapPane(t, newerRun(), staleOld())
	m, ask := askReap(t, m)
	m, cmds := model.Update(m, model.RunReaped{Token: ask.Token, Err: errors.New("revision moved")})
	if !strings.Contains(m.Notice, "revision moved") {
		t.Fatalf("notice %q", m.Notice)
	}
	if read, ok := loadRunsOf(cmds); !ok || !read.Refresh {
		t.Errorf("commands %#v, want the Runs read again", cmds)
	}
}

func TestShiftXOnAnUnknownKataVersionSendsTheReap(t *testing.T) {
	m := reapPane(t, staleOld())
	m.Daemon.Version = ""
	_, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"})
	if len(cmds) != 1 {
		t.Fatalf("commands %#v, want one ReapRun", cmds)
	}
	if _, ok := cmds[0].(model.ReapRun); !ok {
		t.Errorf("command %#v", cmds[0])
	}
}

func TestAReapThatIsOutIsNotSentAgainUntilItIsAnswered(t *testing.T) {
	m := reapPane(t, staleOld())
	m, ask := askReap(t, m)
	m, second := model.Update(m, model.KeyMsg{Chord: "shift+x"})
	if len(second) != 0 {
		t.Fatalf("second press sent %#v, want nothing while the first is out", second)
	}
	m, _ = model.Update(m, model.RunReaped{Token: ask.Token, Err: errors.New("no")})
	if _, again := model.Update(m, model.KeyMsg{Chord: "shift+x"}); len(again) != 1 {
		t.Errorf("after the answer a press sent %#v, want one ReapRun", again)
	}
}

func TestAReapAnsweredDuringAnOlderPageReadLeavesThatReadAloneAndReadsTheNewestPageAfterIt(t *testing.T) {
	m := reapPane(t, newerRun(), staleOld())
	m.Runs.More = "cursor"
	m, older := model.Update(m, model.KeyMsg{Chord: "m"})
	read, ok := loadRunsOf(older)
	if !ok || read.Before != "cursor" {
		t.Fatalf("m asked %#v, want the older page", older)
	}
	after := staleOld()
	after.Status, after.Revision = cronjob.RunUnknown, 5
	m, ask := askReap(t, m)
	m, cmds := model.Update(m, model.RunReaped{Token: ask.Token, Run: &after})
	if _, replaced := loadRunsOf(cmds); replaced {
		t.Fatalf("the reap's answer asked a read that replaces the older page read: %#v", cmds)
	}
	extra := model.Run{Run: cronjob.Run{UID: "older", Status: cronjob.RunSucceeded, UpdatedAt: timelineEpoch.Add(-time.Hour)}}
	m, cmds = model.Update(m, model.RunsLoaded{Request: read.Request, Before: "cursor", Runs: []model.Run{extra}})
	if got := m.SelectedRun(); got == nil || got.UID != "old" || got.Status != cronjob.RunUnknown {
		t.Errorf("selected %+v after the older page landed", got)
	}
	if again, ok := loadRunsOf(cmds); !ok || !again.Refresh {
		t.Errorf("after the older page landed the commands were %#v, want the newest page read again", cmds)
	}
}

func TestShiftXWorksFromTheRunInspectorAndIsOnTheFooterAndHelpSheet(t *testing.T) {
	m := reapPane(t, staleOld())
	m.Focus = model.ColumnDetail
	_, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"})
	if len(cmds) != 1 {
		t.Fatalf("commands %#v, want one ReapRun", cmds)
	}
	if _, ok := cmds[0].(model.ReapRun); !ok {
		t.Errorf("command %#v", cmds[0])
	}
	for _, mode := range []model.Mode{model.ModeRuns, model.ModeRunInspector} {
		b, ok := model.LookupBindingForMode("shift+x", mode)
		if !ok || !b.ShowInFooter || b.Help != "reap" {
			t.Errorf("mode %v: binding %+v", mode, b)
		}
	}
	var all strings.Builder
	for _, g := range model.HelpSheet() {
		for _, l := range g.Lines {
			all.WriteString(l.Text + "|" + strings.Join(l.Keys, ",") + "\n")
		}
	}
	if !strings.Contains(all.String(), "Mark a stale run unknown|⇧X") {
		t.Errorf("help sheet lacks the reap line:\n%s", all.String())
	}
}

func TestARunOfThisMachineListsEachStepOnce(t *testing.T) {
	run := model.Run{Run: cronjob.Run{
		UID: "w", Status: cronjob.RunRunning, ExecutorLabel: "box", UpdatedAt: timelineEpoch,
		Steps: []cronjob.RunStep{{Key: "build", Status: "running"}},
	}}
	m := selectedRunPane(t, run)
	m.Worker.Running, m.Worker.Executor = true, "box"
	m.Worker.Detail = &model.LocalRunDetail{LocalRun: model.LocalRun{UID: "w", State: "running"}, Steps: []model.LocalStep{{Index: 1, Kind: "command", State: "running"}}}
	steps := 0
	for _, f := range m.RunFacts(timelineEpoch) {
		if strings.HasPrefix(f.Label, "Step ") {
			steps++
		}
	}
	if steps != 1 {
		t.Errorf("%d step rows, want the worker's alone", steps)
	}
}

func TestTheCloseReasonIsATabRowOnlyWhereTheFiveLabelsFit(t *testing.T) {
	for cols, want := range map[int]model.Control{62: model.ControlTabs, 61: model.ControlSelect} {
		m := model.Model{Cols: cols}
		set, ok := m.CardChoices(model.CardClose, model.CloseReason)
		if !ok || set.Control != want {
			t.Errorf("%d columns: control %v, want %v", cols, set.Control, want)
		}
	}
}

func TestAReapOutForOneRunDoesNotStopAnotherAndAnAnswerClearsOnlyItsOwn(t *testing.T) {
	a, b := staleOld(), staleOld()
	b.UID = "other"
	m := reapPane(t, a, b)
	press := func(m model.Model, uid string) (model.Model, []model.ReapRun) {
		m.Runs.Selected = uid
		m, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"})
		var asks []model.ReapRun
		for _, c := range cmds {
			if r, ok := c.(model.ReapRun); ok {
				asks = append(asks, r)
			}
		}
		return m, asks
	}
	m, askA := press(m, "old")
	m, askB := press(m, "other")
	if len(askA) != 1 || len(askB) != 1 {
		t.Fatalf("A sent %d, B sent %d, want one each", len(askA), len(askB))
	}
	m, again := press(m, "old")
	if len(again) != 0 {
		t.Fatalf("A again sent %d, want none", len(again))
	}
	answered := staleOld()
	answered.Status = cronjob.RunUnknown
	m, _ = model.Update(m, model.RunReaped{Token: askA[0].Token, Run: &answered})
	if _, asks := press(m, "other"); len(asks) != 0 {
		t.Errorf("A's answer cleared B's mark: B sent %d", len(asks))
	}
}

// switchProject is a step after which the Pane is on Project uid (numeric id 7 on any daemon) and back on the Runs Page.
func switchProject(t *testing.T, m model.Model, uid string) model.Model {
	t.Helper()
	m.Project = model.Project{UID: uid, ID: 7, Name: uid}
	m.Collection = model.ProjectCollection(uid, uid)
	m, _ = model.Update(m, model.KeyMsg{Chord: "3"})
	m.Runs.Runs, m.Runs.Selected, m.Runs.Loading, m.Runs.Timeline = []model.Run{staleOld()}, "old", false, false
	return m
}

func TestAReapAnswerAfterAProjectOrDaemonSwitchChangesNothing(t *testing.T) {
	m := reapPane(t, staleOld())
	m, ask := askReap(t, m)
	// Another Project (or another daemon's Project: its numeric id may repeat), then an answer for the reap asked before.
	m = switchProject(t, m, "q")
	m.Notice = ""
	late := staleOld()
	late.Status = cronjob.RunUnknown
	m, cmds := model.Update(m, model.RunReaped{Token: ask.Token, Run: &late})
	if m.Notice != "" || len(cmds) != 0 {
		t.Errorf("notice %q commands %#v, want nothing for a stale answer", m.Notice, cmds)
	}
	if got := m.SelectedRun(); got == nil || got.Status != cronjob.RunRunning {
		t.Errorf("selected run %+v, want it untouched", got)
	}
}

func TestAReapAskedBeforeALeaveAndReturnIsAnsweredForNothingAndTheNewOneStillWorks(t *testing.T) {
	m := reapPane(t, staleOld())
	m, first := askReap(t, m)
	m = switchProject(t, m, "q")
	m = switchProject(t, m, "p")
	m, second := askReap(t, m)
	if second.Token == first.Token {
		t.Fatalf("both reaps carry token %d", first.Token)
	}
	late := staleOld()
	late.Status = cronjob.RunUnknown
	m.Notice = ""
	m, cmds := model.Update(m, model.RunReaped{Token: first.Token, Run: &late})
	if m.Notice != "" || len(cmds) != 0 {
		t.Errorf("the first answer changed things: notice %q commands %#v", m.Notice, cmds)
	}
	if _, cmds := model.Update(m, model.KeyMsg{Chord: "shift+x"}); len(cmds) != 0 {
		t.Errorf("the second reap is out, yet a press sent %#v", cmds)
	}
	m, _ = model.Update(m, model.RunReaped{Token: second.Token, Run: &late})
	if got := m.SelectedRun(); got == nil || got.Status != cronjob.RunUnknown {
		t.Errorf("the second answer left %+v", got)
	}
}
