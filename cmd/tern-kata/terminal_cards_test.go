package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/progress"
)

func TestNeedsCardOnlyOnATernThatDrawsIt(t *testing.T) {
	t.Setenv("TERN_TSP", "")
	for ver, want := range map[string]bool{"": false, "0.9.39": false, "0.9.51": false, "0.9.52": true, "0.9.53": true, "1.0.0": true} {
		if got := newCardReporter(ver) != nil; got != want {
			t.Errorf("Tern %q: reporter %v, want %v", ver, got, want)
		}
	}
	t.Setenv("TERN_TSP", "0")
	if newCardReporter("0.9.53") != nil {
		t.Error("TERN_TSP=0 still reports the card")
	}
}

func waitingModel() model.Model {
	return model.Model{Attention: model.AttentionState{Loaded: true, Requests: []model.AttentionRequest{{
		IssueUID: "u1", ProjectName: "tk", ShortID: "a1", Updated: time.Now(), Group: model.AttentionRequestKind,
		Reasons: []model.AttentionReason{{Kind: model.AttentionRequestKind, Message: "Run r1 is held"}},
	}}}}
}

// The card goes when the Pane's terminal closes, also where no shell prompt follows to make Tern drop it; after the terminal was
// handed to an editor and back, the card's record goes out again, in case what ran meanwhile reset the terminal.
func TestTheNeedsCardGoesWithThePaneAndComesBackAfterTheEditor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out bytes.Buffer
	reconnect := func(context.Context) (paneSession, paneSurface, error) { return stubSession{}, stubSurface{}, nil }
	term := newTerminal(ctx, stubSession{}, stubSurface{}, reconnect, ttyRows{})
	term.cards = progress.NewCardReporter(&out, needsCardID, needsCardKind)
	const record = "state=blocked:app=tern-kata:id=kata/needs/1:"

	term.ShowNeeds(waitingModel())
	if !strings.Contains(out.String(), record) {
		t.Fatalf("first report %q has no record 1", out.String())
	}
	out.Reset()
	if err := term.Suspend(func() {}); err != nil {
		t.Fatal(err)
	}
	term.ShowNeeds(waitingModel())
	if got := out.String(); strings.Count(got, "state=") != 1 || !strings.Contains(got, record) {
		t.Fatalf("after the editor wrote %q, want record 1 again and nothing else", got)
	}
	out.Reset()
	term.Close()
	if got, want := out.String(), "\x1b]7501;state=clear:id=kata/needs\x1b\\"; got != want {
		t.Fatalf("closing wrote %q, want %q", got, want)
	}
}
