// Package ompext holds tern-kata's omp extension, tern-kata.ts, and the one rule for loading it: the Pane's agents and the
// worker's runs both ask here whether a program is omp, which flag loads the extension, and where the file goes.
package ompext

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"go.kenn.io/kit/consolewindow"
	"golang.org/x/mod/semver"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/envname"
)

// Source is tern-kata.ts: in an omp agent it names the session to `kata close` (KATA_TRANSCRIPT_AGENT and
// KATA_TRANSCRIPT_SESSION_ID) and, given an Agent address, delivers the messages written to it.
//
//go:embed tern-kata.ts
var Source []byte

const FileName = "tern-kata.ts"

const Program = "omp"

func IsOmp(program string) bool {
	base := filepath.Base(program)
	return strings.TrimSuffix(base, filepath.Ext(base)) == Program
}

// Argv is the omp flag and path that load the extension at path. omp refuses -e beside --trusted-extension, so an agent that
// trusts paths (args hold --trusted-extension, or the caller's `extensions` list does: trustsPaths) gets one more of those; omp
// keeps either under --no-extensions. omp refuses a relative trusted path, so path must be absolute.
func Argv(path string, args []string, trustsPaths bool) []string {
	if trustsPaths || HasFlag(args, "--trusted-extension") {
		return []string{"--trusted-extension", path}
	}
	return []string{"-e", path}
}

// HasFlag reports whether args hold any of flags, as `--flag` or `--flag=value`.
func HasFlag(args []string, flags ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		flag, _, _ := strings.Cut(a, "=")
		return slices.Contains(flags, flag)
	})
}

// Install puts the extension in folder and returns its absolute path. A file of other content (an older tern-kata's) is
// replaced; one already current is left alone. An agent already running keeps the extension it loaded.
func Install(folder string) (string, error) {
	path, err := filepath.Abs(filepath.Join(folder, FileName))
	if err != nil {
		return "", err
	}
	if held, err := os.ReadFile(path); err == nil && bytes.Equal(held, Source) {
		return path, nil
	}
	if err := atomicfile.Write(path, Source, atomicfile.Options{Mode: 0o600, DirMode: 0o700}); err != nil {
		return "", err
	}
	return path, nil
}

// PromptFileEnv names the agent's prompt file for the extension, which writes the session path beside it, when the agent's
// command line has no `@<prompt file>` word: a chat Tern reopened, whose line the reopen hook gave back without it.
const PromptFileEnv = "TERN_KATA_PROMPT_FILE"

// CloseTranscriptEnv is the variable that turns the extension's close-transcript switch on, for an agent whose kata CLI
// predates AutoValue. kata records the session an agent names (KATA_TRANSCRIPT_AGENT, KATA_TRANSCRIPT_SESSION_ID) only when
// [close.transcript] enabled is true in its config.toml, or KATA_CLOSE_TRANSCRIPT_ENABLED says so for one process; the
// extension sets that switch with the names when this variable is CloseTranscriptOnValue in its environment, and removes it
// when the session has no usable id (kata warns on every close that has the switch on and names no session).
const CloseTranscriptEnv = "TERN_KATA_CLOSE_TRANSCRIPT"

// CloseTranscriptOnValue is the value CloseTranscriptEnv carries when the decision is on.
const CloseTranscriptOnValue = "on"

// KataSwitch is kata's own variable for the same decision, which a user may set; CloseTranscriptOpen leaves the choice to it.
const KataSwitch = "KATA_CLOSE_TRANSCRIPT_ENABLED"

// AutoValue is the KataSwitch value from kata AutoKataVersion on: a close attaches the session when one is named and closes
// without a warning when none is. An older kata CLI reads the variable as a boolean: its close warns and skips the attachment, so the session is never recorded.
const AutoValue = "auto"

// AutoKataVersion is the first kata release whose CLI reads AutoValue (kenn-io/kata#1163).
const AutoKataVersion = "v0.24.0"

// CloseTranscriptOpen reports whether the user left the choice open for the agent whose environment is environ: the choice stays
// with the user when the environment sets KATA_CLOSE_TRANSCRIPT_ENABLED to a non-blank value (kata reads a blank one as unset) or
// the config.toml of its kata home (KATA_HOME, else ~/.kata) has an `enabled` key under [close.transcript]. No such file means
// open; an unreadable or invalid file means decided, so the file stays in charge and kata warns about it on its own.
func CloseTranscriptOpen(environ []string, caseInsensitive bool) bool {
	home := ""
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		name = envname.Key(name, caseInsensitive)
		switch name {
		case KataSwitch:
			if strings.TrimSpace(value) != "" {
				return false
			}
		case "KATA_HOME":
			home = value
		}
	}
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		home = filepath.Join(user, ".kata")
	}
	text, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	var doc struct {
		Close struct {
			Transcript map[string]any `toml:"transcript"`
		} `toml:"close"`
	}
	if err := toml.Unmarshal(text, &doc); err != nil {
		return false
	}
	_, set := doc.Close.Transcript["enabled"]
	return !set
}

// KataCLIVersion is the version `kata version --json` of the kata at path names, "" when it names none; ran is false when the
// run itself failed (a timeout among them).
func KataCLIVersion(ctx context.Context, kata string, timeout time.Duration) (version string, ran bool) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, kata, "version", "--json")
	cmd.WaitDelay = 2 * time.Second
	consolewindow.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	var answer struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(out, &answer) != nil {
		return "", true
	}
	if v := "v" + strings.TrimPrefix(strings.TrimSpace(answer.Version), "v"); semver.IsValid(v) {
		return v, true
	}
	return "", true
}

// PathKataVersion is the version of the `kata` on PATH, the CLI an agent's `kata close` runs; "" when there is none or it names
// no version.
func PathKataVersion() string {
	kata, err := exec.LookPath("kata")
	if err != nil {
		return ""
	}
	version, _ := KataCLIVersion(context.Background(), kata, 10*time.Second)
	return version
}

// WithCloseTranscript returns env for a child with the close-transcript decision made afresh: an inherited CloseTranscriptEnv
// is dropped, and when CloseTranscriptOpen says the user left the choice open for decideFrom (the environment the child's kata
// commands will read) the child gets KataSwitch=AutoValue if kataVersion() is AutoKataVersion or newer, so kata itself decides
// per close, else CloseTranscriptEnv=CloseTranscriptOnValue, which has the extension toggle the switch with the session id. A
// version that cannot be read counts as older, which is today's behaviour. kataVersion runs only when the choice is open.
func WithCloseTranscript(env, decideFrom []string, caseInsensitive bool, kataVersion func() string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return envname.Key(name, caseInsensitive) == CloseTranscriptEnv
	})
	if !CloseTranscriptOpen(decideFrom, caseInsensitive) {
		return out
	}
	if v := kataVersion(); v != "" && semver.Compare(v, AutoKataVersion) >= 0 {
		out = slices.DeleteFunc(out, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return envname.Key(name, caseInsensitive) == KataSwitch
		})
		return append(out, KataSwitch+"="+AutoValue)
	}
	return append(out, CloseTranscriptEnv+"="+CloseTranscriptOnValue)
}
