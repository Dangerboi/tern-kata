package data

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// omp writes a `custom` entry when a tool call starts waiting on the user's approval, and another when that wait ends
// (session/tool-approval-records.ts).
const (
	approvalRequested = "tool_approval_requested"
	approvalResolved  = "tool_approval_resolved"
	sessionExited     = "session_exit"
)

const (
	approvalToolMax   = 100
	approvalDetailMax = 200
)

type approvalRecord struct {
	ToolCallID       string `json:"toolCallId"`
	ParentToolCallID string `json:"parentToolCallId"`
	ToolName         string `json:"toolName"`
}

// approvals is what the fold keeps of the calls that may be asked about: the raw arguments of each call with no result yet, and the
// requests still waiting, oldest first.
type approvals struct {
	args    map[string]json.RawMessage
	waiting []approvalRecord
}

// record folds one `custom` entry: a request waits until its resolution, or the process's exit.
func (a *approvals) record(customType string, data json.RawMessage) {
	if customType == sessionExited {
		a.waiting = nil
		return
	}
	if customType != approvalRequested && customType != approvalResolved {
		return
	}
	var r approvalRecord
	if json.Unmarshal(data, &r) != nil || r.ToolCallID == "" {
		return
	}
	if customType == approvalResolved {
		a.waiting = slices.DeleteFunc(a.waiting, func(w approvalRecord) bool { return w.ToolCallID == r.ToolCallID })
		return
	}
	a.waiting = append(a.waiting, r)
}

// answered drops what a tool result for id ends: the call's own request and those of the calls it dispatched, which get no result
// of their own when a resume repairs an interrupted turn.
func (a *approvals) answered(id string) {
	delete(a.args, id)
	a.waiting = slices.DeleteFunc(a.waiting, func(w approvalRecord) bool { return w.ToolCallID == id || w.ParentToolCallID == id })
}

// movedOn drops the requests a later message leaves behind. calls are the ids of the message's own tool calls, whose requests stay:
// omp may write the request before the message that made the call.
func (a *approvals) movedOn(calls []string) {
	a.waiting = slices.DeleteFunc(a.waiting, func(w approvalRecord) bool {
		return !slices.Contains(calls, w.ToolCallID) && !slices.Contains(calls, w.ParentToolCallID)
	})
}

// lines names the oldest waiting call twice: card with the first line of its command or its path, for the Agent card on this host,
// and ask with the tool's name alone, which is all that goes to kata. omp's reason is in neither: a tool's approval function may
// build it from the call's arguments. Both are "" when nothing waits.
func (a *approvals) lines() (card, ask string) {
	if len(a.waiting) == 0 {
		return "", ""
	}
	first := a.waiting[0]
	ask = "waiting for approval"
	if n := len(a.waiting); n > 1 {
		ask += fmt.Sprintf(" (1 of %d)", n)
	}
	ask += ": " + approvalText(first.ToolName, approvalToolMax)
	card = ask
	// A nested call's arguments are not in the session file.
	if first.ParentToolCallID == "" {
		if detail := approvalDetail(a.args[first.ToolCallID]); detail != "" {
			card += ": " + detail
		}
	}
	return card, ask
}

// approvalDetail is the first line of a call's `command`, else its `path`; no other argument is copied.
func approvalDetail(raw json.RawMessage) string {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	for _, key := range [...]string{"command", "path"} {
		var value string
		if json.Unmarshal(args[key], &value) != nil {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimSpace(value), "\n")
		if text := approvalText(first, approvalDetailMax); text != "" {
			return text
		}
	}
	return ""
}

// approvalText is s on one line with no control or format characters, at most limit runes.
func approvalText(s string, limit int) string {
	s = oneLine(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}

// raiseAgentAttention writes the request, naming the approval the agent waits for in place of cmd.Message when its session file
// holds one. The answer says which words went out, also on a failure: the write may still have landed.
func (g *Gateway) raiseAgentAttention(ctx context.Context, cmd model.RaiseAgentAttention) model.Msg {
	var written string
	if cmd.PromptFile != "" {
		written = readAgentSession(model.AgentSessionAsk{PromptFile: cmd.PromptFile}).ApprovalAsk
	}
	if written == "" {
		written = claudeAsk(cmd.PromptFile)
	}
	return daemonHandler(
		func(c *Client, ctx context.Context, cmd model.RaiseAgentAttention) (model.AgentAttentionWritten, error) {
			send := cmd
			if written != "" {
				send.Message = written
			}
			from, err := c.RaiseAgentAttention(ctx, send)
			return model.AgentAttentionWritten{UID: cmd.UID, Raise: cmd, From: from, Written: written}, err
		},
		func(cmd model.RaiseAgentAttention, err error) model.Msg {
			return model.AgentAttentionWritten{UID: cmd.UID, Raise: cmd, Written: written, Err: err}
		})(g, ctx, cmd)
}
