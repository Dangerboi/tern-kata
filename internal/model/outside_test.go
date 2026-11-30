package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func outside(m model.Model) model.Model {
	m, _ = model.Update(m, model.OutsideMsg{})
	return m
}

func TestOutsideDoesWhatEscDoes(t *testing.T) {
	m := model.Model{Project: model.Project{ID: 7}}
	m, _ = model.Update(m, model.KeyMsg{Chord: "n"})
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v open over an untouched Create card", closed.TopCard())
	}

	typed, _ := model.Update(m, model.KeyMsg{Text: "title"})
	asked := outside(typed)
	if asked.TopCard() != model.CardCreate || !asked.Create.DiscardConfirm {
		t.Fatalf("outside over typed text: card %v, asking %v; want the card open, asking to discard", asked.TopCard(), asked.Create.DiscardConfirm)
	}
	if asked.Create.Title != typed.Create.Title {
		t.Fatalf("outside changed the typed title %q to %q", typed.Create.Title, asked.Create.Title)
	}
	kept := outside(asked)
	if kept.TopCard() != model.CardCreate || kept.Create.DiscardConfirm || kept.Create.Title != typed.Create.Title {
		t.Fatalf("a second outside: card %v, asking %v, title %q; want the card kept with its text", kept.TopCard(), kept.Create.DiscardConfirm, kept.Create.Title)
	}
}

func TestOutsideAfterTheSelectMenuClosedItselfIsDropped(t *testing.T) {
	m := filterCardOn(5, model.FilterProject)
	m, _ = model.Update(m, model.DropdownToggleMsg{Field: model.FilterProject, Open: true})
	if !m.OpenDropdown(model.CardFilter, model.FilterProject).Open {
		t.Fatal("the pointer opened no dropdown")
	}
	// Tern closes the menu on a press outside it, then sends the press's outside action.
	m, _ = model.Update(m, model.DropdownToggleMsg{Field: model.FilterProject, Open: false})
	m = outside(m)
	if m.TopCard() != model.CardFilter {
		t.Fatalf("outside right after a select menu closed left card %v on top, want the Filter card still open", m.TopCard())
	}
	// The next press is its own: nothing closed a menu before it.
	if m = outside(m); m.TopCard() != model.NoCard {
		t.Fatalf("a later outside left card %v open", m.TopCard())
	}
}

func TestOutsideWithADropdownKeyedOpenClosesOnlyTheDropdown(t *testing.T) {
	m := filterCardOn(5, model.FilterProject)
	m = cardKeys(m, "down")
	if !m.OpenDropdown(model.CardFilter, model.FilterProject).Open {
		t.Fatal("down opened no dropdown")
	}
	m = outside(m)
	if m.TopCard() != model.CardFilter || m.OpenDropdown(model.CardFilter, model.FilterProject).Open {
		t.Fatalf("outside with a dropdown open: card %v, dropdown open %v; want the dropdown closed, the card open", m.TopCard(), m.OpenDropdown(model.CardFilter, model.FilterProject).Open)
	}
}

func TestOutsideWithNoCardDoesNothing(t *testing.T) {
	if got := outside(model.Model{}); got.TopCard() != model.NoCard {
		t.Fatalf("outside with no card opened card %v", got.TopCard())
	}
}
