//go:build !windows

package hc

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestResultFIFORefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	if _, _, err := ReadResult(path, "r", "", 1); err == nil {
		t.Fatal("fifo accepted")
	}
}
