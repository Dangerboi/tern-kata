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
	if thread, rollout := nearestThread(1, children, func(pid int) []string { return files[pid] }); thread != "resumed" || rollout != older {
		t.Errorf("thread %q in %q", thread, rollout)
	}
}
