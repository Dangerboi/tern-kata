package codexagent

import (
	"bytes"
	"encoding/json"
	"os"
)

// StateSuffix names the file beside an agent's prompt file that keeps what a later run of the agent needs: its thread, the slot
// values already taken for it, what still waits to be queued and how far the event stream was read.
const StateSuffix = ".codex"

// State is what the file holds.
type State struct {
	Thread string `json:"thread,omitempty"`
	// Rollout is the thread's session file, which the Pane reads a provider's refusal from.
	Rollout   string            `json:"rollout,omitempty"`
	Cursor    int64             `json:"cursor,omitempty"`
	Delivered map[string]Record `json:"delivered,omitempty"`
	// Outbox is what Codex has not taken yet; it is saved with Delivered and Cursor, which already count it as heard.
	Outbox []Message `json:"outbox,omitempty"`
	// Undeliverable counts the messages set aside because Codex could not be handed them.
	Undeliverable int `json:"undeliverable,omitempty"`
}

// LoadState reads the state of the agent whose prompt file is promptFile; an agent without one has the zero State.
func LoadState(promptFile string) State {
	var s State
	if b, err := os.ReadFile(promptFile + StateSuffix); err == nil && json.Unmarshal(b, &s) != nil {
		s = State{}
	}
	if s.Delivered == nil {
		s.Delivered = map[string]Record{}
	}
	return s
}

func (s State) save(promptFile string) {
	b, err := json.Marshal(s)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(promptFile + StateSuffix); err == nil && bytes.Equal(old, b) {
		return
	}
	// A temporary file renamed over the old one, so that a kill cannot leave half a state.
	temp := promptFile + StateSuffix + ".tmp"
	if os.WriteFile(temp, b, 0o600) == nil && os.Rename(temp, promptFile+StateSuffix) != nil {
		_ = os.Remove(temp)
	}
}
