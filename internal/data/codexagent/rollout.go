package codexagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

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
	// At is when the event was written, zero when the line names no time.
	At time.Time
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
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Payload   struct {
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
		turn := Turn{Event: entry.Payload.Type, ID: entry.Payload.TurnID, At: entry.Timestamp}
		failed := entry.Payload.Error
		if turn.Event != "task_complete" || failed == nil {
			return turn, nil
		}
		turn.Status = errorStatus(failed.Info)
		turn.Message = failed.Message
		if turn.Message == "" {
			turn.Message = strings.Trim(string(failed.Info), `"`)
		}
		return turn, nil
	}
	return Turn{}, nil
}

// errorStatus is the HTTP status a turn's codex_error_info stands for, 0 when it says none, so that the text decides. The
// names are those of CodexErrorInfo in codex-rs/protocol/src/codex_error_info.rs of openai/codex 0.180.0 (what each error
// becomes is in error.rs beside it): a unit variant is its name, one with a status an object under its name.
func errorStatus(info json.RawMessage) int {
	var name string
	if json.Unmarshal(info, &name) == nil {
		switch name {
		case "usage_limit_exceeded", "rate_limit_exceeded", "api_key_spend_limit_exceeded", "project_spend_limit_exceeded",
			"organization_spend_limit_exceeded", "gateway_spend_limit_exceeded":
			return 429
		case "unauthorized":
			return 401
		case "model_not_found":
			return 404
		}
		return 0
	}
	// http_connection_failed, response_stream_connection_failed, response_stream_disconnected and
	// response_too_many_failed_attempts.
	var withStatus map[string]struct {
		Status int `json:"http_status_code"`
	}
	if json.Unmarshal(info, &withStatus) == nil {
		for _, v := range withStatus {
			return v.Status
		}
	}
	return 0
}

// openCalls are the tool calls of the last turn in the session file at rollout that have no output yet, by id, with each
// call's name. A turn that ended or began since a call leaves it behind: nothing runs it any more.
func openCalls(rollout string) map[string]string {
	tail, err := filetail.Read(rollout, rolloutTail)
	if err != nil {
		return nil
	}
	open := map[string]string{}
	for line := range bytes.SplitSeq(tail, []byte("\n")) {
		var entry struct {
			Type    string `json:"type"`
			Payload struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Name   string `json:"name"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry.Type == "event_msg" {
			switch entry.Payload.Type {
			case "task_started", "turn_aborted", "task_complete":
				clear(open)
			}
			continue
		}
		if entry.Type != "response_item" || entry.Payload.CallID == "" {
			continue
		}
		switch entry.Payload.Type {
		case "function_call", "custom_tool_call":
			open[entry.Payload.CallID] = entry.Payload.Name
		case "function_call_output", "custom_tool_call_output":
			delete(open, entry.Payload.CallID)
		}
	}
	return open
}

// waitsInTurn says whether one of the open calls keeps the turn waiting for a subagent or for the person, during which
// Codex takes no message and its agent runs no command, and whether it is for the person.
func waitsInTurn(open map[string]string) (waits, form bool) {
	for _, name := range open {
		switch name {
		case "request_user_input":
			return true, true
		case "wait_agent":
			waits = true
		}
	}
	return waits, false
}
