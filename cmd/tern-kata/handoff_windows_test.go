package main

import (
	"os"
	"testing"

	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/sys/windows"
)

// While the Pane waits for Tern the console has to make Ctrl+C an interrupt, and once connected a key.
func TestTheConsoleKeepsProcessedInputOnlyWhileWaiting(t *testing.T) {
	file, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no console: %v", err)
	}
	defer file.Close()
	console := windows.Handle(file.Fd())
	mode := func() uint32 {
		var m uint32
		if err := windows.GetConsoleMode(console, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := mode()
	restore, err := rawWhileWaiting(console)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restore() }()
	if m := mode(); m&windows.ENABLE_PROCESSED_INPUT == 0 || m&windows.ENABLE_LINE_INPUT != 0 {
		t.Errorf("waiting: console mode %#x, want raw with processed input", m)
	}
	stdin := os.Stdin
	os.Stdin = file
	defer func() { os.Stdin = stdin }()
	if err := paneWaiting(&tern.Options{}, func() {}, func() {})(); err != nil {
		t.Fatal(err)
	}
	if m := mode(); m&windows.ENABLE_PROCESSED_INPUT != 0 {
		t.Errorf("connected: console mode %#x, want processed input off", m)
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if m := mode(); m != before {
		t.Errorf("restored: console mode %#x, want %#x", m, before)
	}
}
