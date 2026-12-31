package data

import (
	"context"
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// The environment a program's adapter asks for reaches the wrapper's command line, before the agent's command.
func TestAProgramsEnvironmentGoesToTheWrapper(t *testing.T) {
	line := AgentCommandLine("", "demo#ab12", AgentMessaging{Env: []string{"A=1", "B=x=y"}}, AgentRoute{}, []string{"claude"}, "/p.md")
	want := []string{AgentWrapperProgram, "agent", "--env=A=1", "--env=B=x=y", "--ref=demo#ab12", "--", "claude", "@/p.md"}
	if !slices.Equal(line, want) {
		t.Errorf("line %q, want %q", line, want)
	}
}

// An omp agent's entry names no program, so the zero value must reach omp's adapter and no other program may.
func TestOnlyOmpIsInterruptedAsOmp(t *testing.T) {
	g := &Gateway{}
	for p, omp := range map[program.Program]bool{"": true, program.Omp: true, program.Claude: false, program.Other: false} {
		if _, got := g.adapterFor(p).(ompAdapter); got != omp {
			t.Errorf("adapter of %q is omp's: %t, want %t", p, got, omp)
		}
	}
}

// Escape ends a turn of every program tern-kata can interrupt and keeps its session.
func TestEveryInterruptibleProgramIsSentEscape(t *testing.T) {
	for _, p := range []program.Program{program.Claude, program.Pi, program.Codex, program.Omp} {
		var sent []string
		g := &Gateway{runTern: func(_ context.Context, args []string) ([]byte, error) {
			sent = args
			return []byte("{}"), nil
		}}
		if err := g.adapterFor(p).interrupt(t.Context(), "7"); err != nil || !slices.Contains(sent, "escape") {
			t.Errorf("%s: sent %q, %v", p, sent, err)
		}
	}
}
