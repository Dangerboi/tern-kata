package data

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
	"github.com/Dangerboi/tern-kata/internal/model"
)

var codexPromptName = regexp.MustCompile(`^prompt-[\w-]+\.md$`)

// codexTail is how much of a session file's end is read for the refusal its last turn ended on.
const codexTail = 256 << 10

// codexAdapter is Codex. It cannot listen, so `tern-kata agent` stays its parent and queues for it what it must hear
// (codexagent.Watch). A message queued after an interrupt waits until a turn starts some other way.
type codexAdapter struct {
	plainAdapter
	g *Gateway
}

// prepareStart runs Codex without its shared background server, whose environment, not the agent's, the agent's commands would
// get.
func (codexAdapter) prepareStart(_ context.Context, start programStart) (programLaunch, error) {
	var launch programLaunch
	if !slices.Contains(start.args, "--no-daemon") {
		launch.args = []string{"--no-daemon"}
	}
	return launch, nil
}

// interrupt types Escape, which ends a Codex turn and keeps its session, as it does in omp.
func (a codexAdapter) interrupt(ctx context.Context, block string) error {
	return ompAdapter{g: a.g}.interrupt(ctx, block)
}

// CodexPromptFile is the prompt file command's last word names, "" when it names none.
func CodexPromptFile(command []string) string {
	if len(command) < 2 {
		return ""
	}
	path, named := strings.CutPrefix(command[len(command)-1], "@")
	if !named || filepath.Base(filepath.Dir(path)) != AgentPromptsFolder || !codexPromptName.MatchString(filepath.Base(path)) {
		return ""
	}
	return path
}

// rerun continues the thread an earlier run of this very start recorded, with the configured flags.
func (codexAdapter) rerun(command, _ []string) []string {
	file := CodexPromptFile(command)
	if file == "" {
		return command
	}
	thread := codexagent.LoadState(file).Thread
	if thread == "" {
		return command
	}
	return slices.Concat([]string{command[0], "resume", thread}, command[1:len(command)-1])
}

// providerError is read from the session file: a turn the provider refused ends with the reason, and nothing else records it.
func (codexAdapter) providerError(_ context.Context, e model.AgentEntry) (int, string, error) {
	rollout := codexagent.LoadState(e.PromptFile).Rollout
	if rollout == "" {
		return 0, "", nil
	}
	tail, err := readTail(rollout, codexTail)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return 0, "", err
	}
	for _, line := range slices.Backward(bytes.Split(tail, []byte("\n"))) {
		var entry struct {
			Type    string `json:"type"`
			Payload struct {
				Type  string `json:"type"`
				Error *struct {
					Message string          `json:"message"`
					Info    json.RawMessage `json:"codex_error_info"`
				} `json:"error"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "event_msg" {
			continue
		}
		switch entry.Payload.Type {
		case "task_started", "turn_aborted":
			return 0, "", nil
		case "task_complete":
			failed := entry.Payload.Error
			if failed == nil {
				return 0, "", nil
			}
			var http struct {
				Failed struct {
					Status int `json:"http_status_code"`
				} `json:"http_connection_failed"`
			}
			status := 0
			if json.Unmarshal(failed.Info, &http) == nil {
				status = http.Failed.Status
			}
			var name string
			if json.Unmarshal(failed.Info, &name) == nil && name == "usage_limit_exceeded" {
				status = 429
			}
			message := failed.Message
			if message == "" {
				message = strings.Trim(string(failed.Info), `"`)
			}
			return status, message, nil
		}
	}
	return 0, "", nil
}
