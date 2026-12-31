package data

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// AgentRunSuffix names, after the prompt file, the file `tern-kata agent` writes once it has found the program to run. A later
// run of the same line finds it. It holds what the Agent card says of the last run.
const AgentRunSuffix = ".run"

// AgentSentSuffix names, after the prompt file, the file a program's own hooks write once a turn has started: the program has
// its task then.
const AgentSentSuffix = ".sent"

const (
	// runOwnSession is the note of an agent whose command picks its session itself.
	runOwnSession = "Its command picks its own session: a restart neither resumes it nor sends its task again"
	// runSessionLost is the note of a run that could not find the session of the one before.
	runSessionLost = "Started again without its task: its session could not be found for certain"
)

// rerunner is a program adapter whose agent's own start line can be run again to continue its session. After a restart Tern
// runs the line the wrapper reported, and a person can run it by hand in the block whose agent ended.
type rerunner interface {
	// ownSession is, for a command that picks its session itself, the line a later run runs: without the prompt and without the
	// flags that would continue whichever session is newest, which may be another agent's. own is false for every other command.
	ownSession(command, environ []string) (line []string, own bool)
	// sent reports proof, beside what the program's hooks write, that the program had the task.
	sent(command, environ []string) bool
	// unsent reports that the program is known never to have had the task, so that running command again sends it once.
	unsent(command, environ []string) bool
	// continueSession is the line that continues the session the agent was last in. found is false when that session cannot be
	// told for certain: line then starts a fresh one. Neither line holds the prompt.
	continueSession(command, environ []string) (line []string, found bool)
}

// RerunCommand is what `tern-kata agent` runs for command. The first run of a line runs it as it is; a later one continues the
// session and does not send the prompt again, unless the program is known never to have had it. rerunnable says the line can be
// run again, so the wrapper reports its own line to the terminal. found, never nil, is for the wrapper to call once it has found
// the program.
func RerunCommand(command, environ []string) (line []string, rerunnable bool, found func()) {
	p := program.Of(command)
	r, ok := (&Gateway{}).adapterFor(p).(rerunner)
	prompt := promptWord(command)
	if !ok || !p.Abilities().Has(program.Resume) || prompt == "" {
		return command, false, func() {}
	}
	line, own := r.ownSession(command, environ)
	note := ""
	if own {
		note = runOwnSession
	}
	// Proof that the task was sent counts before the note of an earlier run, which may never have been written.
	_, reported := os.Stat(prompt + AgentSentSuffix)
	_, noted := os.Stat(prompt + AgentRunSuffix)
	if errors.Is(noted, fs.ErrNotExist) && reported != nil && !r.sent(command, environ) {
		line = command
	} else if !own {
		if r.unsent(command, environ) {
			line = command
		} else {
			var continued bool
			if line, continued = r.continueSession(command, environ); !continued {
				note = runSessionLost
			}
		}
	}
	// A note that cannot be written costs the card one row, and the next run sends the task as a first one does.
	return line, true, func() { _ = os.WriteFile(prompt+AgentRunSuffix, []byte(note), 0o600) }
}

// turnReported says a hook of the program told that a turn started, or that this cannot be told.
func turnReported(prompt string) bool {
	_, err := os.Stat(prompt + AgentSentSuffix)
	return !errors.Is(err, fs.ErrNotExist)
}

// runNote is what the last run of the prompt's line left for the Agent card.
func runNote(prompt string) string {
	if prompt == "" {
		return ""
	}
	note, _ := os.ReadFile(prompt + AgentRunSuffix)
	return string(note)
}

// promptWord is the prompt file command's last word names, "" when it names none.
func promptWord(command []string) string {
	if n := len(command); n > 1 {
		if path, ok := strings.CutPrefix(command[n-1], "@"); ok {
			return path
		}
	}
	return ""
}

// WithoutPromptWord drops the trailing `@<prompt file>` word AgentCommandLine appends.
func WithoutPromptWord(command []string) []string {
	if n := len(command); n > 1 && strings.HasPrefix(command[n-1], "@") {
		return slices.Clip(command[:n-1])
	}
	return command
}

// withoutFlags is args in a new slice without the flags named in bare, which take no value, and in valued, with their value.
func withoutFlags(args, bare, valued []string) []string {
	out := make([]string, 0, len(args)+2)
	for i := 0; i < len(args); i++ {
		name, _, joined := strings.Cut(args[i], "=")
		switch {
		case slices.Contains(bare, args[i]):
		case slices.Contains(valued, name):
			if !joined {
				i++
			}
		default:
			out = append(out, args[i])
		}
	}
	return out
}
