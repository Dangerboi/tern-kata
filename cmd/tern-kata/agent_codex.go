package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/data/codexagent"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// runCodex runs the Codex agent of plan as a child and stays until it ends, because Codex cannot listen: beside it, its thread
// is recorded and what it must hear is queued for it (codexagent.Watch). It ends as Codex ended and returns only when Codex could
// not be run. promptFile is the prompt the start named, "" when it named none.
func runCodex(plan LaunchPlan, environ []string, promptFile string) error {
	env := launchEnv(plan, environ)
	listens := promptFile != "" && codexAgent(plan, env, "", 0, promptFile).Listens
	operands, err := codexOperands(plan.Operands, promptFile, listens)
	if err != nil {
		return subcommandError{fmt.Errorf("agent: %w", err)}
	}
	path, err := exec.LookPath(operands[0])
	if err != nil {
		return subcommandError{err}
	}
	cmd := exec.Command(path, operands[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The terminal sends Ctrl+C, a hangup and the like to Codex too, which decides what they mean; this process must only outlive
	// it. A terminate or a hangup, which may be sent to this process alone, is handed on.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		return subcommandError{err}
	}
	plan.found()
	gone := make(chan struct{})
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		for {
			select {
			case sig := <-signals:
				if sig == syscall.SIGTERM || sig == syscall.SIGHUP {
					_ = cmd.Process.Signal(sig)
				}
			case <-gone:
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		if promptFile != "" {
			codexagent.Watch(ctx, codexAgent(plan, env, path, cmd.Process.Pid, promptFile))
		}
	}()
	err = cmd.Wait()
	close(gone)
	<-forwarded
	cancel()
	// A `codex queue` under way is waited for, so that what it stored is recorded and not queued again; every command has its
	// own time limit. With Codex gone a signal is the person ending the wrapper: the first still waits, the next one does what it
	// does to any command.
	select {
	case <-watched:
	case <-signals:
		signal.Reset(os.Interrupt, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
		<-watched
	}
	if cmd.ProcessState == nil {
		return subcommandError{err}
	}
	endAs(cmd.ProcessState)
	return nil
}

// codexTurnNote ends the prompt: what is queued for Codex reaches it only once its turn has ended, so an agent that waits
// inside a turn waits for ever.
const codexTurnNote = "\nMessages and notices reach you only between your turns: never wait or sleep inside a turn for one. End your turn and it arrives.\n"

// codexOperands puts the prompt itself where the start's `@<prompt file>` word stands: Codex reads that word as the prompt. An
// agent that listens is also told when messages reach it.
func codexOperands(operands []string, promptFile string, listens bool) ([]string, error) {
	last := len(operands) - 1
	if promptFile == "" || operands[last] != "@"+promptFile {
		return operands, nil
	}
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		return nil, fmt.Errorf("read the prompt: %w", err)
	}
	if listens {
		prompt = append(prompt, codexTurnNote...)
	}
	return append(operands[:last:last], "--", string(prompt)), nil
}

// codexAgent says who the agent in env is, for its watcher.
func codexAgent(plan LaunchPlan, env []string, program string, pid int, promptFile string) codexagent.Agent {
	getenv := func(name string) string { return envValue(env, name, envname.CaseInsensitive) }
	config, listens := codexagent.ConfigFromEnv(getenv)
	agentsFile := filepath.Join(filepath.Dir(filepath.Dir(promptFile)), data.AgentsFile)
	var crunch *codexagent.Crunch
	_, worker, _ := strings.Cut(getenv(crunchWorkerEnv), ":")
	if bin := getenv("TERN_KATA_BIN"); bin != "" && (getenv(crunchRunEnv) != "" || worker != "") {
		if getenv(crunchRunEnv) != "" {
			worker = ""
		}
		crunch = &codexagent.Crunch{Bin: bin, Worker: worker}
	}
	return codexagent.Agent{Program: program, Args: plan.Operands[1:], Env: env, PID: pid, PromptFile: promptFile, Config: config, Crunch: crunch,
		// An address inherited from the person's shell is dropped above, so only the Pane's prefix gives one.
		Listens: listens && plan.AgentAddressPrefix != "" && strings.HasPrefix(config.Address, plan.AgentAddressPrefix+"-"),
		// The Pane writes the entry once Tern made the block, which can be after the thread exists.
		SaveThread: func(thread string) bool {
			found := false
			_, err := data.UpdateAgents(agentsFile, func(list []model.AgentEntry) []model.AgentEntry {
				for i := range list {
					if list[i].PromptFile == promptFile {
						list[i].SessionID, found = thread, true
					}
				}
				return list
			})
			return err == nil && found
		}}
}
