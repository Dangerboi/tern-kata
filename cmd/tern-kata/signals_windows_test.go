//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	gateChildEnv   = "TERN_KATA_GATE_CHILD"
	childNoConsole = 77
)

// TestConsoleBreakIsDroppedWhileTheGateIsHeld sends a real Ctrl+Break through os/signal: the child holds the Pane's gate and must
// ignore it, then releases the gate and must stop on the next one.
func TestConsoleBreakIsDroppedWhileTheGateIsHeld(t *testing.T) {
	if os.Getenv(gateChildEnv) == "1" {
		os.Exit(gateChild())
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestConsoleBreakIsDroppedWhileTheGateIsHeld$")
	// The child leaves through os.Exit, which skips TestMain's cleanup of its temp dir.
	tmp := t.TempDir()
	cmd.Env = append(os.Environ(), gateChildEnv+"=1", "TMP="+tmp, "TEMP="+tmp)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == childNoConsole {
		t.Skipf("no console to send a ctrl event to: %s", out)
	}
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
}

func gateChild() int {
	var offset atomic.Int64 // added to the clock, so the grace passes without waiting
	gate := &handoffGate{ignored: paneInterrupt, now: func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }}
	ctx, _, stop := withGatedSignals(context.Background(), gate, os.Interrupt)
	defer stop()
	seen := make(chan os.Signal, 4)
	signal.Notify(seen, os.Interrupt)
	defer signal.Stop(seen)
	send := func() int {
		if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(os.Getpid())); err != nil {
			os.Stderr.WriteString("GenerateConsoleCtrlEvent: " + err.Error() + "\n")
			return childNoConsole
		}
		return 0
	}

	release := gate.hold()
	if code := send(); code != 0 {
		return code
	}
	// Wait for the event to arrive, so the drop is proven and not a race with delivery.
	select {
	case <-seen:
	case <-time.After(10 * time.Second):
		os.Stderr.WriteString("the first Ctrl+Break never reached the process\n")
		return 1
	}
	select {
	case <-ctx.Done():
		os.Stderr.WriteString("Ctrl+Break during the hand-off stopped the Pane\n")
		return 1
	case <-time.After(200 * time.Millisecond): // the gate's goroutine saw the same event; give it time to wrongly stop
	}

	release()
	if send() != 0 {
		os.Stderr.WriteString("the second Ctrl+Break could not be sent, though the first was\n")
		return 1
	}
	// An interrupt that arrives just after the release is still the editor's.
	select {
	case <-seen:
	case <-time.After(10 * time.Second):
		os.Stderr.WriteString("the second Ctrl+Break never reached the process\n")
		return 1
	}
	select {
	case <-ctx.Done():
		os.Stderr.WriteString("Ctrl+Break within the grace after the hand-off stopped the Pane\n")
		return 1
	case <-time.After(200 * time.Millisecond):
	}

	offset.Store(int64(2 * handoffGrace))
	if send() != 0 {
		os.Stderr.WriteString("the third Ctrl+Break could not be sent\n")
		return 1
	}
	select {
	case <-ctx.Done():
		return 0
	case <-time.After(10 * time.Second):
		os.Stderr.WriteString("Ctrl+Break after the hand-off did not stop the Pane\n")
		return 1
	}
}
