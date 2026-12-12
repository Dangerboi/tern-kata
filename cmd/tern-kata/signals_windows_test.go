//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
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
	cmd.Env = append(os.Environ(), gateChildEnv+"=1")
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
	gate := &handoffGate{ignored: paneInterrupt}
	ctx, _, stop := withGatedSignals(context.Background(), gate, os.Interrupt)
	defer stop()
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
	select {
	case <-ctx.Done():
		os.Stderr.WriteString("Ctrl+Break during the hand-off stopped the Pane\n")
		return 1
	case <-time.After(time.Second):
	}

	release()
	if code := send(); code != 0 {
		return code
	}
	select {
	case <-ctx.Done():
		return 0
	case <-time.After(5 * time.Second):
		os.Stderr.WriteString("Ctrl+Break after the hand-off did not stop the Pane\n")
		return 1
	}
}
