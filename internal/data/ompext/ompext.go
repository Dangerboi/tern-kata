// Package ompext holds tern-kata's omp extension, tern-kata.ts, and the one rule for loading it: the Pane's agents and the
// worker's runs both ask here whether a program is omp, which flag loads the extension, and where the file goes. It also makes
// the close-transcript decision for an agent's environment (WithCloseTranscript), which needs the version of the kata CLI on
// the PATH (PathKataVersion, KataCLIVersion); the Pane's version watch runs the same lookup.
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

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/kataversion"
	"github.com/Dangerboi/tern-kata/internal/program"
)

// Source is tern-kata.ts: in an omp agent it names the session to `kata close` (KATA_TRANSCRIPT_AGENT and
// KATA_TRANSCRIPT_SESSION_ID) and, given an Agent address, delivers the messages written to it.
//
//go:embed tern-kata.ts
var Source []byte

const FileName = "tern-kata.ts"

// Follow is follow.ts, the rules for what an agent hears. The extension imports it, so it is written beside it, and tern-kata's
// plugins for the other programs hold their own copy.
//
//go:embed follow.ts
var Follow []byte

const FollowFileName = "follow.ts"

const Program = string(program.Omp)

// IsOmp is for what is about omp itself: its extension and its session files. A question about what tern-kata can do with an
// agent asks internal/program for the ability.
func IsOmp(command string) bool { return program.Of([]string{command}) == program.Omp }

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
	// follow.ts goes first: the extension must never stand without it.
	if err := WriteChanged(filepath.Join(filepath.Dir(path), FollowFileName), Follow); err != nil {
		return "", err
	}
	if err := WriteChanged(path, Source); err != nil {
		return "", err
	}
	return path, nil
}

// WriteChanged puts data at path, private to the user, unless the file already holds it.
func WriteChanged(path string, data []byte) error {
	if held, err := os.ReadFile(path); err == nil && bytes.Equal(held, data) {
		return nil
	}
	return atomicfile.Write(path, data, atomicfile.Options{Mode: 0o600, DirMode: 0o700})
}

// PromptFileEnv names the agent's prompt file for the extension, which writes the session path beside it, when the agent's
// command line has no `@<prompt file>` word: a chat Tern reopened, whose line the reopen hook gave back without it.
const PromptFileEnv = "TERN_KATA_PROMPT_FILE"

// CloseTranscriptEnv is the variable that turns the extension's close-transcript switch on, for an agent whose kata CLI
// predates AutoValue. kata records the session an agent names (KATA_TRANSCRIPT_AGENT, KATA_TRANSCRIPT_SESSION_ID) only when
// [close.transcript] enabled is true in its config.toml, or KATA_CLOSE_TRANSCRIPT_ENABLED says so for one process; the
// extension sets that switch with the names when this variable is CloseTranscriptOnValue in its environment, and removes it
// when the session has no usable id (kata warns on every close that has the switch on and names no session). The variable
// also marks a KataSwitch as tern-kata's own: it carries AutoValue beside KataSwitch=AutoValue, and CloseTranscriptOnValue
// beside the extension's KataSwitch=true, so a program started from that agent's shell can tell the switch from a user's
// (oursSwitch). The extension acts on CloseTranscriptOnValue only.
const CloseTranscriptEnv = "TERN_KATA_CLOSE_TRANSCRIPT"

// CloseTranscriptOnValue is the value CloseTranscriptEnv carries when the decision is on: KataSwitch is the extension's to set.
const CloseTranscriptOnValue = "on"

// transcriptAgentEnv and transcriptSessionEnv are the variables kata reads for the session a close cites; tern-kata.ts sets them
// in an omp agent's environment.
const (
	transcriptAgentEnv   = "KATA_TRANSCRIPT_AGENT"
	transcriptSessionEnv = "KATA_TRANSCRIPT_SESSION_ID"
)

