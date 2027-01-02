package main

import (
	"context"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// paneStopSignals end the Pane: a terminate or a hangup, as when its terminal goes, and on Windows an interrupt (paneInterrupt).
// Ctrl+c reaches a drawn Pane as a key. Before a start is drawn its interrupt is runPlan's, which connectTern reads; from the
// editor until the Pane is back it is editInTerminal's, which drops it; the editor itself gets its own. On Windows paneGate
// keeps the interrupt from these signals while a start waits for Tern, and from the editor until handoffGrace after.
var paneStopSignals = append([]os.Signal{syscall.SIGTERM, syscall.SIGHUP}, paneInterrupt...)

// handoffGrace is how long the gate keeps dropping after its last release. On Windows the console control handler runs on a
// thread Windows creates, and Go's signal goroutine forwards the interrupt later, so an editor that exits on ctrl+c can have its
// interrupt reach the Pane after the hand-off returned. A second is long enough for a handler thread stalled by heavy load,
// and short enough that a deliberate ctrl+c right after the editor returns is a rare loss; one more press still stops the Pane.
const handoffGrace = time.Second

// handoffGate drops the ignored signals while a hand-off holds it and for handoffGrace after the last release, so a console
// event meant for the program the Pane gave the terminal to does not end the Pane. A nil gate drops nothing.
type handoffGate struct {
	ignored []os.Signal
	held    atomic.Int32
	// released is the time of the last release, nil before any. It keeps its monotonic reading, so a step of the wall clock
	// cannot lengthen or cut the grace.
	released atomic.Pointer[time.Time]
	// dropped counts the signals drops swallowed; the Windows child test waits on it.
	dropped atomic.Int64
	// now is the clock; nil means time.Now.
	now func() time.Time
}

// paneGate gates the Pane's stop signals while a start waits for Tern, and from $EDITOR getting the terminal until handoffGrace
// after the Pane is back. paneInterrupt is empty on Unix, so there it drops nothing.
var paneGate = &handoffGate{ignored: paneInterrupt}

func (g *handoffGate) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// holdWithoutGrace drops the ignored signals until release is called, and no longer.
func (g *handoffGate) holdWithoutGrace() (release func()) {
	g.held.Add(1)
	return sync.OnceFunc(func() { g.held.Add(-1) })
}

// hold starts dropping the ignored signals until release is called, and for handoffGrace after.
func (g *handoffGate) hold() (release func()) {
	g.held.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			t := g.clock()
			g.released.Store(&t)
			g.held.Add(-1)
		})
	}
}

func (g *handoffGate) drops(s os.Signal) bool {
	if g == nil || !slices.Contains(g.ignored, s) {
		return false
	}
	if g.held.Load() > 0 {
		g.dropped.Add(1)
		return true
	}
	if p := g.released.Load(); p != nil && g.clock().Sub(*p) < handoffGrace {
		g.dropped.Add(1)
		return true
	}
	return false
}

// withSignals is parent ended by the first of signals as well; received is that signal, nil until one came, and stop
// gives the signals back to their default handling, after which received also names one caught before. Only the first is
// caught: a second one ends the process at once, so a command that does not wind down can still be killed with another ctrl+c.
func withSignals(parent context.Context, signals ...os.Signal) (ctx context.Context, received func() os.Signal, stop func()) {
	return withGatedSignals(parent, nil, signals...)
}

// withGatedSignals is withSignals where a signal the gate drops is swallowed and does not count as the first.
func withGatedSignals(parent context.Context, gate *handoffGate, signals ...os.Signal) (ctx context.Context, received func() os.Signal, stop func()) {
	ctx, cancel := context.WithCancel(parent)
	arrived := make(chan os.Signal, 1)
	signal.Notify(arrived, signals...)
	var got atomic.Pointer[os.Signal]
	done := make(chan struct{})
	go func() {
		defer close(done)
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
	return ctx, received, func() { signal.Stop(arrived); cancel(); <-done }
}

// firstStop is the first signal of arrived the gate lets through, nil when ctx ends and none is waiting.
func firstStop(ctx context.Context, arrived <-chan os.Signal, gate *handoffGate) os.Signal {
	for {
		select {
		case s := <-arrived:
			if !gate.drops(s) {
				return s
			}
		case <-ctx.Done():
			// One caught before ctx ended still counts: select picks between the two at random.
			select {
			case s := <-arrived:
				if !gate.drops(s) {
					return s
				}
			default:
			}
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
