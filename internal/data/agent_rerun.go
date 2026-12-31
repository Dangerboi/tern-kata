package data

import (
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/program"
)

// rerunner is a program adapter whose agent's own start line can be run again to continue its session. After a restart Tern
// runs the line the wrapper reported, and a person can run it by hand in the block whose agent ended.
type rerunner interface {
	// rerun is the command the wrapper runs for command: command itself while its session does not exist yet, else the line
	// that continues the session, without the prompt it was started with.
	rerun(command, environ []string) []string
}

// RerunCommand is what `tern-kata agent` runs for command. rerunnable says the program's line can be run again, so the wrapper
// reports its own line to the terminal.
func RerunCommand(command, environ []string) (line []string, rerunnable bool) {
	r, ok := (&Gateway{}).adapterFor(program.Of(command)).(rerunner)
	if !ok {
		return command, false
	}
	return r.rerun(command, environ), true
}

// WithoutPromptWord drops the trailing `@<prompt file>` word AgentCommandLine appends.
func WithoutPromptWord(command []string) []string {
	if n := len(command); n > 1 && strings.HasPrefix(command[n-1], "@") {
		return slices.Clip(command[:n-1])
	}
	return command
}
