package codexagent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Codex keeps a subagent's session file and a `codex exec` one open beside the person's conversation.
func TestTheThreadIsTheNewestConversationAPersonSees(t *testing.T) {
	dir := t.TempDir()
	rollout := func(name, id, source string) string {
		path := filepath.Join(dir, name)
		line := `{"type":"session_meta","payload":{"id":"` + id + `","source":` + source + `}}` + "\n"
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	thread, _ := newestThread([]string{
		rollout("rollout-2026-01-01T10-00-00-a.jsonl", "first", `"cli"`),
		rollout("rollout-2026-01-01T11-00-00-b.jsonl", "after /new", `"cli"`),
		rollout("rollout-2026-01-01T12-00-00-c.jsonl", "subagent", `{"subagent":{}}`),
		rollout("rollout-2026-01-01T13-00-00-d.jsonl", "nested", `"exec"`),
	})
	if thread != "after /new" {
		t.Fatalf("thread %q", thread)
	}
}

// A message is kept until Codex took it, goes to the thread as one argument, and is remembered only then.
func TestAQueuedMessageIsRememberedOnlyOnceCodexTookIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the stand-in's thread is found through /proc")
	}
	dir := t.TempDir()
	rollout := filepath.Join(dir, "rollout-2026-01-01T10-00-00-a.jsonl")
	write := func(name, text string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(filepath.Base(rollout), `{"type":"session_meta","payload":{"id":"t1","source":"cli"}}`+"\n", 0o600)
	write("kata", `#!/bin/sh
[ "$1" = inbox ] && echo '{"requests":[{"ref":"me","from":"ann","message":"$(touch pwned)"}]}'
[ "$1" = events ] && sleep 60
exit 0
`, 0o700)
	// The first call is refused.
	codex := write("codex", `#!/bin/sh
cd "$(dirname "$0")"
[ -e refused ] || { touch refused; exit 1; }
printf '%s\n' "$#" "$2" "$3" >queued
`, 0o700)
	held, err := os.Open(rollout)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prompt := filepath.Join(dir, "prompt-a.md")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	saved := make(chan string, 1)
	go func() {
		defer close(done)
		Watch(ctx, Agent{Program: codex, Env: os.Environ(), PID: os.Getpid(), PromptFile: prompt, Listens: true,
			Config:     Config{Address: "ann/codex-p1", Project: "app", Ref: "app#me"},
			SaveThread: func(id string) bool { saved <- id; return true }})
	}()
	defer func() { cancel(); <-done }()
	for start := time.Now(); LoadState(prompt).Delivered["app#me"].Value == ""; time.Sleep(50 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatal("never delivered")
		}
	}
	if id := <-saved; id != "t1" {
		t.Errorf("saved thread %q", id)
	}
	queued, err := os.ReadFile(filepath.Join(dir, "queued"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(string(queued), "\n"); lines[0] != "3" || lines[1] != "--thread=t1" || !strings.HasPrefix(lines[2], "--message=Message from ann") {
		t.Errorf("codex was called with %q", queued)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Error("the message was read by a shell")
	}
}
