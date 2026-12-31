package codexagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
)

// StateSuffix names the file beside an agent's prompt file that keeps what a later run of the agent needs: its thread, the slot
// values already taken for it, what still waits to be queued and how far the event stream was read.
const StateSuffix = ".codex"

// StateTempSuffix names the file a new state is written to before it takes the old one's place; a kill can leave it behind.
const StateTempSuffix = StateSuffix + ".tmp"

// State is what the file holds.
type State struct {
	Thread string `json:"thread,omitempty"`
	// Rollout is the thread's session file, which the Pane reads a provider's refusal from.
	Rollout   string            `json:"rollout,omitempty"`
	Cursor    int64             `json:"cursor,omitempty"`
	Delivered map[string]Record `json:"delivered,omitempty"`
	// Outbox is what Codex has not taken yet; it is saved with Delivered and Cursor, which already count it as heard.
	Outbox []Message `json:"outbox,omitempty"`
	// Refused is why Codex did not take a waiting message at the last try, "" once it takes them.
	Refused string `json:"refused,omitempty"`
	// Undeliverable counts the messages set aside because Codex could not be handed them.
	Undeliverable int `json:"undeliverable,omitempty"`
}

// continues drops the saved thread unless the line args really continues it (`resume <thread>`): a run that starts another
// conversation, or lets the person pick one, has no thread until Codex holds one.
func (s *State) continues(args []string) {
	i := slices.Index(args, "resume")
	if i < 0 || !slices.Contains(args[i+1:], s.Thread) {
		s.Thread, s.Rollout = "", ""
	}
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
	// The Pane removes the prompt file first, with this one: a save of an ending run must not bring it back.
	if _, err := os.Stat(promptFile); errors.Is(err, fs.ErrNotExist) {
		return
	}
	// A temporary file renamed over the old one, so that a kill cannot leave half a state.
	temp := promptFile + StateTempSuffix
	if os.WriteFile(temp, b, 0o600) != nil || os.Rename(temp, promptFile+StateSuffix) != nil {
		_ = os.Remove(temp)
	}
}
