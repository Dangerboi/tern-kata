package view_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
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
// A new message a click can send is in neither this list nor marked as a user action, so TestEveryClickMessageEitherFoldsTheLegendOrIsListed
// fails until someone decides which it is.
var nonFolding = map[string]string{
	"model.SelectMsg":          "selection-only",
	"model.WorkflowSelectMsg":  "selection-only",
	"model.JobSelectMsg":       "selection-only",
	"model.RunSelectMsg":       "selection-only",
	"model.AttentionSelectMsg": "selection-only",
	"model.PickerSelected":     "selection-only (the Menu is a card)",
	"model.AgentCardSelected":  "selection-only (the agent card)",
	"model.MoveTargetSelected": "selection-only (the move card)",
	"model.FocusColumnMsg":     "focus-only",
	"model.ToggleLegendMsg":    "the legend's own toggle",
	"model.ButtonPressMsg":     "in-card: converted to the card button's key",
	"model.OutsideMsg":         "converted to Esc, a key",
	"model.KeyMsg":             "a key folds by itself",
	"model.ChooseMsg":          "in-card",
	"model.SwitchMsg":          "in-card",
	"model.CalendarDayMsg":     "in-card",
	"model.DropdownToggleMsg":  "in-card",
	"model.FocusFieldMsg":      "in-card",
	"model.AgentStatesMsg":     "not a click: the relay's agent list",
}

// Every message the decoders can build from a click, a select, a change or a drop folds the legend (it is a user action) or is
// named in nonFolding.
func TestEveryClickMessageEitherFoldsTheLegendOrIsListed(t *testing.T) {
	acts := map[string]string{ // act → a value the decoder accepts
		"key": "j", "press": "enter", "clear": "", "jump": "u", "activity-tab": "0", "detail-item": "0:k", "choose": "f:0", "card": "u",
		"ref": "u", "job": "u", "run": "u", "attention": "u", "open-job": "u", "job-open": "u", "run-open": "u", "attention-open": "u",
		"workflow-open": "u", "workflow": "u", "agent": "1", "config": "k:a", "pick": "list:u:r:j", "done-more": "", "card-move": "u:c",
		"legend": "", "toast": "1", "card-menu": "u", "card-menu-close": "", "show-lane": "x", "outside": "",
		"select-issue": "u", "wrap-up-sweep": "", "show-held-runs": "", "toggle-expansion": "u", "open-row": "u", "open-picker": "",
		"focus-detail": "", "agent-states": "[]",
	}
	declared := declaredActs(t)
	for _, act := range declared {
		if _, ok := acts[act]; !ok {
			t.Errorf("act %q is declared in actions.go but not in this test's table: decide whether its message folds the legend", act)
		}
	}
	var msgs []model.Msg
	for act, value := range acts {
		if msg := view.DecodeAction("x", act, value); msg != nil {
			msgs = append(msgs, msg)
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

// declaredActs are the string values of the act constants in actions.go (names ending in Act).
func declaredActs(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "actions.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var acts []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if len(name.Name) > 3 && name.Name[len(name.Name)-3:] == "Act" && ok && lit.Kind == token.STRING {
					value, _ := strconv.Unquote(lit.Value)
					acts = append(acts, value)
				}
			}
		}
	}
	if len(acts) < 20 {
		t.Fatalf("found %d act constants in actions.go", len(acts))
	}
	return acts
}
