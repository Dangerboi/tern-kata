package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// fakeWrites is an executor the test controls: each write announces itself on started and returns when its release channel closes.
type fakeWrites struct {
	mu      sync.Mutex
	release map[string]chan struct{}
	started chan string
	ctxErr  chan error
	// connection is the daemon connection startWrite treats as current.
	connection atomic.Int64
	// from is the sender a raise answers with; ran records the commands run.
	from string
	ran  chan model.Cmd
}

func newFakeWrites(blocking ...string) *fakeWrites {
	f := &fakeWrites{release: map[string]chan struct{}{}, started: make(chan string, 16), ctxErr: make(chan error, 16), ran: make(chan model.Cmd, 16)}
	for _, key := range blocking {
		f.release[key] = make(chan struct{})
	}
	return f
}

func key(cmd model.Cmd) string {
	switch c := cmd.(type) {
	case model.RaiseAgentAttention:
		return "raise " + c.UID
	case model.ClearAgentAttention:
		return "clear " + c.UID
	}
	return "?"
}

func (f *fakeWrites) run(ctx context.Context, cmd model.Cmd, out chan<- model.Msg) {
	k := key(cmd)
	f.started <- k
	f.mu.Lock()
	gate := f.release[k]
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.ctxErr <- ctx.Err()
	f.ran <- cmd
	_, isRaise := cmd.(model.RaiseAgentAttention)
	out <- model.AgentAttentionWritten{UID: k, From: map[bool]string{true: f.from}[isRaise]}
}

func (f *fakeWrites) let(k string) { close(f.release[k]) }

func (f *fakeWrites) expect(t *testing.T, want string) {
	t.Helper()
	if got := <-f.started; got != want {
		t.Fatalf("started %q, want %q", got, want)
	}
}

// expectNone fails when a write starts shortly after; a late start is only ever missed, never reported falsely.
func (f *fakeWrites) expectNone(t *testing.T, why string) {
	t.Helper()
	select {
	case k := <-f.started:
		t.Fatalf("%q started while %s", k, why)
	case <-time.After(50 * time.Millisecond):
	}
}

func startWrite(chains *writeChains, ctx context.Context, f *fakeWrites, cmd model.Cmd, results chan model.Msg, ended chan struct{}) {
	paneCommands.Add(1)
	uid, _ := agentWriteIssue(cmd)
	chains.start(ctx, uid, cmd, f.run, results, ended, &f.connection)
}

// A clear issued while its Issue's raise is out waits for that raise to return; another Issue's write is not held up.
func TestAClearWaitsForItsIssuesRaiseAndNotForAnotherIssuesWrite(t *testing.T) {
	f := newFakeWrites("raise u1")
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	startWrite(&chains, context.Background(), f, model.ClearAgentAttention{UID: "u1"}, results, ended)
	startWrite(&chains, context.Background(), f, model.ClearAgentAttention{UID: "u2"}, results, ended)
	f.expect(t, "clear u2") // the only other start so far: u1's clear has not begun
	f.expectNone(t, "u1's raise was out")
	f.let("raise u1")
	f.expect(t, "clear u1")
}

// A stop signal does not cancel a write already started.
func TestAStopSignalDoesNotCancelAStartedRaise(t *testing.T) {
	f := newFakeWrites("raise u1")
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	ctx, stop := context.WithCancel(context.Background())
	startWrite(&chains, ctx, f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	stop()
	f.let("raise u1")
	if err := <-f.ctxErr; err != nil {
		t.Fatalf("the raise's context ended with %v after the stop signal", err)
	}
}

func quitModel(t *testing.T) model.Model {
	t.Helper()
	m := model.Model{
		Actor: "dana", Workspace: "/w", PaneBlock: "10",
		AgentMapping: []model.AgentEntry{{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10"}, {IssueUID: "u2", ProjectID: 4, Block: "12", PaneBlock: "10"}},
	}
	m, _ = model.Update(m, model.AgentStatesMsg{States: []model.AgentState{{Block: "11", State: model.AgentWaitingInput, LastMessage: "a"}, {Block: "12", State: model.AgentWaitingInput, LastMessage: "b"}}})
	return m
}

// Quit sends u2's clear at once and u1's after u1's raise returns, and returns when both finish.
func TestQuitClearsEachIssueAfterItsOwnRaise(t *testing.T) {
	f := newFakeWrites("raise u1")
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	m := quitModel(t)
	// u2's raise has already returned; only u1's is out.
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	quit := make(chan struct{})
	go func() {
		quitAgentAttention(m, f.run, &chains, time.Minute)
		close(quit)
	}()
	f.expect(t, "clear u2")
	select {
	case <-quit:
		t.Fatal("quit returned with u1's raise out")
	default:
	}
	f.let("raise u1")
	f.expect(t, "clear u1")
	<-quit
}

// A raise that never returns leaves quit waiting only to the deadline and no goroutine blocked on the results channel.
func TestQuitReturnsAtTheDeadlineWhenARaiseNeverReturns(t *testing.T) {
	f := newFakeWrites("raise u1")
	var chains writeChains
	results, ended := make(chan model.Msg), make(chan struct{}) // unbuffered, never read
	m := quitModel(t)
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	quitAgentAttention(m, f.run, &chains, 20*time.Millisecond)
	f.expect(t, "clear u2")
	f.expectNone(t, "u1's raise never returned")
	// The raise finally returns after the Pane left: its answer must not block on results once the loop has ended.
	close(ended)
	f.let("raise u1")
	paneCommands.Wait()
}

// The quit clear of an Issue whose first raise is still out is sent as the sender kata wrote on that raise.
func TestQuitClearTakesTheSenderOfTheRaiseStillOut(t *testing.T) {
	f := newFakeWrites("raise u1")
	f.from = "account"
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	m := quitModel(t)
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	go f.let("raise u1")
	quitAgentAttention(m, f.run, &chains, time.Minute)
	var got model.ClearAgentAttention
	for len(f.ran) > 0 {
		if c, ok := (<-f.ran).(model.ClearAgentAttention); ok && c.UID == "u1" {
			got = c
		}
	}
	if got.From != "account" {
		t.Fatalf("the quit clear for u1 was sent as %q, want %q", got.From, "account")
	}
}

// A write queued behind another whose daemon connection is no longer current when its turn comes is not run.
func TestAQueuedWriteForAnOldConnectionIsNotRun(t *testing.T) {
	f := newFakeWrites("raise u1")
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	paneCommands.Wait()
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	startWrite(&chains, context.Background(), f, model.ClearAgentAttention{UID: "u1"}, results, ended)
	f.connection.Store(1) // the Pane switched daemons
	f.let("raise u1")
	paneCommands.Wait()
	f.expectNone(t, "its connection was old")
}

// Quit returns only once the clear it started has returned, which the deadline cancels.
func TestQuitWaitsForAStartedClearToEndAtTheDeadline(t *testing.T) {
	var chains writeChains
	var running atomic.Int32
	run := func(ctx context.Context, _ model.Cmd, out chan<- model.Msg) {
		running.Add(1)
		defer running.Add(-1)
		<-ctx.Done()
	}
	quitAgentAttention(quitModel(t), run, &chains, 20*time.Millisecond)
	if n := running.Load(); n != 0 {
		t.Fatalf("%d clears still running after quit returned", n)
	}
}
