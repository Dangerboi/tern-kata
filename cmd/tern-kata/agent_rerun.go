package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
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

// moveAgentHere has the entry of the agent whose prompt file is prompt follow it to block, the shell it is about to run in, and
// says so on out when it stays with the run that is still there, or when another agent still holds that shell. A fork is another agent, and a program that cannot be found
// is not run. Nothing here may keep the program from starting.
func moveAgentHere(plan LaunchPlan, prompt, block string, gateway *data.Gateway, out io.Writer) {
	defer gateway.Close()
	if _, err := strconv.ParseUint(block, 10, 64); err != nil || prompt == "" || plan.AgentForkedFrom != "" {
		return
	}
	if _, err := exec.LookPath(plan.Operands[0]); err != nil {
		return
	}
	cwd, _ := os.Getwd()
	switch runsIn, heldBy, err := gateway.MoveAgent(context.Background(), cwd, prompt, block); {
	case runsIn != "":
		fmt.Fprintf(out, "tern-kata: this agent already runs in block %s; this copy gets no messages.\n", printable(runsIn))
	case heldBy != "":
		fmt.Fprintf(out, "tern-kata: the agent on %s still runs in this shell; this copy gets no messages.\n", printable(heldBy))
	case err != nil:
		fmt.Fprintln(out, "tern-kata: this agent's messages may not reach it here:", printable(err.Error()))
	}
}
