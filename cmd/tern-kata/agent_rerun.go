package main

import (
	"context"
	"errors"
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
// says so on out when it stays with a run that is still there, or when another agent still holds that shell. The daemon is the
// one environ, the program's, names. A fork is another agent, and a program that cannot be found is not run. Nothing here may
// keep the program from starting.
func moveAgentHere(plan LaunchPlan, prompt, block string, environ []string, gateway *data.Gateway, out io.Writer) {
	defer gateway.Close()
	if _, err := strconv.ParseUint(block, 10, 64); err != nil || prompt == "" || plan.AgentForkedFrom != "" {
		return
	}
	if _, err := exec.LookPath(plan.Operands[0]); err != nil {
		return
	}
	// kata's client reads its daemon from this process's environment, and the agent's route is only in environ.
	defer useKataEnv(os.Environ())
	useKataEnv(environ)
	cwd, _ := os.Getwd()
	runsIn, heldBy, err := gateway.WithWorkspace(cwd).MoveAgent(context.Background(), cwd, prompt, block, func(shell string) {
		fmt.Fprintf(out, "tern-kata: this agent was last in block %s; waiting up to 10 seconds for it to start there.\n", printable(shell))
	})
	switch {
	case errors.Is(err, data.ErrCoordinatorStays):
		fmt.Fprintf(out, "tern-kata: a Team's coordinator does not move from block %s; this copy gets no messages.\n", printable(runsIn))
		return
	case heldBy != "":
		fmt.Fprintf(out, "tern-kata: the agent on %s still runs in block %s; this copy gets no messages.\n", printable(heldBy), printable(runsIn))
	case runsIn != "":
		fmt.Fprintf(out, "tern-kata: this agent already runs in block %s; this copy gets no messages.\n", printable(runsIn))
	}
	if err != nil {
		fmt.Fprintln(out, "tern-kata: this agent may miss messages:", printable(err.Error()))
	}
}

// useKataEnv gives this process the KATA_ variables of environ and no others.
func useKataEnv(environ []string) {
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "KATA_") {
			_ = os.Unsetenv(name)
		}
	}
	for _, entry := range environ {
		if name, value, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "KATA_") {
			_ = os.Setenv(name, value)
		}
	}
}
