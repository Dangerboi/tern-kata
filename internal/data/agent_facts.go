package data

import (
	"context"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

// noter is a program adapter with something to say about an agent besides its question and its provider's refusal.
type noter interface {
	note(ctx context.Context, e model.AgentEntry) string
}

// programFacts is the card's facts of an agent that is not omp, asked of its adapter. What cannot be read says nothing.
func (g *Gateway) programFacts(ctx context.Context, a model.AgentSessionAsk) model.AgentSessionFacts {
	adapter := g.adapterFor(a.Program)
	e := model.AgentEntry{Block: a.Block, PromptFile: a.PromptFile, Program: a.Program, SessionID: a.SessionID}
	s := model.AgentSessionFacts{Program: a.Program}
	abilities := a.Program.Abilities()
	if abilities.Has(program.ShowsQuestion) {
		if question, err := adapter.question(ctx, e); err == nil {
			s.Question = oneLine(question)
		}
	}
	if abilities.Has(program.ReportsProviderError) {
		if _, message, err := adapter.providerError(ctx, e); err == nil {
			s.ProviderError = oneLine(message)
		}
	}
	note := ""
	if n, ok := adapter.(noter); ok {
		note = n.note(ctx, e)
	}
	s.Note = strings.Join(slices.DeleteFunc([]string{runNote(a.PromptFile), note}, func(s string) bool { return s == "" }), ". ")
	return s
}
