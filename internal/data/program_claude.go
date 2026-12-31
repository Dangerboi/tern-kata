package data

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data/claudeplugin"
	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	claudeFolder = "claude"
	// claudeStateEnv names the file the plugin records in what the agent waits on; it exists once the session has started.
	claudeStateEnv = "TERN_KATA_CLAUDE_STATE"
	// claudeLiveInboxEnv turns off kata-plugin's own delivery where it is installed, so no message comes twice.
	claudeLiveInboxEnv = "KATA_CLAUDE_LIVE_INBOX=off"

	claudeNotStarted = "Not started: a first-start dialog (folder trust, update notice) may be waiting in its pane"
)

// claudeSessionFlags are the flags of claude that pick the session themselves.
var claudeSessionFlags = []string{"--session-id", "--resume", "-r", "--continue", "-c", "--fork-session", "--from-pr"}

// claudeAdapter is Claude Code. Its plugin listens for messages and records the waiting question and the provider's refusal.
type claudeAdapter struct {
	g *Gateway
}

// claudeState is what the plugin writes (State in claudeplugin's register.ts).
type claudeState struct {
	Question string `json:"question"`
	Error    struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
	Held int `json:"held"`
}

// prepareStart loads the plugin and chooses the session id, which is how the agent is resumed and its state found.
func (claudeAdapter) prepareStart(_ context.Context, start programStart) (programLaunch, error) {
	folder := filepath.Join(start.folder, claudeFolder)
	plugin, err := claudeplugin.Install(folder)
	if err != nil {
		return programLaunch{}, fmt.Errorf("write the agent's Claude Code plugin: %w", err)
	}
	launch := programLaunch{args: []string{"--plugin-dir", plugin}}
	if start.listens {
		launch.env = []string{claudeLiveInboxEnv}
	}
	if !ompext.HasFlag(start.args, claudeSessionFlags...) {
		launch.sessionID = newSessionID()
		launch.args = append(launch.args, "--session-id", launch.sessionID)
		state, err := filepath.Abs(claudeStateFile(start.folder, launch.sessionID))
		if err != nil {
			return programLaunch{}, err
		}
		if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
			return programLaunch{}, fmt.Errorf("make the folder of the agent's state: %w", err)
		}
		launch.env = append(launch.env, claudeStateEnv+"="+state)
	}
	return launch, nil
}

// newSessionID is a random UUID (version 4), the only form claude takes for --session-id.
func newSessionID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails (crypto/rand)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func claudeStateFile(stateFolder, sessionID string) string {
	return filepath.Join(stateFolder, claudeFolder, "state", sessionID+".json")
}

// readState is the plugin's record of e's session; started is false while the plugin has written none.
func (a claudeAdapter) readState(e model.AgentEntry) (state claudeState, started bool, err error) {
	if e.SessionID == "" {
		return claudeState{}, false, nil
	}
	dirs, err := a.g.workerDirs()
	if err != nil {
		return claudeState{}, false, err
	}
	raw, err := os.ReadFile(claudeStateFile(dirs.State, e.SessionID))
	if errors.Is(err, fs.ErrNotExist) {
		return claudeState{}, false, nil
	}
	if err != nil {
		return claudeState{}, false, err
	}
	// A read can fall between the write's truncation and its end: that is a session with nothing to say yet.
	if json.Unmarshal(raw, &state) != nil {
		state = claudeState{}
	}
	return state, true, nil
}

func (a claudeAdapter) question(_ context.Context, e model.AgentEntry) (string, error) {
	state, _, err := a.readState(e)
	return state.Question, err
}

func (a claudeAdapter) providerError(_ context.Context, e model.AgentEntry) (int, string, error) {
	state, _, err := a.readState(e)
	return state.Error.Status, state.Error.Message, err
}

func (a claudeAdapter) note(_ context.Context, e model.AgentEntry) string {
	state, started, err := a.readState(e)
	switch {
	case err != nil || e.SessionID == "":
		return ""
	case !started:
		return claudeNotStarted
	case state.Held > 0:
		return fmt.Sprintf("%d message(s) held until you type into its pane", state.Held)
	}
	return ""
}

// interrupt types Escape, as for omp: it ends Claude Code's turn and keeps the session.
func (a claudeAdapter) interrupt(ctx context.Context, block string) error {
	return ompAdapter{g: a.g}.interrupt(ctx, block)
}

// rerun resumes the session the start chose once Claude Code has its transcript; the prompt it was started with is not sent
// again.
func (claudeAdapter) rerun(command, environ []string) []string {
	i := slices.Index(command, "--session-id")
	if i < 0 || i+1 >= len(command) || !claudeTranscriptExists(command[i+1], environ) {
		return command
	}
	line := slices.Clone(WithoutPromptWord(command))
	line[i] = "--resume"
	return line
}

func claudeTranscriptExists(sessionID string, environ []string) bool {
	value := func(name string) string {
		for _, pair := range slices.Backward(environ) {
			if v, ok := strings.CutPrefix(pair, name+"="); ok {
				return v
			}
		}
		return ""
	}
	config := value("CLAUDE_CONFIG_DIR")
	if config == "" {
		config = filepath.Join(value("HOME"), ".claude")
	}
	projects, err := os.ReadDir(filepath.Join(config, "projects"))
	if err != nil {
		return false
	}
	for _, p := range projects {
		if _, err := os.Stat(filepath.Join(config, "projects", p.Name(), filepath.Base(sessionID)+".jsonl")); err == nil {
			return true
		}
	}
	return false
}
