package codexagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/filetail"
)

// rolloutTail is how much of a session file's end is read for how its last turn went.
const rolloutTail = 256 << 10

// Turn is the last turn event a session file records.
type Turn struct {
	// Event is task_started, turn_aborted or task_complete, "" without one.
	Event string
	// ID is the turn's, "" when the event names none.
	ID string
	// Status and Message are what a completed turn failed with, Message "" for one that did not fail.
	Status  int
	Message string
}

// LastTurn is the last turn of the session file at rollout; a missing file has none. A turn the provider refused ends with the
// reason, and nothing else records it.
func LastTurn(rollout string) (Turn, error) {
	if rollout == "" {
		return Turn{}, nil
	}
	tail, err := filetail.Read(rollout, rolloutTail)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return Turn{}, err
	}
	for _, line := range slices.Backward(bytes.Split(tail, []byte("\n"))) {
		var entry struct {
			Type    string `json:"type"`
			Payload struct {
				Type   string `json:"type"`
				TurnID string `json:"turn_id"`
				Error  *struct {
					Message string          `json:"message"`
					Info    json.RawMessage `json:"codex_error_info"`
				} `json:"error"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "event_msg" {
			continue
		}
		switch entry.Payload.Type {
		case "task_started", "turn_aborted", "task_complete":
		default:
			continue
		}
		turn := Turn{Event: entry.Payload.Type, ID: entry.Payload.TurnID}
		failed := entry.Payload.Error
		if turn.Event != "task_complete" || failed == nil {
			return turn, nil
		}
		var http struct {
			Failed struct {
				Status int `json:"http_status_code"`
			} `json:"http_connection_failed"`
		}
		if json.Unmarshal(failed.Info, &http) == nil {
			turn.Status = http.Failed.Status
		}
		var name string
		if json.Unmarshal(failed.Info, &name) == nil && name == "usage_limit_exceeded" {
			turn.Status = 429
		}
		turn.Message = failed.Message
		if turn.Message == "" {
			turn.Message = strings.Trim(string(failed.Info), `"`)
		}
		return turn, nil
	}
	return Turn{}, nil
}

// toolPending reports whether the session file at rollout ends with a tool call that has no output yet.
func toolPending(rollout string) bool {
	tail, err := filetail.Read(rollout, rolloutTail)
	if err != nil {
		return false
	}
	open := map[string]bool{}
	for line := range bytes.SplitSeq(tail, []byte("\n")) {
		var entry struct {
			Type    string `json:"type"`
			Payload struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "response_item" || entry.Payload.CallID == "" {
			continue
		}
		switch entry.Payload.Type {
		case "function_call", "custom_tool_call":
			open[entry.Payload.CallID] = true
		case "function_call_output", "custom_tool_call_output":
			delete(open, entry.Payload.CallID)
		}
	}
	return len(open) > 0
}
