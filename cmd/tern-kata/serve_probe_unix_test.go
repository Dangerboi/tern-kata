//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
		path := filepath.Join(dir, "stub-"+strings.ReplaceAll(name, " ", "-"))
		writeStub(t, path, tc.script)
		if got := serveProbe(context.Background(), path); got != tc.want {
			t.Errorf("%s: probe = %v, want %v", name, got, tc.want)
		}
	}
	if serveProbe(context.Background(), filepath.Join(dir, "missing")) {
		t.Error("a missing file probed true")
	}
}

// writeStub writes the script under a temporary name, closes it, and renames it into place, so no open writer holds the file
// when it runs (exec fails with ETXTBSY on one).
func writeStub(t *testing.T, path, script string) {
	t.Helper()
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(script); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}
