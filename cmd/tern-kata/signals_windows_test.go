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
	// The clock is frozen at base plus offset, so load cannot age the grace; the test moves it.
	base := time.Now()
	var offset atomic.Int64
	gate := &handoffGate{ignored: paneInterrupt, now: func() time.Time { return base.Add(time.Duration(offset.Load())) }}
	// waitDropped waits until the gate itself has dropped n signals: its decision, not a guessed delay.
	waitDropped := func(n int64) bool {
		deadline := time.After(10 * time.Second)
		for gate.dropped.Load() < n {
			select {
			case <-deadline:
				return false
			case <-time.After(5 * time.Millisecond):
			}
		}
		return true
	}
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
	if !waitDropped(1) {
		os.Stderr.WriteString("the gate never dropped the Ctrl+Break during the hand-off\n")
		return 1
	}
	if ctx.Err() != nil {
		os.Stderr.WriteString("Ctrl+Break during the hand-off stopped the Pane\n")
		return 1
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
	if !waitDropped(2) {
		os.Stderr.WriteString("the gate did not drop the Ctrl+Break within the grace\n")
		return 1
	}
	if ctx.Err() != nil {
		os.Stderr.WriteString("Ctrl+Break within the grace after the hand-off stopped the Pane\n")
		return 1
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
