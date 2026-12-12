package main

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestAnInterruptDuringAHandoffDoesNotStopThePane(t *testing.T) {
	gate := &handoffGate{ignored: []os.Signal{os.Interrupt}}
	arrived := make(chan os.Signal, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	release := gate.hold()
	arrived <- os.Interrupt
	if s := firstStop(ctx, arrived, gate); s != nil {
		t.Fatalf("interrupt during the hand-off stopped the Pane: %v", s)
	}

	release()
	release() // a second release must not unbalance the gate
	gate.now = func() time.Time { return time.Now().Add(2 * handoffGrace) }
	arrived <- os.Interrupt
	if s := firstStop(context.Background(), arrived, gate); s != os.Interrupt {
		t.Fatalf("interrupt after the hand-off: %v, want it to stop the Pane", s)
	}
}

func TestAHandoffThatEndedInAnErrorStillRestoresTheStop(t *testing.T) {
	gate, clock := graceGate()
	func() {
		release := gate.hold()
		defer release()
	}()
	clock.t = clock.t.Add(handoffGrace)
	if gate.drops(os.Interrupt) {
		t.Fatal("the gate still drops interrupts after the hand-off returned")
	}
}

func TestAHandoffOnlyDropsItsIgnoredSignals(t *testing.T) {
	gate := &handoffGate{ignored: []os.Signal{os.Interrupt}}
	defer gate.hold()()
	if gate.drops(syscall.SIGTERM) {
		t.Fatal("a terminate was dropped during the hand-off")
	}
	var none *handoffGate
	if none.drops(os.Interrupt) {
		t.Fatal("a nil gate dropped a signal")
	}
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func graceGate() (*handoffGate, *fakeClock) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	return &handoffGate{ignored: []os.Signal{os.Interrupt}, now: c.now}, c
}

func TestTheGateKeepsDroppingInterruptsForAGraceAfterTheRelease(t *testing.T) {
	gate, clock := graceGate()
	release := gate.hold()
	clock.t = clock.t.Add(time.Hour) // a long hand-off: the grace counts from the release
	if !gate.drops(os.Interrupt) {
		t.Fatal("interrupt not dropped while held")
	}
	release()
	clock.t = clock.t.Add(handoffGrace - time.Millisecond)
	if !gate.drops(os.Interrupt) {
		t.Fatal("interrupt within the grace after the release was passed")
	}
	if gate.drops(syscall.SIGTERM) {
		t.Fatal("a terminate was dropped within the grace")
	}
	clock.t = clock.t.Add(time.Millisecond)
	if gate.drops(os.Interrupt) {
		t.Fatal("interrupt after the grace was dropped")
	}
}

func TestEachReleaseRestartsTheGrace(t *testing.T) {
	gate, clock := graceGate()
	gate.hold()()
	clock.t = clock.t.Add(handoffGrace - time.Millisecond)
	gate.hold()()
	clock.t = clock.t.Add(handoffGrace - time.Millisecond)
	if !gate.drops(os.Interrupt) {
		t.Fatal("the second release did not restart the grace")
	}
}

func TestNestedHandoffsDropUntilTheLastReleaseAndItsGrace(t *testing.T) {
	gate, clock := graceGate()
	outer := gate.hold()
	inner := gate.hold()
	inner()
	clock.t = clock.t.Add(10 * handoffGrace)
	if !gate.drops(os.Interrupt) {
		t.Fatal("dropped no more once the inner hand-off released, though the outer still holds")
	}
	outer()
	if !gate.drops(os.Interrupt) {
		t.Fatal("no grace after the last release")
	}
	clock.t = clock.t.Add(handoffGrace)
	if gate.drops(os.Interrupt) {
		t.Fatal("still dropping after the grace")
	}
}

func TestAGateNeverHeldDropsNothing(t *testing.T) {
	gate, _ := graceGate()
	if gate.drops(os.Interrupt) {
		t.Fatal("a gate never held dropped an interrupt")
	}
}
