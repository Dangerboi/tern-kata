package model_test

import (
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func readOnly(m model.Model) model.Model {
	m.ReadOnly = true
	return m
}

// wantNoWrite fails for any command that writes to kata or starts an agent.
func wantNoWrite(t *testing.T, cmds []model.Cmd) {
	t.Helper()
	for _, cmd := range cmds {
		switch cmd.(type) {
		case model.MoveBoardCardCmd, model.CreateIssueCmd, model.SaveDraft, model.HandOffAgent, model.RaiseAgentAttention, model.ClearAgentAttention,
			model.ClearAgentAddress, model.SendAgentMessage, model.DriveTeams, model.StartAgent, model.StartTeam, model.StartCrunch, model.SetCrunchState, model.DriveCrunch:
			t.Errorf("a read-only Pane sent %#v", cmd)
		}
	}
}

func TestAWriteKeyOnAReadOnlyConnectionSaysWhyAndOpensNothing(t *testing.T) {
	base := readOnly(clickAt(model.ColumnList))
	for _, chord := range []string{"n", "shift+n", "x", "e", "!", "a", "shift+x", "+", "d"} {
		after, cmds := clickPress(base, chord)
		if after.Notice != model.ReadOnlyRefusal || after.TopCard() != base.TopCard() || after.CurrentMode() != base.CurrentMode() || len(cmds) != 0 {
			t.Errorf("%s: notice %q, mode %s, cmds %#v", chord, after.Notice, after.CurrentMode(), cmds)
		}
	}
	if after, _ := clickPress(base, "?"); after.Notice == model.ReadOnlyRefusal || !after.HelpOpen {
		t.Errorf("a key that reads was refused: notice %q", after.Notice)
	}
}

func TestAContextMenuPickOfAWriteIsRefused(t *testing.T) {
	m, cmds := model.Update(readOnly(clickAt(model.ColumnList)), model.ContextMenuPickMsg{UID: "leaf", Mode: model.ModeList, Chord: "x"})
	if m.Notice != model.ReadOnlyRefusal || m.CurrentMode() != model.ModeList {
		t.Errorf("notice %q, mode %s", m.Notice, m.CurrentMode())
	}
	wantNoWrite(t, cmds)
}

func TestACardIsNotMovedOnAReadOnlyConnection(t *testing.T) {
	m := readOnly(dragBoard(t, dragCard("a", "bug")))
	for name, send := range map[string]model.Msg{
		"a drop": dropOn(m, model.CardDropped{UID: "a", Column: 1}),
		"<":      model.KeyMsg{Chord: "<"},
		">":      model.KeyMsg{Chord: ">"},
	} {
		after, cmds := model.Update(m, send)
		if after.Notice != model.ReadOnlyRefusal || after.Moving != "" || columnOf(after, "a") != columnOf(m, "a") {
			t.Errorf("%s: notice %q, moving %q", name, after.Notice, after.Moving)
		}
		wantNoWrite(t, cmds)
	}
}

func TestQuickCreateAndTheIssueActionsMenuAreRefusedWithAToast(t *testing.T) {
	for name, msg := range map[string]model.ActionMsg{
		"Quick-create": {Action: model.CreateIssueAction, Value: `{"project":"work","title":"New"}`},
		"Comment":      {Action: model.CommentIssueAction, Value: "work/oth1"},
		"Claim":        {Action: model.ClaimIssueAction, Value: "work/oth1"},
		"Close":        {Action: model.CloseIssueAction, Value: "work/oth1"},
	} {
		m, cmds := model.Update(readOnly(clickAt(model.ColumnList)), msg)
		if m.Toast == nil || m.Toast.Text != model.ReadOnlyRefusal {
			t.Errorf("%s: toast %+v", name, m.Toast)
		}
		for _, cmd := range cmds {
			switch cmd.(type) {
			case model.WaitToast:
			default:
				t.Errorf("%s: sent %#v", name, cmd)
			}
		}
	}
}

func TestTheBodyDocIsNotEditableOnAReadOnlyConnection(t *testing.T) {
	issue := model.Issue{UID: "a", Body: "text"}
	if !(model.Model{}).BodyDoc(issue).Editable || readOnly(model.Model{}).BodyDoc(issue).Editable {
		t.Error("want the doc editable when writable and drawn read-only otherwise")
	}
}

func TestTheSweepIsRefusedOnAReadOnlyConnection(t *testing.T) {
	m, cmds := model.Update(readOnly(cardModel()), model.ActionMsg{Action: model.WrapUpSweepAction})
	if m.Notice != model.ReadOnlyRefusal || m.AgentMessage.Open {
		t.Errorf("notice %q, card open %v", m.Notice, m.AgentMessage.Open)
	}
	wantNoWrite(t, cmds)
}

func TestTheAgentCardOfAReadOnlyConnectionStartsNothingAndStillGoesToAnAgent(t *testing.T) {
	m := readOnly(openCard("open", st("11", model.AgentWorking, "")))
	for _, action := range []model.Action{model.AgentCardSplit, model.AgentCardTab, model.AgentCardNewBackground, model.AgentCardWorktreeSplit, model.AgentCardTeam, model.AgentCardMessage} {
		if got := m.AgentCardUnavailable(action); got != model.ReadOnlyRefusal {
			t.Errorf("%s: unavailable says %q", action, got)
		}
	}
	if got := m.AgentCardUnavailable(model.AgentCardGo); got != "" {
		t.Errorf("go to is refused: %q", got)
	}
	for _, chord := range []string{"s", "c", "m"} {
		after, cmds := press(m, chord)
		if after.Notice != model.ReadOnlyRefusal {
			t.Errorf("%s: notice %q", chord, after.Notice)
		}
		wantNoWrite(t, cmds)
	}
}

func TestStoppingAnAgentOnAReadOnlyConnectionWritesNoHandOff(t *testing.T) {
	m := readOnly(openCard("open", st("11", model.AgentWorking, "")))
	after, cmds := model.Update(m, model.AgentStopped{Block: "11", Agents: slices.Delete(slices.Clone(m.AgentMapping), 0, 1)})
	wantNoWrite(t, cmds)
	if slices.ContainsFunc(after.AgentMapping, func(e model.AgentEntry) bool { return e.Block == "11" }) {
		t.Error("the agent was not taken out")
	}
}

func TestAReadOnlyPaneRaisesAndClearsNoAttentionRequest(t *testing.T) {
	m, cmds := relay(t, readOnly(issueIs("open")), st("11", "waiting_input", "which table?"))
	wantNoWrite(t, cmds)
	if m.Notice != "" || len(m.AgentAttention) != 0 {
		t.Errorf("notice %q, raised %v", m.Notice, m.AgentAttention)
	}
	if owed := m.QuitAgentAttention(); len(owed) != 0 {
		t.Errorf("quitting owes %#v", owed)
	}
}

func TestAReadOnlyPaneDrivesNoTeam(t *testing.T) {
	m := teamModel()
	m.ReadOnly = true
	m.Teams = []model.Team{{ParentUID: "elsewhere", State: model.TeamRunning}}
	m, _ = model.Update(m, model.AgentsPruned{})
	_, cmds := model.Update(m, model.AgentStatesMsg{})
	wantNoWrite(t, cmds)
}
