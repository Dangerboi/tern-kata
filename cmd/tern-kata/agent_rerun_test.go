package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The kata version a launch looks up is read once, when the program is started: finding the session to continue needs none.
func TestFindingTheSessionDoesNotAskKataItsVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for kata")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kata"), []byte("#!/bin/sh\ntouch \"$(dirname \"$0\")/asked\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	reportRerun(&LaunchPlan{Operands: []string{"omp", "@" + filepath.Join(dir, "prompt.md")}}, os.Environ(), nil)
	if _, err := os.Stat(filepath.Join(dir, "asked")); err == nil {
		t.Error("kata was asked its version")
	}
}
