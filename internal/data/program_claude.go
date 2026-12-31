package data

import (
	"cmp"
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
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	claudeFolder = "claude"
	// ClaudeStateEnv names the file the plugin records in what the agent waits on; it exists once the session has started.
	ClaudeStateEnv = "TERN_KATA_CLAUDE_STATE"
	// claudeLiveInboxEnv turns off kata-plugin's own delivery where it is installed, so no message comes twice.
	claudeLiveInboxEnv = "KATA_CLAUDE_LIVE_INBOX=off"

	// claudeAskMax keeps an Attention request's question within what kata takes, four bytes to a rune.
	claudeAskMax = 240

	claudeOwnSession = "Its command picks its own session, so no question, provider error or held message is read"
	claudeNotStarted = "Not started: a first-start dialog (folder trust, update notice) may be waiting in its pane"
)

// claudeSessionFlags are the flags of claude that pick the session themselves.
var claudeSessionFlags = []string{"--session-id", "--resume", "-r", "--continue", "-c", "--fork-session", "--from-pr"}

// claudeAdapter is Claude Code. Its plugin listens for messages and records the waiting question and the provider's refusal.
type claudeAdapter struct {
	g *Gateway
}

// claudeSession is the session the plugin last heard of, in a file of its own beside the state.
type claudeSession struct {
	Session    string `json:"session"`
	Transcript string `json:"transcript"`
}

// claudeSessionSuffix follows the state file's path.
const claudeSessionSuffix = ".session"

// readClaudeSession is the session record beside the state file at state, zero while there is none.
func readClaudeSession(state string) (claudeSession, error) {
	var session claudeSession
	if state == "" {
		return session, nil
	}
	raw, err := os.ReadFile(state + claudeSessionSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return session, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &session)
	}
	return session, err
}

// claudeState is what the plugin writes (State in claudeplugin's register.ts).
type claudeState struct {
	// Question is every question and permission still open, for the card; Ask is what the Attention request says of the first.
	Question string `json:"question"`
	Ask      string `json:"ask"`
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
		state, err := filepath.Abs(start.prompt + ClaudeStateSuffix)
		if err != nil {
			return programLaunch{}, err
		}
		launch.env = append(launch.env, ClaudeStateEnv+"="+state)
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

func (claudeAdapter) readState(e model.AgentEntry) (claudeState, bool, error) {
	if e.SessionID == "" || e.PromptFile == "" {
		return claudeState{}, false, nil
	}
	return readClaudeState(e.PromptFile + ClaudeStateSuffix)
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
	case e.SessionID == "":
		return claudeOwnSession
	case err != nil:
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

// ownSession tells a command that picks its session: only one without such a flag was given a state file. --continue takes the
// folder's newest session, and claude refuses a --session-id already used.
func (claudeAdapter) ownSession(command, environ []string) ([]string, bool) {
	if getenv(environ, ClaudeStateEnv) != "" {
		return nil, false
	}
	drop := []string{"-c", "--continue"}
	// Only a fork of the newest session goes with --continue. Any other command that forks a session does so again: without
	// --fork-session it would go on in that session itself, which the person and other agents may use.
	continues := slices.ContainsFunc(command, func(a string) bool { return a == "-c" || a == "--continue" })
	named := slices.ContainsFunc(command, func(a string) bool {
		return strings.HasPrefix(a, "-r") || strings.HasPrefix(a, "--resume") || strings.HasPrefix(a, "--from-pr")
	})
	if continues && !named {
		drop = append(drop, "--fork-session")
	}
	return withoutFlags(WithoutPromptWord(command), drop, []string{"--session-id"}), true
}

// sent: Claude Code writes a session's transcript at its first message, of the session chosen at the start or of the one the
// plugin last heard of. A command that picks its own session has neither: its transcript may be older than the task.
func (claudeAdapter) sent(command, environ []string) bool {
	found, _ := claudeTranscript(command, environ)
	return getenv(environ, ClaudeStateEnv) != "" && found
}

// unsent: neither a transcript nor the plugin's word that a turn started.
func (claudeAdapter) unsent(command, environ []string) bool {
	i := slices.Index(command, "--session-id")
	if getenv(environ, ClaudeStateEnv) == "" || i < 0 || i+1 >= len(command) || turnReported(promptWord(command)) {
		return false
	}
	found, known := claudeTranscript(command, environ)
	return known && !found
}

// claudeTranscript looks for a transcript of the agent of command; known is false when that cannot be told.
func claudeTranscript(command, environ []string) (found, known bool) {
	session, err := readClaudeSession(getenv(environ, ClaudeStateEnv))
	if err != nil {
		return false, false
	}
	if session.Transcript != "" {
		if _, err := os.Stat(session.Transcript); !errors.Is(err, fs.ErrNotExist) {
			return err == nil, err == nil
		}
	}
	i := slices.Index(command, "--session-id")
	if i < 0 || i+1 >= len(command) {
		return false, false
	}
	config := getenv(environ, "CLAUDE_CONFIG_DIR")
	if config == "" {
		home := cmp.Or(getenv(environ, "HOME"), getenv(environ, "USERPROFILE"))
		if home == "" {
			return false, false
		}
		config = filepath.Join(home, ".claude")
	}
	projects := filepath.Join(config, "projects")
	folders, err := os.ReadDir(projects)
	if err != nil {
		return false, errors.Is(err, fs.ErrNotExist)
	}
	for _, folder := range folders {
		if _, err := os.Stat(filepath.Join(projects, folder.Name(), command[i+1]+".jsonl")); err == nil {
			return true, true
		}
	}
	return false, true
}

// continueSession resumes the session the plugin last recorded, which is another than the one chosen at the start after /clear
// or /resume. Claude Code writes a session's transcript at its first message: before that there is none to resume.
func (claudeAdapter) continueSession(command, environ []string) ([]string, bool) {
	line := WithoutPromptWord(command)
	state, err := readClaudeSession(getenv(environ, ClaudeStateEnv))
	i := slices.Index(line, "--session-id")
	if err != nil || i < 0 || i+1 >= len(line) || state.Session == "" {
		return withoutFlags(line, nil, []string{"--session-id"}), false
	}
	if _, err := os.Stat(state.Transcript); err != nil {
		return withoutFlags(line, nil, []string{"--session-id"}), false
	}
	line = slices.Clone(line)
	line[i], line[i+1] = "--resume", state.Session
	return line, true
}

// getenv is the value environ gives name, the last one of several.
func getenv(environ []string, name string) string {
	value := ""
	for _, entry := range environ {
		if key, v, ok := strings.Cut(entry, "="); ok && envname.Equal(key, name, envname.CaseInsensitive) {
			value = v
		}
	}
	return value
}

// ClaudeStateSuffix names, after the prompt file, the file the Claude Code plugin records its state in.
const ClaudeStateSuffix = ".claude"

// readClaudeState is the plugin's record at path; started is false while the plugin has written none.
func readClaudeState(path string) (state claudeState, started bool, err error) {
	if path == "" {
		return claudeState{}, false, nil
	}
	raw, err := os.ReadFile(path)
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

// claudeAsk is what an Attention request says the Claude Code agent of prompt waits for, "" when it asks nothing or is none. A
// permission is named by its tool alone, as omp's: the command stays on this host.
func claudeAsk(prompt string) string {
	if prompt == "" {
		return ""
	}
	state, _, err := readClaudeState(prompt + ClaudeStateSuffix)
	if err != nil {
		return ""
	}
	return approvalText(state.Ask, claudeAskMax)
}
