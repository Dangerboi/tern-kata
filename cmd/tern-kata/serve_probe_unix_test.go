//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The real probe takes a program that prints "tern-kata <version>" and exits 0, and nothing else.
func TestServeProbeRunsTheBinary(t *testing.T) {
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		script string
		want   bool
	}{
		"names a version":  {"#!/bin/sh\necho tern-kata v1.2.3\n", true},
		"garbage":          {"#!/bin/sh\necho hello there\n", false},
		"another program":  {"#!/bin/sh\necho kata v1.2.3\n", false},
		"fails after text": {"#!/bin/sh\necho tern-kata v1.2.3\nexit 3\n", false},
	} {
		path := filepath.Join(dir, "stub")
		if err := os.WriteFile(path+name[:1], []byte(tc.script), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := serveProbe(context.Background(), path+name[:1]); got != tc.want {
			t.Errorf("%s: probe = %v, want %v", name, got, tc.want)
		}
	}
	if serveProbe(context.Background(), filepath.Join(dir, "missing")) {
		t.Error("a missing file probed true")
	}
}
