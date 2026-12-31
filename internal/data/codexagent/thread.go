package codexagent

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// newestThread is the thread, and its session file, of the newest conversation among the session files a process tree holds open. Codex keeps the one
// it left with /new open too, and the file's name begins with when it was made.
func newestThread(paths []string) (thread, rollout string) {
	newest := ""
	for _, p := range paths {
		if base := filepath.Base(p); isRollout(p) && base > newest {
			if id := threadOf(p); id != "" {
				thread, rollout, newest = id, p, base
			}
		}
	}
	return thread, rollout
}