// KataSwitch is kata's own variable for the same decision, which a user may set; CloseTranscriptOpen leaves the choice to it.
const KataSwitch = "KATA_CLOSE_TRANSCRIPT_ENABLED"

// AutoValue is the KataSwitch value from kata closeTranscriptAutoFloor on: a close attaches the session when one is named and
// closes without a warning when none is. An older kata CLI reads the variable as a boolean: its close warns and skips the
// attachment, so the session is never recorded.
const AutoValue = "auto"

// closeTranscriptAutoFloor is the first kata release whose CLI reads AutoValue (kenn-io/kata#1163).
const closeTranscriptAutoFloor = "v0.24.0"

// KataRunWaitDelay is how long a killed kata's output pipes may stay open before a run gives up on them.
const KataRunWaitDelay = 2 * time.Second

// VersionRunTimeout bounds a program's answer to a version query: `kata version --json` here, and `--version` for the Pane's
// version watch in the data package.
const VersionRunTimeout = 10 * time.Second

// CloseTranscriptOpen reports whether the user left the choice open for the agent whose environment is environ: the choice stays
// with the user when the environment sets KATA_CLOSE_TRANSCRIPT_ENABLED to a non-blank value (kata reads a blank one as unset) or
// the config.toml of its kata home (KATA_HOME, else ~/.kata) has an `enabled` key (named in any letter case, as kata reads it)
// under [close.transcript], or under any [close.transcript.project.<name>] when the kata CLI reads Project entries (kata's
// environment override replaces every Project's mode, so a Project's own choice would be lost). Project entries came with
// kata v0.24.0 (closeTranscriptAutoFloor); a CLI known to be older reads only the top-level key, so there they do not count.
// kataVersion is asked only when a Project entry is the one thing that would decide. A version that is not known to be older
// (see compareToAutoFloor: unreadable, a timeout, v0.24.0 or a pre-release or build of it) counts the Project entry as a
// decision: the toggling switch would override every Project's mode in a kata that reads them. No such file means open; an
// unreadable or invalid file means decided, so the file stays in charge and kata warns about it on its own.
func CloseTranscriptOpen(environ []string, caseInsensitive bool, kataVersion func() string) bool {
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
			Transcript struct {
				Enabled any `toml:"enabled"`
				Project map[string]struct {
					Enabled any `toml:"enabled"`
				} `toml:"project"`
			} `toml:"transcript"`
		} `toml:"close"`
	}
	if err := toml.Unmarshal(text, &doc); err != nil {
		return false
	}
	if doc.Close.Transcript.Enabled != nil {
		return false
	}
	for _, project := range doc.Close.Transcript.Project {
		if project.Enabled != nil {
			return compareToAutoFloor(kataVersion()) == autoFloorOlder
		}
	}
	return true
}

// autoFloorOrder is where a kata CLI version stands against closeTranscriptAutoFloor.
type autoFloorOrder int

const (
	autoFloorUnknown autoFloorOrder = iota // not a version (empty or unparsable)
	autoFloorOlder                         // a release before closeTranscriptAutoFloor
	autoFloorReached                       // closeTranscriptAutoFloor or later, as a release, pre-release or build
)

// compareToAutoFloor places version against closeTranscriptAutoFloor by its base version alone, pre-release and build parts
// stripped, so v0.24.0-rc.1 and a build after the release (v0.24.0-7-gf6d2aaeb, kata's `git describe`) both count as
// autoFloorReached, and v0.23.2-3-gabc as autoFloorOlder. The Project-entry decision (CloseTranscriptOpen) and the choice between
// AutoValue and the toggling variable (WithCloseTranscript) both read it, so they agree on every version.
func compareToAutoFloor(version string) autoFloorOrder {
	if kataversion.Base(version) == "" {
		return autoFloorUnknown
	}
	if !kataversion.AtLeast(version, closeTranscriptAutoFloor) {
		return autoFloorOlder
	}
	return autoFloorReached
}

