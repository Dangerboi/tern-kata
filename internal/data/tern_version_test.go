package data

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// ternProbe answers the calls a stub that does not care about them makes of Tern: its window clients and the pin on a started agent.
func ternProbe(args []string) ([]byte, bool) {
	switch args[0] {
	case "inspect":
		return []byte(`{"clients":[]}`), true
	case "keep-awake":
		return nil, true
	}
	return nil, false
}

func TestGoingBackToAnEmptySessionNamesAnotherWindowWhenThePlacementFails(t *testing.T) {
	g, dirs := agentGateway(t)
	seedAgent(t, dirs, model.AgentEntry{Block: "9007199254740993", Open: true})
	calls := ternScript(g, map[string]func() ([]byte, error){
		"inspect":       ternOut(twoWindows),
		"ls":            func() ([]byte, error) { return lsOf("7"), nil },
		"ls --window 2": ternOut(`{"sessions":[{"id":9,"tabs":[{"id":5,"blocks":[{"id":9007199254740993}]}]}]}`),
		"new session":   ternOut(`{"session":3,"tab":9,"block":40}`),
		"close":         ternOut(`{"block":40}`),
		"move": func() ([]byte, error) {
			return []byte("tern move: no block is called `9007199254740993`\n"), errors.New("exit status 1")
		},
	})
	got := as[model.AgentPlaced](t, run(t, g, model.SendAgentBack{Block: "9007199254740993", IssueRef: "demo#ab12"}))
	if got.Err == nil || !strings.Contains(got.Err.Error(), "another Tern window") || !strings.Contains(got.Err.Error(), "no block is called") || got.Moved {
		t.Fatalf("%+v, want the reason and Tern's words, nothing moved; ran %q", got, *calls)
	}
	closed := false
	for _, c := range *calls {
		closed = closed || slices.Equal(c, []string{"close", "40", "--json"})
	}
	if !closed {
		t.Errorf("the placeholder shell was not closed; ran %q", *calls)
	}
}
