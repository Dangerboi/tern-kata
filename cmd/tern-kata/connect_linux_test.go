package main

import (
	"os"
	"os/signal"
	"runtime"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/resume"
	"golang.org/x/sys/unix"
)

// raiseInterrupt sends SIGINT to this thread, where it is handled before the call returns: a process that does not catch it
// is gone, and one that does has it in the runtime's queue, not yet with its listeners.
func raiseInterrupt(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Tgkill(os.Getpid(), unix.Gettid(), unix.SIGINT); err != nil {
		t.Error(err)
	}
}

// flow stops the terminal's output, so that a write to it blocks, or starts it again.
func flow(t *testing.T, terminal *os.File, action int) {
	t.Helper()
	if err := unix.IoctlSetInt(int(terminal.Fd()), unix.TCXONC, action); err != nil {
		t.Fatal(err)
	}
}

// Ctrl+C held or repeated at a start: what the first press ended still has its record to clear and its exit to make, with
// the terminal no longer raw, where the next press is SIGINT.
func TestRepeatedCtrlCAtTheStartStillEndsItCleanly(t *testing.T) {
	if !inChild(t) {
		return
	}
	master, slave := panePty(t)
	records, terminal := openPty(t)
	t.Setenv("OSC7577_TOKEN", "abcdefghijklmnopqrstuv")
	reporter := resume.New(terminal)
	// Holds the record's write until the output starts again.
	flow(t, terminal, unix.TCOOFF)
	done := startRunPlan(reporter)
	readUntil(t, master, helloSent)
	typeInto(t, master, "\x03\x03\x03")
	// The terminal is cooked again once the start has closed its session.
	for deadline := time.Now().Add(ctrlCGrace + 5*time.Second); ; time.Sleep(time.Millisecond) {
		mode, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}
		if mode.Lflag&unix.ICANON != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the start did not end")
		}
	}
	for range 3 {
		raiseInterrupt(t)
	}
	select {
	case err := <-done:
		t.Fatalf("runPlan ended with its record unwritten: %v", err)
	default:
	}
	flow(t, terminal, unix.TCOON)
	readUntil(t, records, "clear=1")
	ended(t, done, time.Second)
	// Until the process has exited.
	raiseInterrupt(t)
}

// An interrupt raised just before the Pane is drawn has not reached the channel yet, and still ends the start.
func TestAnInterruptOnItsWayIsNotLostAsTheStartIsDrawn(t *testing.T) {
	// Keeps SIGINT caught once stopHearing has given its channel back.
	own := make(chan os.Signal, 1)
	signal.Notify(own, os.Interrupt)
	defer signal.Stop(own)
	for round := range 50 {
		interrupts := startInterrupts(t)
		raiseInterrupt(t)
		if !stopHearing(interrupts) {
			t.Fatalf("round %d: the interrupt was lost", round)
		}
	}
}
