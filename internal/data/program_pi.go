package data

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/data/piext"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// PiExtensionFolder is the folder under tern-kata's state folder the pi extension is written to.
const PiExtensionFolder = "pi"

// piSessionFlags are the flags of pi that pick the session themselves, or keep none.
var piSessionFlags = []string{"--session-id", "--session", "--continue", "-c", "--resume", "-r", "--fork", "--no-session"}

// piTail is how much of a session file's end is read for its last message.
const piTail = 256 << 10

// piAdapter is pi. Its extension listens for messages, and pi has no tool that asks a question.
type piAdapter struct {
	plainAdapter
	g *Gateway
}

// prepareStart chooses the session, so that a later start can continue it, and loads the extension, which writes the session's
// path beside the prompt file and delivers to an agent with an address. The live inbox of kata's own pi plugin is off beside
// it: each message would otherwise come twice.
func (piAdapter) prepareStart(_ context.Context, start programStart) (programLaunch, error) {
	var launch programLaunch
	if !ompext.HasFlag(start.args, piSessionFlags...) {
		launch.sessionID = piSessionID()
		launch.args = []string{"--session-id", launch.sessionID}
	}
	extension, err := piext.Install(filepath.Join(start.folder, PiExtensionFolder))
	if err != nil {
		return programLaunch{}, fmt.Errorf("write the agent's pi extension: %w", err)
	}
	launch.args = append(launch.args, "-e", extension)
	if start.listens {
		launch.env = []string{"KATA_PI_LIVE_INBOX=0"}
	}
	return launch, nil
}

// piSessionID is a random UUID (version 4), the form pi gives its own sessions.
func piSessionID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// interrupt types Escape: it ends a working pi turn and keeps the session, while a signal ends pi itself.
func (a piAdapter) interrupt(ctx context.Context, block string) error {
	_, err := a.g.ternOnBlock(ctx, block, []string{"send", block, "keys", "escape", "--json"})
	return err
}

// ownSession tells a command with a flag that picks the session. --session-id is not told apart: the start adds it, and one a
// person configured names a session the extension records like any other.
func (piAdapter) ownSession(command, _ []string) ([]string, bool) {
	if !ompext.HasFlag(command[1:], piSessionFlags[1:]...) {
		return nil, false
	}
	return withoutFlags(WithoutPromptWord(command), []string{"-c", "--continue"}, nil), true
}

// sent: pi writes a session file from the first answer on.
func (piAdapter) sent(command, _ []string) bool {
	_, err := os.Stat(piSessionFile(promptWord(command)))
	return err == nil
}

// unsent: the extension says when a turn starts, and pi writes a session file from the first answer on.
func (piAdapter) unsent(command, _ []string) bool {
	prompt := promptWord(command)
	if turnReported(prompt) {
		return false
	}
	session := piSessionFile(prompt)
	if session == "" {
		return true
	}
	_, err := os.Stat(session)
	return errors.Is(err, fs.ErrNotExist)
}

// continueSession continues the session the extension last named, which is another than the one chosen at the start when the
// person opened one in pi. pi writes a session file only at its first answer: a named session without one is not there to
// continue, and the one before it is not the person's any more.
func (piAdapter) continueSession(command, _ []string) ([]string, bool) {
	line := withoutFlags(WithoutPromptWord(command), nil, []string{"--session-id"})
	session := piSessionFile(promptWord(command))
	if _, err := os.Stat(session); err != nil {
		return line, false
	}
	at := slices.IndexFunc(command, func(a string) bool { return a == "--session-id" || strings.HasPrefix(a, "--session-id=") })
	if at < 0 {
		at = len(line)
	}
	return slices.Insert(line, at, "--session", session), true
}

// piSessionFile is the session file the extension named beside the prompt file, "" while it named none.
func piSessionFile(prompt string) string {
	named, err := os.ReadFile(prompt + AgentSessionSuffix)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(named))
}

// providerError is read from the session file, whose path the extension writes beside the prompt file: the agent stopped on a
// refusal when the last message is an answer that ended in one. pi records no HTTP status.
func (piAdapter) providerError(_ context.Context, e model.AgentEntry) (int, string, error) {
	tail, err := readTail(piSessionFile(e.PromptFile), piTail)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return 0, "", err
	}
	for _, line := range slices.Backward(bytes.Split(tail, []byte("\n"))) {
		var entry struct {
			Type    string `json:"type"`
			Message struct {
				Role         string `json:"role"`
				StopReason   string `json:"stopReason"`
				ErrorMessage string `json:"errorMessage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "message" {
			continue
		}
		if entry.Message.Role != "assistant" || entry.Message.StopReason != "error" {
			return 0, "", nil
		}
		return 0, entry.Message.ErrorMessage, nil
	}
	return 0, "", nil
}

// readTail is the last max bytes of the file at path, the whole of a shorter one.
func readTail(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > max {
		if _, err := f.Seek(-max, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(f)
}
