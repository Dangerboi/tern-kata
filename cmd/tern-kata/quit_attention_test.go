package main

import (
	"context"
	"slices"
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
	var raisesOut raiseTracker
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
	raisesOut.add("u1")
	go func() {
		defer raisesOut.done("u1")
		run(context.Background(), raise, results)
	}()

	quitAgentAttention(m, run, results, &raisesOut, time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "raise" || order[1] != "clear" {
		t.Fatalf("order %v, want the raise answered before the clear", order)
	}
	if clear.From != "account" || clear.UID != "u1" {
		t.Fatalf("clear %+v, want the sender the raise's answer named", clear)
	}
}

func quitModel(t *testing.T) (model.Model, model.RaiseAgentAttention, model.RaiseAgentAttention) {
	t.Helper()
	m := model.Model{
		Actor: "dana", Workspace: "/w", PaneBlock: "10",
		AgentMapping: []model.AgentEntry{{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10"}, {IssueUID: "u2", ProjectID: 4, Block: "12", PaneBlock: "10"}},
	}
	m, cmds := model.Update(m, model.AgentStatesMsg{States: []model.AgentState{{Block: "11", State: model.AgentWaitingInput, LastMessage: "a"}, {Block: "12", State: model.AgentWaitingInput, LastMessage: "b"}}})
	raises := map[string]model.RaiseAgentAttention{}
	for _, c := range cmds {
		if r, ok := c.(model.RaiseAgentAttention); ok {
			raises[r.UID] = r
		}
	}
	return m, raises["u1"], raises["u2"]
}

// A raise that failed because the Pane was stopped may have reached kata: the quit's clear still covers its words, though the
// agent already stopped and its clear was answered.
func TestQuitClearsAFailedRaiseStillOut(t *testing.T) {
	m, raise, _ := quitModel(t)
	m, cmds := model.Update(m, model.AgentStatesMsg{States: []model.AgentState{{Block: "11", State: model.AgentWorking}, {Block: "12", State: model.AgentWorking}}})
	for _, c := range cmds {
		if cl, ok := c.(model.ClearAgentAttention); ok && cl.UID == "u1" {
			m, _ = model.Update(m, model.AgentAttentionWritten{UID: "u1", Clear: true})
		}
	}
	results := make(chan model.Msg)
	var out raiseTracker
	var mu sync.Mutex
	var clears []model.ClearAgentAttention
	run := func(ctx context.Context, cmd model.Cmd, ch chan<- model.Msg) {
		switch c := cmd.(type) {
		case model.RaiseAgentAttention:
			ch <- model.AgentAttentionWritten{UID: c.UID, Raise: c, Err: context.Canceled}
		case model.ClearAgentAttention:
			mu.Lock()
			clears = append(clears, c)
			mu.Unlock()
		}
	}
	out.add("u1")
	go func() { defer out.done("u1"); run(context.Background(), raise, results) }()
	quitAgentAttention(m, run, results, &out, time.Second)
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(clears, func(c model.ClearAgentAttention) bool { return c.UID == "u1" && slices.Contains(c.Messages, "a") }) {
		t.Fatalf("clears %+v, want one for u1 with the raise's words", clears)
	}
}

// A raise that never answers holds back only its own Issue's clear: the other Issue is cleared at once, and the first still goes
// out once the wait is over, on a deadline of its own.
func TestQuitClearsAnIssueWithNoRaiseOutWithoutWaitingAndTheOtherAfterTheWait(t *testing.T) {
	m, raise, _ := quitModel(t)
	results := make(chan model.Msg)
	var out raiseTracker
	release := make(chan struct{})
	var mu sync.Mutex
	at := map[string]time.Time{}
	run := func(ctx context.Context, cmd model.Cmd, ch chan<- model.Msg) {
		switch c := cmd.(type) {
		case model.RaiseAgentAttention:
			<-release
			ch <- model.AgentAttentionWritten{UID: c.UID, Raise: c}
		case model.ClearAgentAttention:
			if ctx.Err() != nil {
				t.Errorf("clear for %s sent on a spent context", c.UID)
			}
			mu.Lock()
			at[c.UID] = time.Now()
			mu.Unlock()
		}
	}
	out.add("u1")
	go func() { defer out.done("u1"); run(context.Background(), raise, results) }()
	start := time.Now()
	quitAgentAttention(m, run, results, &out, 200*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if t2, ok := at["u2"]; !ok || t2.Sub(start) > 100*time.Millisecond {
		t.Fatalf("clear for the Issue with no raise out at %v after the start, want at once", t2.Sub(start))
	}
	if t1, ok := at["u1"]; !ok || t1.Sub(start) < 200*time.Millisecond {
		t.Fatalf("clear for the Issue with a raise out at %v (sent %v), want after the wait", t1.Sub(start), ok)
	}
	// The raise answering after the deadline does not block on the results channel forever.
	close(release)
	done := make(chan struct{})
	go func() { out.idle.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the late raise's answer blocks on the results channel")
	}
}
