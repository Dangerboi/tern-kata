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
	arrived <- os.Interrupt
	if s := firstStop(context.Background(), arrived, gate); s != os.Interrupt {
		t.Fatalf("interrupt after the hand-off: %v, want it to stop the Pane", s)
	}
}

func TestAHandoffThatEndedInAnErrorStillRestoresTheStop(t *testing.T) {
	gate := &handoffGate{ignored: []os.Signal{os.Interrupt}}
	func() {
		release := gate.hold()
		defer release()
	}()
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
