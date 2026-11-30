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

func TestOutsideOnTheDraftEditorAndTheWorkflowCardAsksBeforeDroppingText(t *testing.T) {
	for _, tt := range []struct {
		name string
		open func() model.Model
		asks func(model.Model) bool
	}{
		{"Draft editor", openedDraft, func(m model.Model) bool { d, _ := m.ActiveDraft(); return d.DiscardConfirm }},
		{"Workflow", openedWorkflow, func(m model.Model) bool { return m.Workflows.Card.DiscardConfirm }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			untouched := tt.open()
			if closed := outside(untouched); closed.TopCard() != model.NoCard {
				t.Fatalf("outside left card %v open over an untouched card", closed.TopCard())
			}
			written := typed(untouched, "x")
			asked := outside(written)
			if asked.TopCard() != untouched.TopCard() || !tt.asks(asked) {
				t.Fatalf("outside over typed text: card %v, asking %v; want the card open, asking to discard", asked.TopCard(), tt.asks(asked))
			}
			if kept := outside(asked); kept.TopCard() != untouched.TopCard() || tt.asks(kept) {
				t.Fatalf("a second outside: card %v, asking %v; want the card kept", kept.TopCard(), tt.asks(kept))
			}
		})
	}
}

func TestOutsideOnAFilterCardClosesItOnlyUntilItHoldsTypedText(t *testing.T) {
	m := filterCardOn(5, model.FilterOwner)
	if closed := outside(m); closed.TopCard() != model.NoCard {
		t.Fatalf("outside left card %v open over an untouched Filter card", closed.TopCard())
	}
	m = typed(m, "z")
	if kept := outside(m); kept.TopCard() != model.CardFilter || kept.FilterForm.Values.Owner != "z" {
		t.Fatalf("outside over typed text: card %v, owner %q; want the card kept with its text", kept.TopCard(), kept.FilterForm.Values.Owner)
	}
}

func TestOutsideStillClosesACardWhoseTypedTextIsUnderTheHelpSheet(t *testing.T) {
	m := typed(filterCardOn(5, model.FilterOwner), "z")
	m, _ = model.Update(m, model.KeyMsg{Chord: "?"})
	m, _ = model.Update(m, model.KeyMsg{Chord: "?"})
	if kept := outside(m); kept.TopCard() != model.CardFilter {
		t.Fatalf("after the help sheet closed, outside over typed text left card %v on top, want the Filter card", kept.TopCard())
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
