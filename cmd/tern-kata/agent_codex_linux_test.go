package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
)

// endedWrapper starts the wrapper over a stand-in Codex that ends while `codex queue` runs queue, which the wrapper waits for,
// and returns the wrapper and its state folder once the wrapper has seen Codex gone.
func endedWrapper(t *testing.T, queue string) (*exec.Cmd, string, <-chan struct{}) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"codex": `#!/bin/sh
cd "$(dirname "$0")"
[ "$1" = queue ] && { echo $$ >queue.pid; touch queuing; ` + queue + `; }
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
	wrapper := exec.Command(os.Args[0], "-test.run=^TestCodexWrapperStandIn$")
	wrapper.Env = append(os.Environ(), "TEST_CODEX_WRAPPER="+dir)
	// A group of its own, so that a signal reaches it as a terminal's does: the whole group.
	wrapper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := wrapper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-wrapper.Process.Pid, syscall.SIGKILL)
		if raw, err := os.ReadFile(filepath.Join(dir, "queue.pid")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 1 {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	})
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
	time.Sleep(time.Second)
	return wrapper, dir, done
}

// TestCodexWrapperStandIn is the wrapper process of endedWrapper.
func TestCodexWrapperStandIn(t *testing.T) {
	if dir := os.Getenv("TEST_CODEX_WRAPPER"); dir != "" {
		codex := filepath.Join(dir, "codex")
		_ = runCodex(LaunchPlan{Operands: []string{codex, "resume", "t1"}}, os.Environ(), filepath.Join(dir, "prompt-a.md"))
	}
}

func TestASignalAfterCodexHasEndedLetsTheQueuedMessageBeRecorded(t *testing.T) {
	wrapper, dir, done := endedWrapper(t, "exec sleep 3")
	if err := syscall.Kill(-wrapper.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the wrapper did not end")
	}
	if left := codexagent.LoadState(filepath.Join(dir, "prompt-a.md")).Outbox; len(left) != 0 {
		t.Errorf("the message Codex was handed is still to be queued: %+v", left)
	}
}

func TestASecondSignalEndsTheWaitAfterCodexHasEnded(t *testing.T) {
	wrapper, _, done := endedWrapper(t, "exec sleep 20")
	for range 2 {
		if err := syscall.Kill(-wrapper.Process.Pid, syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the signals did not end the wrapper")
	}
}
