package codexagent

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// isRollout tells a session file of Codex from any other open file.
func isRollout(path string) bool {
	base := filepath.Base(path)
	return strings.HasPrefix(base, "rollout-") && strings.HasSuffix(base, ".jsonl")
}

// threadOf is the thread of the session file at path when it is the conversation a person sees: a subagent's and a `codex exec`
// run by the agent's shell are not.
func threadOf(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return ""
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID     string `json:"id"`
			Source any    `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" || meta.Payload.Source != "cli" {
		return ""
	}
	return meta.Payload.ID
}

// newestThread is the thread, and its session file, of the conversation written last among the session files at paths. Codex
// keeps the one it left with /new or /resume open too, and the one a person is in is the one it writes, however old it is. Two
// written at the same time go by the name, which begins with when the file was made.
func newestThread(paths []string) (thread, rollout string) {
	var written time.Time
	for _, p := range paths {
		if !isRollout(p) {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		at := info.ModTime()
		if thread != "" && (at.Before(written) || at.Equal(written) && filepath.Base(p) < filepath.Base(rollout)) {
			continue
		}
		if id := threadOf(p); id != "" {
			thread, rollout, written = id, p, at
		}
	}
	return thread, rollout
}

// everyOpen lists the files held by root and every process below it: a subagent's session file is held by the agent's Codex.
func everyOpen[P comparable](root P, children map[P][]P, open func(P) []string) []string {
	var paths []string
	for level := []P{root}; len(level) > 0; {
		var next []P
		for _, id := range level {
			for _, p := range open(id) {
				if isRollout(p) {
					paths = append(paths, p)
				}
			}
			next = append(next, children[id]...)
		}
		level = next
	}
	return paths
}

// nearestThread walks the process tree from root a level at a time and takes the thread of the nearest processes that hold one:
// those are the agent's Codex, and one its shell started sits deeper. open lists the files a process holds.
func nearestThread[P comparable](root P, children map[P][]P, open func(P) []string) (thread, rollout string) {
	for level := []P{root}; len(level) > 0; {
		var paths []string
		var next []P
		for _, id := range level {
			paths = append(paths, open(id)...)
			next = append(next, children[id]...)
		}
		if thread, rollout := newestThread(paths); thread != "" {
			return thread, rollout
		}
		level = next
	}
	return "", ""
}
