package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The interrupt is raised as Connect's last write goes out, so it is not yet heard when Connect returns.
func TestAnInterruptAsTheStartConnectsIsNotLost(t *testing.T) {
	clearTerminalEnv(t)
	own := make(chan os.Signal, 1)
	signal.Notify(own, os.Interrupt)
	defer signal.Stop(own)
	out := &ternOutput{}
	opts, w, _ := pipeOptions(t, out)
	out.onHello = func() { typeInto(t, w, helloReply) }
	out.onModes = func() {
		// Sent to this thread it is handled before the call returns, as far as the runtime's queue, not yet to its listeners.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := unix.Tgkill(os.Getpid(), unix.Gettid(), unix.SIGINT); err != nil {
			t.Error(err)
		}
	}
	session, err := connectTern(context.Background(), opts, true)
	if !errors.Is(err, errCtrlC) {
		if session != nil {
			session.Close()
		}
		t.Fatalf("err = %v, want errCtrlC", err)
	}
}

// An interrupt still waiting when the listening stops, behind one being handled, is heard too. Which of the two the listening
// goroutine takes first is chance, hence the rounds.
func TestStoppingToListenHearsWhatIsStillWaiting(t *testing.T) {
	own := make(chan os.Signal, 1)
	signal.Notify(own, os.Interrupt)
	defer signal.Stop(own)
	raise := func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := unix.Tgkill(os.Getpid(), unix.Gettid(), unix.SIGINT); err != nil {
			t.Fatal(err)
		}
	}
	for round := range 20 {
		entered, release, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
		pressed := 0
		stop := hearInterrupts(func() {
			if pressed++; pressed == 1 {
				close(entered)
				<-release
			}
		})
		raise()
		<-entered
		raise()
		go func() {
			defer close(stopped)
			stop()
		}()
		// Lets the stop get as far as waiting for the handler; releasing earlier only makes the round prove less.
		time.Sleep(10 * time.Millisecond)
		close(release)
		<-stopped
		if pressed != 2 {
			t.Fatalf("round %d: heard %d of 2 interrupts", round, pressed)
		}
	}
}
