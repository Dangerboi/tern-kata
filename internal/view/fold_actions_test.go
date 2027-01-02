package view_test

import (
	"fmt"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// nonFolding are the messages a click or drag can send that leave an open key legend alone, each for a reason:
//   - selection-only: the click picks a row or entry and runs nothing (a key that moves the selection folds only by changing the
//     mode, which the legend handles itself);
//   - focus-only: it moves the focus;
//   - in-card: it only occurs inside a popup card, where the legend is always open and folds when the card closes;
//   - not a click: it carries state from outside (a relay) or an Esc-equivalent already routed as a key.
//
// A message in the table below that is in neither this list nor marked as a user action fails
// TestEveryClickMessageEitherFoldsTheLegendOrIsListed until someone decides which it is; a new act is added to the table.
var nonFolding = map[string]string{
	"model.SelectMsg":               "selection-only",
	"model.WorkflowSelectMsg":       "selection-only",
	"model.JobSelectMsg":            "selection-only",
	"model.RunSelectMsg":            "selection-only",
	"model.AttentionSelectMsg":      "selection-only",
	"model.CrunchQuestionSelectMsg": "selection-only",
	"model.PickerSelected":          "in-card, runs an action; the legend folds when the card closes",
	"model.AgentCardSelected":       "selection-only (the agent card)",
	"model.MoveTargetSelected":      "in-card, runs an action; the legend folds when the card closes",
	"model.FocusColumnMsg":          "focus-only",
	"model.ToggleLegendMsg":         "the legend's own toggle",
	"model.ButtonPressMsg":          "in-card: converted to the card button's key",
	"model.OutsideMsg":              "converted to Esc, a key",
	"model.KeyMsg":                  "a key folds by itself",
	"model.ChooseMsg":               "in-card",
	"model.SwitchMsg":               "in-card",
	"model.CalendarDayMsg":          "in-card",
	"model.DropdownToggleMsg":       "in-card",
	"model.FocusFieldMsg":           "in-card",
	"model.AgentStatesMsg":          "not a click: the relay's agent list",
}

// Every message the decoders can build from a click, a select, a change, a toggle, a focus or a drop folds the legend (it is a user action) or is
// named in nonFolding.
func TestEveryClickMessageEitherFoldsTheLegendOrIsListed(t *testing.T) {
	acts := map[string]string{ // act → a value the decoder accepts
		"key": "j", "press": "enter", "clear": "", "jump": "u", "activity-tab": "0", "detail-item": "0:k", "choose": "f:0", "card": "u",
		"ref": "u", "job": "u", "run": "u", "attention": "u", "crunch-question": "Q1", "crunch-place": "u", "crunch-option": "0/Q1", "open-job": "u", "job-open": "u", "run-open": "u", "attention-open": "u",
		"workflow-open": "u", "workflow": "u", "agent": "1", "config": "k:a", "pick": "list:u:r:j", "done-more": "", "card-move": "u:c",
		"legend": "", "toast": "1", "card-menu": "u", "card-menu-close": "", "show-lane": "x", "outside": "",
		"select-issue": "u", "wrap-up-sweep": "", "show-held-runs": "", "show-jobs": "", "resume-run": "u", "abandon-run": "u", "toggle-expansion": "u", "open-row": "u", "open-picker": "",
		"focus-detail": "", "agent-states": "[]",
	}
	var msgs []model.Msg
	for act, value := range acts {
		msg := view.DecodeAction("x", act, value)
		if msg == nil {
			t.Errorf("act %q with value %q decodes to nothing: the table's value is not one the decoder accepts", act, value)
			continue
		}
		msgs = append(msgs, msg)
	}
	card, field := firstCardField(t)
	control := view.LayerID(card) + "." + string(field) + ".control"
	for name, msg := range map[string]model.Msg{
		"choice": view.DecodeChange(control, "0"), "switch": view.DecodeChange(control, true),
		"calendar day": view.DecodeChange(view.CalendarID(card), "2026-01-02"),
		"toggle":       view.DecodeToggle(control, true), "focus": view.DecodeFocus(view.FieldID(card, field)),
	} {
		if msg == nil {
			t.Errorf("%s decodes to nothing", name)
			continue
		}
		msgs = append(msgs, msg)
	}
	for _, uid := range view.UIDActs() {
		if _, ok := acts[uid]; !ok {
			t.Errorf("uid act %q is decoded by DecodeAction but not in this test's table", uid)
		}
	}
	msgs = append(msgs, view.DecodeAction(view.RetryID, view.RetryClick, ""))
	for _, id := range []string{view.IssueListID, view.WorkflowListID, view.CollectionsID, view.PickerListID, view.AgentListID, view.MoveListID, view.ChildrenTableID} {
		msgs = append(msgs, view.DecodeSelect(id, id+".u"))
	}
	msgs = append(msgs,
		view.DecodeDrag(view.BoardID+".lane1.cards", view.DragAct(view.CardDragAct, "c"), view.BoardID+".lane1.cards.u", 0.0),
		view.DecodeDrag(view.BoardID+".lane1", view.DragAct(view.LaneDropAct, "c"), view.BoardID+".lane0.cards.u", "after"),
	)
	seen := 0
	for _, msg := range msgs {
		if msg == nil {
			continue
		}
		seen++
		name := fmt.Sprintf("%T", msg)
		_, listed := nonFolding[name]
		if folds := model.FoldsLegend(msg); folds == listed {
			t.Errorf("%s: folds the legend = %v, listed as non-folding = %v; it must be exactly one", name, folds, listed)
		}
	}
	if seen < 25 {
		t.Errorf("only %d messages decoded; the table no longer reaches the decoders", seen)
	}
}

func firstCardField(t *testing.T) (model.Card, model.Field) {
	t.Helper()
	for _, card := range model.Cards() {
		if fields, _ := model.CardFields(card); len(fields) > 0 {
			return card, fields[0].Name
		}
	}
	t.Fatal("no card has a field")
	return model.NoCard, ""
}
