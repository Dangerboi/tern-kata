package driver_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

// outsideIDs is the id of every drawn node that runs the outside action.
func outsideIDs(t *testing.T, s driver.State) []string {
	t.Helper()
	s.Model.SendsOutside = true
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
	s.Model.SendsOutside = true
	ids := outsideIDs(t, s)
	if len(ids) != 1 {
		t.Fatalf("outside runs on %v, want exactly one node", ids)
	}
	return step(t, s, click(ids[0], view.OutsideClick)).State
}

// stepAt is Step at the time at.
func stepAt(t *testing.T, s driver.State, in any, at time.Time) driver.State {
	t.Helper()
	out := driver.Step(s, in, at)
	if out.Err != nil {
		t.Fatalf("%T: fatal error %v", in, out.Err)
	}
	return out.State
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

// An untouched card closes on a press outside; a card with typed text that does not ask to discard is left as it is, so no text
// is lost; a card that asks, asks.
func TestAPressOutsideNeverDropsTypedTextOnAnyCard(t *testing.T) {
	asks := map[string]bool{"Create": true, "Draft editor": true}
	for _, c := range popups() {
		t.Run(c.name, func(t *testing.T) {
			base := browsing(t, 160)
			untouched := c.open(t, base)
			closes := pressOutside(t, driver.State{Model: untouched})
			if esc := step(t, driver.State{Model: untouched}, key("escape")).State; closes.Model.TopCard() != esc.Model.TopCard() {
				t.Fatalf("a press outside an untouched card left card %v on top, where Esc leaves %v", closes.Model.TopCard(), esc.Model.TopCard())
			}

			// The View card opens from the Menu, which stays open beneath it: closing the card leaves the Menu on top.
			if c.name != "View" && closes.Model.TopCard() != model.NoCard {
				t.Fatalf("a press outside an untouched card left card %v open", closes.Model.TopCard())
			}

			open := driver.State{Model: untouched}
			written := step(t, open, tern.Key{Name: "z", Text: "z"}).State
			if keysOnlyModes[c.mode] {
				if got := pressOutside(t, written); got.Model.TopCard() != model.NoCard {
					t.Fatalf("a card with no input stayed open: %v", got.Model.TopCard())
				}
				return
			}
			if !strings.Contains(c.typed(written.Model), "z") {
				t.Fatalf("typing reached no field of %s", c.name)
			}
			after := pressOutside(t, written)
			if after.Model.TopCard() != written.Model.TopCard() || !strings.Contains(c.typed(after.Model), "z") {
				t.Fatalf("a press outside typed text: card %v, text %q; want the card open with its text", after.Model.TopCard(), c.typed(after.Model))
			}
			if asks[c.name] != (after.Model.CurrentMode() == model.ModeDiscard) {
				t.Fatalf("mode %s after the press outside; asks to discard = %v", after.Model.CurrentMode(), asks[c.name])
			}
		})
	}
}

// Esc on the Menu goes back a level before it closes; so does a press outside, and a filter typed into it is not lost.
func TestAPressOutsideTheMenuGoesBackALevelLikeEsc(t *testing.T) {
	s := feed(t, browsing(t, 160), openMenu, key("down"), key("enter")).State
	if s.Model.Picker.Level == model.MenuTop {
		t.Fatal("enter on the Views row stayed on the top level")
	}
	s = pressOutside(t, s)
	if !s.Model.Picker.Open || s.Model.Picker.Level != model.MenuTop {
		t.Fatalf("outside on a Menu level: open %v, level %v; want the Menu open on its top level", s.Model.Picker.Open, s.Model.Picker.Level)
	}
	if s = pressOutside(t, s); s.Model.Picker.Open {
		t.Fatal("outside on the top level left the Menu open")
	}

	s = feed(t, browsing(t, 160), openMenu, key("z")).State
	if s = pressOutside(t, s); !s.Model.Picker.Open || s.Model.Picker.Filter != "z" {
		t.Fatalf("outside over a typed filter: open %v, filter %q; want it kept", s.Model.Picker.Open, s.Model.Picker.Filter)
	}
}

// Tern closes a select menu on a press outside it and then sends that press's outside action: the pair closes the menu only.
// A close by a click on the select itself sends no outside, so the user's own press outside later is not that press's.
func TestAnOutsidePressIsDroppedOnlyRightAfterTheSelectCloseOfThePress(t *testing.T) {
	menu := "layer.recurrence.frequency.control"
	opened := func(t *testing.T) driver.State {
		s := step(t, projectPane(t, 160, withDates("a", "", "")), key("shift+o")).State
		s = step(t, s, &tern.Toggle{ID: menu, Open: true}).State
		if !s.Model.OpenDropdown(model.CardRecurrence, model.RecurrenceFrequency).Open {
			t.Fatal("the pointer opened no select menu")
		}
		return s
	}
	t0 := now.Add(time.Hour)
	outside := click("layer.recurrence", view.OutsideClick)

	t.Run("same press", func(t *testing.T) {
		s := stepAt(t, opened(t), &tern.Toggle{ID: menu, Open: false}, t0)
		s = stepAt(t, s, outside, t0.Add(5*time.Millisecond))
		if s.Model.TopCard() != model.CardRecurrence {
			t.Fatalf("the press that closed the menu left card %v on top", s.Model.TopCard())
		}
		if s = stepAt(t, s, outside, t0.Add(time.Second)); s.Model.TopCard() != model.NoCard {
			t.Fatalf("the next press outside left card %v open", s.Model.TopCard())
		}
	})
	t.Run("an answer lands between the close and its outside", func(t *testing.T) {
		s := stepAt(t, opened(t), &tern.Toggle{ID: menu, Open: false}, t0)
		s = stepAt(t, s, model.ResizeMsg{Cols: 160}, t0.Add(time.Millisecond))
		s = stepAt(t, s, &tern.Theme{Dark: true}, t0.Add(2*time.Millisecond))
		s = stepAt(t, s, outside, t0.Add(5*time.Millisecond))
		if s.Model.TopCard() != model.CardRecurrence {
			t.Fatalf("an answer between the close and its outside let the outside close card %v", model.CardRecurrence)
		}
	})
	t.Run("late step", func(t *testing.T) {
		// A step that waited for a render credit or behind a queued result has no say in whose press the outside is.
		s := stepAt(t, opened(t), &tern.Toggle{ID: menu, Open: false}, t0)
		s = stepAt(t, s, outside, t0.Add(10*time.Second))
		if s.Model.TopCard() != model.CardRecurrence {
			t.Fatalf("a late outside right after the close left card %v on top, want the card kept", s.Model.TopCard())
		}
		if s = stepAt(t, s, outside, t0.Add(11*time.Second)); s.Model.TopCard() != model.NoCard {
			t.Fatalf("the press after it left card %v open", s.Model.TopCard())
		}
	})
	t.Run("another input between", func(t *testing.T) {
		s := stepAt(t, opened(t), &tern.Toggle{ID: menu, Open: false}, t0)
		s = stepAt(t, s, &tern.Focus{ID: "layer.recurrence.zone"}, t0.Add(time.Millisecond))
		if s = stepAt(t, s, outside, t0.Add(2*time.Millisecond)); s.Model.TopCard() != model.NoCard {
			t.Fatalf("a press outside after another input left card %v open", s.Model.TopCard())
		}
	})
}

// The mark of a closed select applies only to the very next Tern input: after a close by the select's own button (no outside comes),
// any user input (a key, a pointer action, a select, a focus, a toggle, a comment, a change, a body Edit or Undo), another card on top
// or a new surface ends it (a theme event, the agent-states relay or a resize does not), and the user's press outside then acts.
func TestTheSelectCloseMarkDoesNotOutliveItsPress(t *testing.T) {
	menu := "layer.recurrence.frequency.control"
	closed := func(t *testing.T) driver.State {
		s := step(t, projectPane(t, 160, withDates("a", "", "")), key("shift+o")).State
		s = step(t, s, &tern.Toggle{ID: menu, Open: true}).State
		return step(t, s, &tern.Toggle{ID: menu, Open: false}).State
	}
	for name, then := range map[string]func(*testing.T, driver.State) driver.State{
		"a key": func(t *testing.T, s driver.State) driver.State { return step(t, s, key("tab")).State },
		// Edit and Undo reach the model as body edits, or as nothing for a body no card owns; either way the user typed.
		"a body edit": func(t *testing.T, s driver.State) driver.State {
			return step(t, s, &tern.Edit{ID: "layer.nowhere.body", Text: "hi", Cursor: 2}).State
		},
		"an undo": func(t *testing.T, s driver.State) driver.State {
			return step(t, s, &tern.Undo{ID: "layer.nowhere.body"}).State
		},
		"another card opened": func(t *testing.T, s driver.State) driver.State {
			// Esc and a key reach the model as messages, not Tern inputs: the mark must go with the card it was set on.
			s = step(t, s, model.KeyMsg{Chord: "escape"}).State
			return step(t, s, model.KeyMsg{Chord: "d"}).State
		},
		"a new surface": func(t *testing.T, s driver.State) driver.State { return s.Fresh() },
	} {
		t.Run(name, func(t *testing.T) {
			s := then(t, closed(t))
			if s.Model.TopCard() == model.NoCard {
				t.Fatalf("%s closed every card", name)
			}
			top := s.Model.TopCard()
			if after := pressOutside(t, s); after.Model.TopCard() == top {
				t.Fatalf("a press outside after %s left card %v on top, want it acted on", name, top)
			}
		})
	}
}

// An outside action names the layer it belongs to; one from a layer that is gone must not run Esc on what shows now.
func TestALateOutsideFromAGoneLayerIsIgnored(t *testing.T) {
	pane := projectPane(t, 160, withDates("a", "", ""))
	late := click("layer.create", view.OutsideClick)
	if s := step(t, pane, late).State; s.Model.Picker.Open || s.Model.TopCard() != model.NoCard {
		t.Fatalf("a late outside with no card open opened the Menu (open %v)", s.Model.Picker.Open)
	}
	dates := step(t, pane, key("d")).State
	if s := step(t, dates, late).State; s.Model.TopCard() != model.CardDates {
		t.Fatalf("an outside from the Create layer closed card %v", s.Model.TopCard())
	}
	cal := step(t, dates, key("ctrl+d")).State
	if _, shown := cal.Model.ShownCalendar(); !shown {
		t.Fatal("ctrl+d showed no calendar")
	}
	if s := step(t, cal, click("layer.dates", view.OutsideClick)).State; s.Model.TopCard() != model.CardDates {
		t.Fatalf("the card's own outside, late while its calendar shows, closed card %v", s.Model.TopCard())
	} else if _, shown := s.Model.ShownCalendar(); !shown {
		t.Fatal("the card's own outside closed the calendar")
	}
}

// A Tern older than 0.9.38 sends no press on a card's backdrop, and the Pane draws no outside action there, the calendar's included.
func TestATernThatSendsNoBackdropPressGetsNoOutsideAction(t *testing.T) {
	for _, version := range []string{"v0.9.37", "v0.9.35", "", "v0.9.38-rc.1", "dev", "not a version"} {
		if model.TernSendsOutside(version) {
			t.Errorf("TernSendsOutside(%q) = true, want false", version)
		}
	}
	for _, version := range []string{"v0.9.38", "v0.9.39", "v0.9.39-rc.1", "v0.10.0"} {
		if !model.TernSendsOutside(version) {
			t.Errorf("TernSendsOutside(%q) = false, want true", version)
		}
	}
	open := step(t, step(t, projectPane(t, 160, withDates("a", "", "")), key("d")).State, key("ctrl+d")).State
	if _, shown := open.Model.ShownCalendar(); !shown {
		t.Fatal("ctrl+d showed no calendar")
	}
	open.Model.SendsOutside = true
	if ids := outsideIDs(t, open); len(ids) != 1 {
		t.Fatalf("a Tern that sends it: outside runs on %v, want the calendar's layer", ids)
	}
	open.Model.SendsOutside = false
	for _, n := range wireNodes(t, view.Render(open.Model, now)) {
		if actions, _ := n.P["actions"].(map[string]any); actions["outside"] != nil {
			t.Errorf("node %s runs an outside action on a Tern that sends no backdrop press", n.ID)
		}
	}
}
