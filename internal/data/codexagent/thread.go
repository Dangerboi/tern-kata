package codexagent

import (
	"bufio"
	"encoding/json"
	"maps"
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

// openings is when each session file was first seen held. One that Codex opens while it runs is the conversation the person
// just moved to, before anything is written to it.
type openings struct {
	since map[string]time.Time
	// looked is set once a thread was found: what is held from then on was opened since.
	looked bool
	// look counts the looks. glimpsed is the look a file opened since was first seen at: Codex can hold one open for a moment,
	// so it counts as turned to only once a later look finds it still held.
	look     int
	glimpsed map[string]int
}

// forget drops the files no look holds any more, so that one opened again counts as opened since.
func (o *openings) forget(held map[string]bool) {
	maps.DeleteFunc(o.since, func(path string, _ time.Time) bool { return !held[path] })
	maps.DeleteFunc(o.glimpsed, func(path string, _ int) bool { return !held[path] })
}

// used is when the conversation of the file at path, last written at written, was last turned to.
func (o *openings) used(path string, written time.Time) time.Time {
	first, seen := o.since[path]
	if !seen {
		if o.looked {
			at, glimpsed := o.glimpsed[path]
			if !glimpsed {
				if o.glimpsed == nil {
					o.glimpsed = map[string]int{}
				}
				o.glimpsed[path] = o.look
			}
			if !glimpsed || at == o.look {
				return written
			}
			first = time.Now()
		}
		if o.since == nil {
			o.since = map[string]time.Time{}
		}
		o.since[path] = first
	}
	if first.After(written) {
		return first
	}
	return written
}

// newestThread is the thread, and its session file, of the conversation turned to last among the session files at paths: written
// to, or opened. Codex keeps the one it left with /new or /resume open too, and the one a person is in is the one it writes,
// however old it is. Two of the same time go by the name, which begins with when the file was made.
func newestThread(paths []string, held *openings) (thread, rollout string) {
	var last time.Time
	for _, p := range paths {
		if !isRollout(p) {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		at := held.used(p, info.ModTime())
		if thread != "" && (at.Before(last) || at.Equal(last) && filepath.Base(p) < filepath.Base(rollout)) {
			continue
		}
		if id := threadOf(p); id != "" {
			thread, rollout, last = id, p, at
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
func nearestThread[P comparable](root P, children map[P][]P, open func(P) []string, held *openings) (thread, rollout string) {
	held.look++
	all := map[string]bool{}
	for level := []P{root}; len(level) > 0; {
		var paths []string
		var next []P
		for _, id := range level {
			paths = append(paths, open(id)...)
			next = append(next, children[id]...)
		}
		for _, p := range paths {
			all[p] = true
		}
		if thread, rollout := newestThread(paths, held); thread != "" {
			held.looked = true
			held.forget(all)
			return thread, rollout
		}
		level = next
	}
	return "", ""
}
