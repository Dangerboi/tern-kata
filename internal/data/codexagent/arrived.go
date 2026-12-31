package codexagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/filetail"
)

// arrived says Codex has a message an earlier try handed to `codex queue` without the outcome being seen: it waits in the
// thread's queue, or the session file took it since. False when neither says so, so that the message is sent again. The queue is
// asked first: a message only ever moves from there to the session file.
func (a Agent) arrived(ctx context.Context, thread, rollout string, m Message) bool {
	return a.waitsInQueue(ctx, thread, m.Text) || written(rollout, m.Text, m.Handed)
}

// queueReadLimit bounds the read of the queue, during which the watch does nothing else. A variable so that a test can shorten it.
var queueReadLimit = 10 * time.Second

// waitsInQueue asks `codex app-server` for the thread's queue, which `codex queue` itself cannot list.
func (a Agent) waitsInQueue(ctx context.Context, thread, text string) bool {
	ctx, cancel := context.WithTimeout(ctx, queueReadLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.Program, "app-server")
	cmd.Env = a.Env
	cmd.SysProcAttr = ownGroup()
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false
	}
	// An app-server that goes on past its closed stdin is killed, not waited for.
	defer func() { _ = in.Close(); cancel(); _ = cmd.Wait() }()
	// The kill reaches only the program started: a launcher's child (npm's codex is one) holds the output open, so the read ends
	// with the pipes, which also ends that child's input.
	defer context.AfterFunc(ctx, func() { _ = in.Close(); _ = out.Close() })()
	id, _ := json.Marshal(thread)
	if _, err := io.WriteString(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"tern-kata","version":"1"},"capabilities":{"experimentalApi":true}}}
{"method":"initialized"}
{"id":2,"method":"thread/queue/list","params":{"threadId":`+string(id)+`}}
`); err != nil {
		return false
	}
	for r := bufio.NewReader(out); ; {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return false
		}
		var answer struct {
			ID     int `json:"id"`
			Result struct {
				Data []struct {
					Input []textPart `json:"input"`
				} `json:"data"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &answer) != nil || answer.ID != 2 {
			continue
		}
		for _, queued := range answer.Result.Data {
			if joined(queued.Input) == text {
				return true
			}
		}
		return false
	}
}

// written says the session file at rollout holds text as a message of the person, written at since or later.
func written(rollout, text string, since time.Time) bool {
	tail, err := filetail.Read(rollout, rolloutTail)
	if err != nil {
		return false
	}
	for _, line := range slices.Backward(bytes.Split(tail, []byte("\n"))) {
		var entry struct {
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Payload   struct {
				Type    string     `json:"type"`
				Role    string     `json:"role"`
				Content []textPart `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "response_item" || entry.Payload.Type != "message" || entry.Payload.Role != "user" {
			continue
		}
		if !entry.Timestamp.Before(since) && joined(entry.Payload.Content) == text {
			return true
		}
	}
	return false
}

type textPart struct {
	Text string `json:"text"`
}

func joined(parts []textPart) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}
