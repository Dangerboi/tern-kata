package codexagent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func rolloutFile(t *testing.T, dir, name, thread string, written time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	meta := `{"type":"session_meta","payload":{"id":"` + thread + `","source":"cli"}}` + "\n"
	if err := os.WriteFile(path, []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	return path
}

// After /resume to an older thread the one just left, with its newer name, stays open.
func TestTheThreadIsTheOneWrittenLastOfTheNearestProcess(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	older := rolloutFile(t, dir, "rollout-2026-01-01.jsonl", "resumed", now)
	left := rolloutFile(t, dir, "rollout-2026-02-01.jsonl", "left", now.Add(-time.Minute))
	nested := rolloutFile(t, dir, "rollout-2026-03-01.jsonl", "nested", now.Add(time.Minute))
	files := map[int][]string{2: {left, older}, 3: {nested}}
	children := map[int][]int{1: {2}, 2: {3}}
	if thread, rollout := nearestThread(1, children, func(pid int) []string { return files[pid] }, &openings{}); thread != "resumed" || rollout != older {
		t.Errorf("thread %q in %q", thread, rollout)
	}
}

// After /resume or /new nothing is written to the thread moved to yet, and the one left was written last.
func TestAThreadOpenedSinceTheLastLookIsTheOneMovedTo(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	left := rolloutFile(t, dir, "rollout-2026-02-01.jsonl", "left", now.Add(-time.Minute))
	moved := rolloutFile(t, dir, "rollout-2026-01-01.jsonl", "moved to", now.Add(-time.Hour))
	held := &openings{}
	files := []string{left}
	look := func() string {
		thread, _ := nearestThread(1, nil, func(int) []string { return files }, held)
		return thread
	}
	look()
	// One held for a moment, as a list of sessions may, is not moved to.
	files = []string{left, moved}
	if thread := look(); thread != "left" {
		t.Errorf("thread %q while one was first held", thread)
	}
	files = []string{left}
	look()
	// Nor is the same one found open again at one later look.
	files = []string{left, moved}
	if thread := look(); thread != "left" {
		t.Errorf("thread %q when it was opened again", thread)
	}
	if thread := look(); thread != "moved to" {
		t.Errorf("thread %q", thread)
	}
	// The one left is written again, by a turn that goes on there.
	if err := os.Chtimes(left, now.Add(time.Minute), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if thread := look(); thread != "left" {
		t.Errorf("thread %q after it was written", thread)
	}
}
