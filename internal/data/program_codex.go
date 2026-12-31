package data

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

var codexPromptName = regexp.MustCompile(`^prompt-[\w-]+\.md$`)

const (
	codexNoThread    = "Its session is not found yet: messages wait until it is"
	codexInterrupted = "Interrupted: messages wait until you type into its pane"
)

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
	// Without abilities (Windows) Codex starts as any program tern-kata only starts.
	if program.Codex.Abilities().Has(program.Messages) && !slices.Contains(start.args, "--no-daemon") {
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

// ownSession tells a command that names a subcommand: `resume --last` takes the newest thread, another agent's perhaps.
func (codexAdapter) ownSession(command, _ []string) ([]string, bool) {
	if !slices.ContainsFunc(command[1:], func(a string) bool { return a == "resume" || a == "fork" || a == "--last" }) {
		return nil, false
	}
	return withoutFlags(WithoutPromptWord(command), []string{"--last"}, nil), true
}

// sent: Codex holds a thread only from its first message, which the watcher records.
func (codexAdapter) sent(command, _ []string) bool {
	return codexagent.LoadState(promptWord(command)).Thread != ""
}

// unsent: Codex says nothing of a task it has not answered, and its session file exists only from the first message, which
// the watcher may not have seen. So it is never known.
func (codexAdapter) unsent(_, _ []string) bool { return false }

// continueSession continues the thread an earlier run of this very start recorded, with the configured flags.
func (codexAdapter) continueSession(command, _ []string) ([]string, bool) {
	line := WithoutPromptWord(command)
	state := codexagent.LoadState(promptWord(command))
	if state.Thread == "" {
		return line, false
	}
	if state.Rollout != "" {
		if _, err := os.Stat(state.Rollout); err != nil {
			return line, false
		}
	}
	return slices.Concat([]string{line[0], "resume", state.Thread}, line[1:]), true
}

// note says what the card could not show otherwise: that no thread is found, so nothing can be queued for it, or that Codex
// holds what is queued because its turn was interrupted.
func (codexAdapter) note(_ context.Context, e model.AgentEntry) string {
	if e.PromptFile == "" || !program.Codex.Abilities().Has(program.Messages) {
		return ""
	}
	state := codexagent.LoadState(e.PromptFile)
	var notes []string
	if state.Undeliverable > 0 {
		notes = append(notes, fmt.Sprintf("%d message(s) could not be handed to Codex and were set aside", state.Undeliverable))
	}
	if state.Refused != "" && len(state.Outbox) > 0 {
		notes = append(notes, fmt.Sprintf("%d message(s) wait: Codex refused one (%s)", len(state.Outbox), state.Refused))
	}
	if state.Thread == "" {
		notes = append(notes, codexNoThread)
	} else if last, _, err := lastTurn(state.Rollout); err == nil && last == "turn_aborted" {
		notes = append(notes, codexInterrupted)
	}
	return strings.Join(notes, ". ")
}

// codexTurn is what a session file records of a turn.
type codexTurn struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codex_error_info"`
}

// lastTurn is the last turn event of the session file at rollout, "" without one, and a completed turn's failure.
func lastTurn(rollout string) (event string, failed *codexTurn, err error) {
	if rollout == "" {
		return "", nil, nil
	}
	tail, err := readTail(rollout, codexTail)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return "", nil, err
	}
	for _, line := range slices.Backward(bytes.Split(tail, []byte("\n"))) {
		var entry struct {
			Type    string `json:"type"`
			Payload struct {
				Type  string     `json:"type"`
				Error *codexTurn `json:"error"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "event_msg" {
			continue
		}
		switch entry.Payload.Type {
		case "task_started", "turn_aborted", "task_complete":
			return entry.Payload.Type, entry.Payload.Error, nil
		}
	}
	return "", nil, nil
}

// providerError is read from the session file: a turn the provider refused ends with the reason, and nothing else records it.
func (codexAdapter) providerError(_ context.Context, e model.AgentEntry) (int, string, error) {
	event, failed, err := lastTurn(codexagent.LoadState(e.PromptFile).Rollout)
	if err != nil || event != "task_complete" || failed == nil {
		return 0, "", err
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
