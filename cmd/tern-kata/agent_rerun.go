package main

import (
	"os"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/resume"
)

// reportRerun turns plan's command into the one that continues its session once there is one, and for a program whose line can be
// run again tells the terminal to run this wrapper's own line after a restart. The exec keeps the pid, so the report stays the
// agent's. The line reported is the start's: each run of it decides again.
func reportRerun(plan *LaunchPlan, environ []string, reporter *resume.Reporter) {
	// Without launchEnv's close-transcript decision, which looks up kata: finding the session does not read it.
	command, rerunnable, found := data.RerunCommand(plan.Operands, agentEnv(environ, *plan, envname.CaseInsensitive))
	plan.Found = found
	// A dropped prompt word still names the prompt file, beside which pi's extension writes the session path.
	if last := plan.Operands[len(plan.Operands)-1]; plan.AgentPromptFile == "" && len(command) > 0 && strings.HasPrefix(last, "@") && !slices.Contains(command, last) {
		plan.AgentPromptFile = strings.TrimPrefix(last, "@")
	}
	plan.Operands = command
	if !rerunnable {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	reporter.Report(append([]string{resumeProgram()}, os.Args[1:]...), cwd)
}
