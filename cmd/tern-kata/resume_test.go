package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResumeProgramKeepsTheLinkItWasStartedThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "versions", "1", "tern-kata")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "tern-kata")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })

	os.Args = []string{"tern-kata"}
	if got := resumeProgram(); got != link {
		t.Errorf("bare name: %q, want the link %q", got, link)
	}
	os.Args = []string{link}
	if got := resumeProgram(); got != link {
		t.Errorf("path: %q, want the link %q", got, link)
	}
	t.Chdir(bin)
	os.Args = []string{"./tern-kata"}
	if got := resumeProgram(); got != link {
		t.Errorf("relative path: %q, want %q", got, link)
	}
	os.Args = []string{"no-such-tern-kata"}
	if got := resumeProgram(); got == "" || got == "no-such-tern-kata" {
		t.Errorf("unknown name: %q, want the executable", got)
	}
}
