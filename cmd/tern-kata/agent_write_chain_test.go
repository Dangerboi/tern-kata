package main

import (
	"context"
	"errors"
	"slices"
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
	// from is the sender a raise answers with, written the words it says it sent in place of the command's, fails the error
	// it answers with; ran records the commands run.
	from    string
	written string
	fails   error
	ran     chan model.Cmd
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
	conn, _ := agentWriteConnection(cmd)
	answer := model.AgentAttentionWritten{UID: k, Connection: conn}
	if isRaise {
		answer.From, answer.Written, answer.Err = f.from, f.written, f.fails
	}
	out <- answer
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
	chains.start(ctx, uid, cmd, f.run, results, ended)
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

func agentWriteConnection(cmd model.Cmd) (int, bool) {
	_, connection, ok := agentWriteOf(cmd)
	return connection, ok
}

// The quit clear of an Issue whose raise answered, though the loop never stepped the answer, is sent as the sender kata wrote.
func TestQuitClearTakesTheSenderOfARaiseTheLoopNeverStepped(t *testing.T) {
	f := newFakeWrites()
	f.from = "account"
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	<-results // the answer reached the loop's channel, which the Pane never reads again
	quitAgentAttention(quitModel(t), f.run, &chains, time.Minute)
	if got := sentClear(f, "u1").From; got != "account" {
		t.Fatalf("the quit clear for u1 was sent as %q, want %q", got, "account")
	}
}

// A sender kata reported on another daemon connection is not the clear's.
func TestQuitClearIgnoresTheSenderFromAnotherConnection(t *testing.T) {
	f := newFakeWrites()
	f.from = "account"
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1", Connection: 1}, results, ended)
	<-results
	quitAgentAttention(quitModel(t), f.run, &chains, time.Minute)
	sent := sentClear(f, "u1")
	if sent.UID != "u1" {
		t.Fatal("no clear for u1 was sent")
	}
	if got := sent.From; got == "account" {
		t.Fatalf("the quit clear took the sender %q of another connection", got)
	}
}

const approvalWords = "waiting for approval: bash"

// The clear queued behind a raise is built before the raise answers, so it has to take the words the raise really sent, also
// when kata reported a failure for a write that may have landed.
func TestAClearBehindARaiseTakesTheWordsTheRaiseSent(t *testing.T) {
	for name, fails := range map[string]error{"answered": nil, "failed": errors.New("timed out")} {
		f := newFakeWrites("raise u1")
		f.written, f.fails = approvalWords, fails
		var chains writeChains
		results, ended := make(chan model.Msg, 8), make(chan struct{})
		startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
		f.expect(t, "raise u1")
		startWrite(&chains, context.Background(), f, model.ClearAgentAttention{UID: "u1", Messages: []string{"a"}}, results, ended)
		f.let("raise u1")
		<-results
		<-results
		close(ended)
		if got := sentClear(f, "u1").Messages; !slices.Equal(got, []string{"a", approvalWords}) {
			t.Errorf("%s: the clear takes %q", name, got)
		}
	}
}

func TestQuitClearTakesTheWordsOfARaiseStillOut(t *testing.T) {
	f := newFakeWrites("raise u1")
	f.written = approvalWords
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	f.expect(t, "raise u1")
	quit := make(chan struct{})
	go func() {
		quitAgentAttention(quitModel(t), f.run, &chains, time.Minute)
		close(quit)
	}()
	f.expect(t, "clear u2")
	f.let("raise u1")
	<-quit
	if got := sentClear(f, "u1").Messages; !slices.Contains(got, approvalWords) {
		t.Fatalf("the quit clear for u1 takes %q", got)
	}
}

// A request raised on a daemon the Pane has left is cleared later from agents.json, which needs the words too.
func TestQuitKeepsTheSentWordsInAHeldClear(t *testing.T) {
	f := newFakeWrites()
	f.written = approvalWords
	var chains writeChains
	results, ended := make(chan model.Msg, 8), make(chan struct{})
	defer close(ended)
	m := model.Model{Actor: "dana", Workspace: "/w", PaneBlock: "10", Daemon: model.Daemon{UID: "A"},
		AgentMapping: []model.AgentEntry{{IssueUID: "u1", ProjectID: 3, Block: "11", PaneBlock: "10"}}}
	m, _ = model.Update(m, model.AgentStatesMsg{States: []model.AgentState{{Block: "11", State: model.AgentWaitingInput, LastMessage: "a"}}})
	startWrite(&chains, context.Background(), f, model.RaiseAgentAttention{UID: "u1"}, results, ended)
	<-results
	m.Daemon.UID = "B"
	quitAgentAttention(m, f.run, &chains, time.Minute)
	for len(f.ran) > 0 {
		if held, ok := (<-f.ran).(model.HoldAgentClears); ok {
			if len(held.Clears) != 1 || !slices.Contains(held.Clears[0].Messages, approvalWords) {
				t.Fatalf("held clears %+v", held.Clears)
			}
			return
		}
	}
	t.Fatal("no held clear was written")
}

func sentClear(f *fakeWrites, uid string) (got model.ClearAgentAttention) {
	for len(f.ran) > 0 {
		if c, ok := (<-f.ran).(model.ClearAgentAttention); ok && c.UID == uid {
			got = c
		}
	}
	return got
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