// KataCLIVersion is the version `kata version --json` of the kata at path names, "" when it names none; ran is false when the
// run itself failed (a timeout among them). The Pane's version watch runs it too (data.Gateway), so both call this one function, each running its own process.
func KataCLIVersion(ctx context.Context, kata string) (version string, ran bool) {
	ctx, cancel := context.WithTimeout(ctx, VersionRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, kata, "version", "--json")
	cmd.WaitDelay = KataRunWaitDelay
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
	return kataversion.Semver(answer.Version), true
}

// PathKataVersion is the version of the `kata` on the PATH tern-kata starts the agent with, "" when there is none or it names
// no version. omp runs `kata` in a login shell that may order PATH differently, so this is the CLI the agent's `kata close`
// runs only when the two agree. A cancelled ctx ends the run at once.
func PathKataVersion(ctx context.Context) string {
	kata, err := exec.LookPath("kata")
	if err != nil {
		return ""
	}
	version, _ := KataCLIVersion(ctx, kata)
	return version
}

// WithCloseTranscript returns env for a child with the close-transcript decision made afresh: an inherited CloseTranscriptEnv
// is dropped, and for an omp program (the extension, which names the session, loads only there) when CloseTranscriptOpen says
// the user left the choice open for decideFrom (the environment the child's kata commands will read) the child gets
// KataSwitch=AutoValue with CloseTranscriptEnv=AutoValue if kataVersion() is closeTranscriptAutoFloor or newer
// (compareToAutoFloor), so kata itself decides per close, else CloseTranscriptEnv=CloseTranscriptOnValue, which has the
// extension toggle the switch with the session id. A KataSwitch in decideFrom that carries tern-kata's marker (oursSwitch: set
// by tern-kata or its extension for the agent this one was started from, not by a user) is no decision for any program: it is
// removed from the child's environment, and an omp child decides afresh without it. Any other agent gets neither, and loses
// an inherited KATA_TRANSCRIPT_AGENT and KATA_TRANSCRIPT_SESSION_ID (the extension of an omp agent it was started from set
// them, never its user): it names no session through tern-kata, and a switch would make kata record whatever session its
// environment names. A KataSwitch without the marker may be the user's and stays. A version that cannot be read counts as
// older. kataVersion runs at most once, and only when the choice is open or a Project entry in kata's config could decide it.
func WithCloseTranscript(program string, env, decideFrom []string, caseInsensitive bool, kataVersion func() string) []string {
	out := envname.Without(env, caseInsensitive, CloseTranscriptEnv)
	if oursSwitch(decideFrom, caseInsensitive) {
		out = envname.Without(out, caseInsensitive, KataSwitch)
		decideFrom = envname.Without(decideFrom, caseInsensitive, KataSwitch)
	}
	if !IsOmp(program) {
		return envname.Without(out, caseInsensitive, transcriptAgentEnv, transcriptSessionEnv)
	}
	version, asked := "", false
	once := func() string {
		if !asked {
			version, asked = kataVersion(), true
		}
		return version
	}
	if !CloseTranscriptOpen(decideFrom, caseInsensitive, once) {
		return out
	}
	if compareToAutoFloor(once()) == autoFloorReached {
		return append(envname.Without(out, caseInsensitive, KataSwitch), KataSwitch+"="+AutoValue, CloseTranscriptEnv+"="+AutoValue)
	}
	return append(out, CloseTranscriptEnv+"="+CloseTranscriptOnValue)
}

// oursSwitch reports whether environ holds a KataSwitch that its CloseTranscriptEnv marks as set by tern-kata or its extension.
func oursSwitch(environ []string, caseInsensitive bool) bool {
	var marker, value string
	for _, kv := range environ {
		name, v, _ := strings.Cut(kv, "=")
		switch envname.Key(name, caseInsensitive) {
		case CloseTranscriptEnv:
			marker = v
		case KataSwitch:
			value = v
		}
	}
	return (marker == AutoValue && value == AutoValue) || (marker == CloseTranscriptOnValue && value == "true")
}
