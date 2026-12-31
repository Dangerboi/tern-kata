package data

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
)

// programStart is what an adapter is told of the agent about to start.
type programStart struct {
	// folder is tern-kata's state folder, under which the program's own files are written.
	folder string
	// args are the configured command's arguments.
	args []string
	// listens says the agent gets an Agent address, so messages must reach it.
	listens bool
	// lead says the agent leads a Crunch run.
	lead bool
}

// programLaunch is what a program needs besides its configured command and its prompt.
type programLaunch struct {
	// args follow the command's own.
	args []string
	// env is NAME=value pairs the agent's environment gets.
	env []string
	// sessionID is the session the program was told to use, "" when it chooses its own.
	sessionID string
}

// programAdapter is how tern-kata does, for one program, what that program's abilities promise. internal/program says which
// abilities a program has; a hook is only relied on for one it has.
type programAdapter interface {
	// prepareStart writes the files the agent needs and says what to add to its launch.
	prepareStart(ctx context.Context, start programStart) (programLaunch, error)
	// deliver sends message to the agent from outside. sent is false for a program that listens for its messages itself.
	deliver(ctx context.Context, e model.AgentEntry, message string) (sent bool, err error)
	// interrupt ends the current turn of the agent in block and keeps its session.
	interrupt(ctx context.Context, block string) error
	// resumeCommand is the command line that continues the session, nil when there is none.
	resumeCommand(sessionID, sessionDir string) []string
	// question is what the waiting agent asks, "" when it is not read here.
	question(ctx context.Context, e model.AgentEntry) (string, error)
	// providerError is the refusal of the model provider the agent stopped on, message "" when there is none to read here.
	providerError(ctx context.Context, e model.AgentEntry) (status int, message string, err error)
}

// adapterFor is the adapter of p. "" is what an entry of an omp agent holds.
func (g *Gateway) adapterFor(p program.Program) programAdapter {
	if p == program.Omp || p == "" {
		return ompAdapter{g: g}
	}
	return plainAdapter{}
}

// plainAdapter is a program tern-kata only starts. A program's adapter embeds it and overrides the hooks of its abilities.
type plainAdapter struct{}

func (plainAdapter) prepareStart(context.Context, programStart) (programLaunch, error) {
	return programLaunch{}, nil
}

func (plainAdapter) deliver(context.Context, model.AgentEntry, string) (bool, error) {
	return false, nil
}

func (plainAdapter) interrupt(context.Context, string) error {
	return errors.New("tern-kata cannot interrupt that agent")
}

func (plainAdapter) resumeCommand(string, string) []string { return nil }

func (plainAdapter) question(context.Context, model.AgentEntry) (string, error) { return "", nil }

func (plainAdapter) providerError(context.Context, model.AgentEntry) (int, string, error) {
	return 0, "", nil
}

// ompAdapter is omp. Its extension listens for messages and reports provider errors itself, and the window half reads the
// pending question from Tern's transcript, so those hooks stay plainAdapter's.
type ompAdapter struct {
	plainAdapter
	g *Gateway
}

// prepareStart gives a Crunch lead its config overlay and a listening agent the extension.
func (ompAdapter) prepareStart(_ context.Context, start programStart) (programLaunch, error) {
	var launch programLaunch
	folder := filepath.Join(start.folder, OmpExtensionFolder)
	if start.lead {
		config, err := writeCrunchLeadConfig(folder)
		if err != nil {
			return programLaunch{}, fmt.Errorf("write the Crunch lead's omp config: %w", err)
		}
		launch.args = []string{"--config", config}
	}
	if start.listens {
		extension, err := ompext.Install(folder)
		if err != nil {
			return programLaunch{}, fmt.Errorf("write the agent's omp extension: %w", err)
		}
		launch.args = append(launch.args, ompext.Argv(extension, slices.Concat(start.args, launch.args), false)...)
	}
	return launch, nil
}

// interrupt types Escape into the agent's block, through the same tern the Pane closes blocks with: it ends a working omp turn
// and keeps the block and its conversation. Ctrl-C, which Tern's own agent interrupt sends, leaves an omp turn running.
func (a ompAdapter) interrupt(ctx context.Context, block string) error {
	_, err := a.g.ternOnBlock(ctx, block, []string{"send", block, "keys", "escape", "--json"})
	return err
}

func (ompAdapter) resumeCommand(sessionID, sessionDir string) []string {
	return []string{ompext.Program, "--resume", sessionID, "--session-dir", sessionDir}
}
