package data

import (
	"context"
	"fmt"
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
	} else if turn, err := codexagent.LastTurn(state.Rollout); err == nil && turn.Event == "turn_aborted" {
		notes = append(notes, codexInterrupted)
	}
	return strings.Join(notes, ". ")
}

// providerError is read from the session file.
func (codexAdapter) providerError(_ context.Context, e model.AgentEntry) (int, string, error) {
	turn, err := codexagent.LastTurn(codexagent.LoadState(e.PromptFile).Rollout)
	return turn.Status, turn.Message, err
}
