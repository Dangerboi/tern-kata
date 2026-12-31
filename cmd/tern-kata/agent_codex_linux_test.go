package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
)

// Codex can end while a message is still being queued for it, which the wrapper waits for: a signal must end that wait, since
// there is no Codex left to hand it to.
func TestASignalEndsTheWaitAfterCodexHasEnded(t *testing.T) {
	if dir := os.Getenv("TEST_CODEX_WRAPPER"); dir != "" {
		codex := filepath.Join(dir, "codex")
		_ = runCodex(LaunchPlan{Operands: []string{codex, "resume", "t1"}}, os.Environ(), filepath.Join(dir, "prompt-a.md"))
		return
	}
	dir := t.TempDir()
	for name, content := range map[string]string{
		"codex": `#!/bin/sh
cd "$(dirname "$0")"
[ "$1" = queue ] && { touch queuing; exec sleep 20; }
while [ ! -e queuing ]; do sleep 0.05; done
touch ended
`,
		"prompt-a.md":                          "",
		"prompt-a.md" + codexagent.StateSuffix: `{"thread":"t1","outbox":[{"text":"waits"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	wrapper := exec.Command(os.Args[0], "-test.run=^TestASignalEndsTheWaitAfterCodexHasEnded$")
	wrapper.Env = append(os.Environ(), "TEST_CODEX_WRAPPER="+dir)
	// A group of its own, so that the queue command left behind can be ended with it.
	wrapper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := wrapper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-wrapper.Process.Pid, syscall.SIGKILL) })
	for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ended")); err == nil {
			break
		}
		if time.Since(start) > 15*time.Second {
			t.Fatal("Codex never ran the queue command")
		}
	}
	done := make(chan struct{})
	go func() { _ = wrapper.Wait(); close(done) }()
	// The wrapper has to see Codex gone first.
	time.Sleep(500 * time.Millisecond)
	if err := wrapper.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the signal did not end the wrapper")
	}
}
