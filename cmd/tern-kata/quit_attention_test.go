package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A raise still out when the Pane quits is applied by kata before the quit's clear is sent, and the clear is written as the sender
// the raise's answer names: a clear that went first would leave the request.
func TestQuitSendsItsClearsOnlyAfterTheRaisesStillOutAnswered(t *testing.T) {
	m := model.Model{
		Actor: "dana", Workspace: "/w", PaneBlock: "10",
		AgentMapping: []model.AgentEntry{{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10"}},
	}
	m, cmds := model.Update(m, model.AgentStatesMsg{States: []model.AgentState{{Block: "11", State: model.AgentWaitingInput, LastMessage: "which table?"}}})
	var raise model.RaiseAgentAttention
	for _, c := range cmds {
		if r, ok := c.(model.RaiseAgentAttention); ok {
			raise = r
		}
	}
	if raise.UID != "u1" {
		t.Fatalf("cmds %v, want a raise", cmds)
	}

	results := make(chan model.Msg) // the Pane's loop is gone: nothing but the quit reads it
	var raisesOut sync.WaitGroup
	var mu sync.Mutex
	var order []string
	var clear model.ClearAgentAttention
	run := func(ctx context.Context, cmd model.Cmd, out chan<- model.Msg) {
		switch c := cmd.(type) {
		case model.RaiseAgentAttention:
			time.Sleep(100 * time.Millisecond) // kata answers late
			mu.Lock()
			order = append(order, "raise")
			mu.Unlock()
			out <- model.AgentAttentionWritten{UID: c.UID, Raise: c, From: "account"}
		case model.ClearAgentAttention:
			mu.Lock()
			order, clear = append(order, "clear"), c
			mu.Unlock()
			out <- model.AgentAttentionWritten{UID: c.UID, Clear: true}
		}
	}
	raisesOut.Add(1)
	go func() {
		defer raisesOut.Done()
		run(context.Background(), raise, results)
	}()

	quitAgentAttention(m, run, results, &raisesOut)
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "raise" || order[1] != "clear" {
		t.Fatalf("order %v, want the raise answered before the clear", order)
	}
	if clear.From != "account" || clear.UID != "u1" {
		t.Fatalf("clear %+v, want the sender the raise's answer named", clear)
	}
}
