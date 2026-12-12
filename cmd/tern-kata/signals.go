package main

import (
	"context"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
)

var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// paneStopSignals end the Pane: a terminate or a hangup, as when its terminal goes, and on Windows an interrupt (paneInterrupt).
// Ctrl+c reaches the Pane as a key. An editor the Pane hands the terminal to gets its own, and on Windows paneGate drops the
// interrupt the Pane receives meanwhile.
var paneStopSignals = append([]os.Signal{syscall.SIGTERM, syscall.SIGHUP}, paneInterrupt...)

// handoffGate drops the ignored signals while a hand-off holds it, so a console event meant for the program the Pane gave the
// terminal to does not end the Pane. A nil gate drops nothing.
type handoffGate struct {
	ignored []os.Signal
	held    atomic.Int32
}

// paneGate gates the Pane's stop signals while $EDITOR has the terminal; paneInterrupt is empty on Unix, so there it drops nothing.
var paneGate = &handoffGate{ignored: paneInterrupt}

// hold starts dropping the ignored signals until release is called.
func (g *handoffGate) hold() (release func()) {
	g.held.Add(1)
	var once sync.Once
	return func() { once.Do(func() { g.held.Add(-1) }) }
}

func (g *handoffGate) drops(s os.Signal) bool {
	if g == nil || g.held.Load() == 0 {
		return false
	}
	return slices.Contains(g.ignored, s)
}

// withSignals is parent ended by the first of signals as well; received is that signal, nil until one came, and stop
// gives the signals back to their default handling. Only the first is caught: a second one ends the process at once, so a
// command that does not wind down can still be killed with another ctrl+c.
func withSignals(parent context.Context, signals ...os.Signal) (ctx context.Context, received func() os.Signal, stop func()) {
	return withGatedSignals(parent, nil, signals...)
}

// withGatedSignals is withSignals where a signal the gate drops is swallowed and does not count as the first.
func withGatedSignals(parent context.Context, gate *handoffGate, signals ...os.Signal) (ctx context.Context, received func() os.Signal, stop func()) {
	ctx, cancel := context.WithCancel(parent)
	arrived := make(chan os.Signal, 1)
	signal.Notify(arrived, signals...)
	var got atomic.Pointer[os.Signal]
	go func() {
		s := firstStop(ctx, arrived, gate)
		// Stop before cancelling, so a second signal is no longer caught and ends the process.
		signal.Stop(arrived)
		if s != nil {
			got.Store(&s)
			cancel()
		}
	}()
	received = func() os.Signal {
		if s := got.Load(); s != nil {
			return *s
		}
		return nil
	}
	return ctx, received, func() { signal.Stop(arrived); cancel() }
}

// firstStop is the first signal of arrived the gate lets through, nil when ctx ends first.
func firstStop(ctx context.Context, arrived <-chan os.Signal, gate *handoffGate) os.Signal {
	for {
		select {
		case s := <-arrived:
			if !gate.drops(s) {
				return s
			}
		case <-ctx.Done():
			return nil
		}
	}
}

type interrupted struct {
	signal os.Signal
	err    error
}

func (e interrupted) Error() string {
	if e.err == nil {
		return e.signal.String()
	}
	return e.signal.String() + ": " + e.err.Error()
}

func (e interrupted) Unwrap() error { return e.err }

func (e interrupted) status() int {
	if s, ok := e.signal.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 1
}
