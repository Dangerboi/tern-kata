//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHCEnvFileIsReadAndRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc-env.json")
	if err := os.WriteFile(path, []byte(`{"B":"2","A":"x=y"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := readHCEnvFile(path)
	if err != nil || !slices.Equal(env, []string{"A=x=y", "B=2"}) {
		t.Fatalf("got %v, %v", env, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("env file kept")
	}
}

func TestHCEnvFileRefusals(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	loose := write("loose.json", `{}`, 0o644)
	bad := write("bad.json", `{"A":1}`, 0o600)
	name := write("name.json", `{"A=B":"1"}`, 0o600)
	real := write("real.json", `{}`, 0o600)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{loose, bad, name, link, filepath.Join(dir, "missing.json")} {
		if _, err := readHCEnvFile(p); err == nil {
			t.Errorf("%s accepted", filepath.Base(p))
		}
	}
	if _, err := os.Lstat(loose); err != nil {
		t.Fatal("a refused file was removed")
	}
}

func TestHCExecNeedsAbsoluteCommand(t *testing.T) {
	if err := runHCExec("/nonexistent", []string{"codex"}); err == nil {
		t.Fatal("relative argv[0] accepted")
	}
}

func TestHCMergeEnv(t *testing.T) {
	got := mergeHCEnv(
		[]string{"TERM=xterm", "HC_TERMINAL_ID=7", "PWD=/w", "SECRET=s", "KATA_AUTH_TOKEN=t", "TERM_PROGRAM=hc", "OSC7577_TOKEN=o", "PATH=/server"},
		[]string{"PATH=/job", "HC_TERMINAL_ID=file", "A=x=y"},
	)
	want := []string{"A=x=y", "HC_TERMINAL_ID=file", "OSC7577_TOKEN=o", "PATH=/job", "PWD=/w", "TERM=xterm", "TERM_PROGRAM=hc"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}
