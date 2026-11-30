package driver_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// outsideIDs is the id of every drawn node that runs the outside action.
func outsideIDs(t *testing.T, s driver.State) []string {
	t.Helper()
	var ids []string
	for _, n := range wireNodes(t, view.Render(s.Model, now)) {
		if actions, _ := n.P["actions"].(map[string]any); actions["outside"] == view.OutsideClick {
			ids = append(ids, n.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func pressOutside(t *testing.T, s driver.State) driver.State {
	t.Helper()
	ids := outsideIDs(t, s)
	if len(ids) != 1 {
		t.Fatalf("outside runs on %v, want exactly one node", ids)
	}
	return step(t, s, click(ids[0], view.OutsideClick)).State
}

func TestAPressOutsideTheTopCardClosesItWhereEscDoes(t *testing.T) {
	pane := projectPane(t, 160, withDates("a", "", ""))
	if ids := outsideIDs(t, pane); len(ids) != 0 {
		t.Fatalf("outside runs on %v with no card open", ids)
	}
	opened := step(t, pane, key("n")).State
	if ids := outsideIDs(t, opened); !slices.Equal(ids, []string{"layer.create"}) {
		t.Fatalf("outside runs on %v with the Create card open, want only the card", ids)
	}
	if closed := pressOutside(t, opened); closed.Model.TopCard() != model.NoCard {
		t.Fatalf("a press outside an untouched Create card left card %v open", closed.Model.TopCard())
	}

	written := typed(t, opened, "Water")
	asked := pressOutside(t, written)
	if asked.Model.TopCard() != model.CardCreate || !asked.Model.Create.DiscardConfirm {
		t.Fatalf("a press outside typed text: card %v, asking %v; want the card open, asking to discard", asked.Model.TopCard(), asked.Model.Create.DiscardConfirm)
	}
	kept := pressOutside(t, asked)
	if kept.Model.TopCard() != model.CardCreate || kept.Model.Create.DiscardConfirm || kept.Model.Create.Title != written.Model.Create.Title {
		t.Fatalf("a second press outside: card %v, asking %v, title %q; want the card kept with its text", kept.Model.TopCard(), kept.Model.Create.DiscardConfirm, kept.Model.Create.Title)
	}
}

func TestAPressOutsideAnOpenCalendarClosesOnlyTheCalendar(t *testing.T) {
	for _, tt := range pickerCards() {
		t.Run(tt.name, func(t *testing.T) {
			open := step(t, tt.setup(t), key("ctrl+d")).State
			ids := outsideIDs(t, open)
			if len(ids) != 1 || !strings.HasSuffix(ids[0], "-calendar") {
				t.Fatalf("outside runs on %v with the calendar open, want only the calendar's layer", ids)
			}
			closed := pressOutside(t, open)
			if closed.Model.TopCard() != tt.card || calendarProps(t, closed, tt.card) != nil {
				t.Errorf("card %v, calendar drawn %v; want the card open and the calendar closed", closed.Model.TopCard(), calendarProps(t, closed, tt.card) != nil)
			}
		})
	}
}

func TestAPressOutsideThatClosedASelectMenuLeavesTheCardOpen(t *testing.T) {
	s := step(t, projectPane(t, 160, withDates("a", "", "")), key("shift+o")).State
	menu := "layer.recurrence.frequency.control"
	s = step(t, s, &tern.Toggle{ID: menu, Open: true}).State
	if !s.Model.OpenDropdown(model.CardRecurrence, model.RecurrenceFrequency).Open {
		t.Fatal("the pointer opened no select menu")
	}
	// Tern closes the menu on the press, then sends the press's outside action.
	s = step(t, s, &tern.Toggle{ID: menu, Open: false}).State
	s = step(t, s, click("layer.recurrence", view.OutsideClick)).State
	if s.Model.TopCard() != model.CardRecurrence {
		t.Fatalf("the press that closed the menu left card %v on top, want the Recurrence card", s.Model.TopCard())
	}
	if s = step(t, s, click("layer.recurrence", view.OutsideClick)).State; s.Model.TopCard() != model.NoCard {
		t.Fatalf("the next press outside left card %v open", s.Model.TopCard())
	}
}
