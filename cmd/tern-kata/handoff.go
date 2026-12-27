package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/teammate"
	"github.com/Dangerboi/tern-kata/internal/view"
	"github.com/stencil-hq/tern/sdk/go/tern"
)

func childEnv(environ []string, actor string, caseInsensitive bool) []string {
	if actor == "" {
		return environ
	}
	return append(envname.Without(environ, caseInsensitive, "KATA_AUTHOR"), "KATA_AUTHOR="+actor)
}

// routedEnv returns environ with the agent's kata daemon set from route: the names route.Env drops are removed (names compare
// case-insensitively on Windows), then its entries are added. A zero route returns environ unchanged. A refused route is a
// subcommandError (exit 1): the command line was understood and the agent never started, which is not the Pane's start failure.
func routedEnv(environ []string, route data.AgentRoute, caseInsensitive bool) ([]string, error) {
	set, unset, err := route.Env("")
	if err != nil {
		return nil, subcommandError{fmt.Errorf("agent: %w", err)}
	}
	for _, kv := range set {
		name, _, _ := strings.Cut(kv, "=")
		unset = append(unset, name)
	}
	if len(unset) == 0 {
		return environ, nil
	}
	return append(envname.Without(environ, caseInsensitive, unset...), set...), nil
}

// launchEnv is the environment the agent plan starts with: environ with the close-transcript decision made for this launch
// (ompext.WithCloseTranscript) and agentEnv applied. The decision looks at the kata CLI on the PATH, which takes a moment;
// Ctrl+C during it ends tern-kata by Go's default, and the lookup is bounded by ompext.VersionRunTimeout.
func launchEnv(plan LaunchPlan, environ []string) []string {
	return launchEnvWith(plan, environ, func() string { return ompext.PathKataVersion(context.Background()) })
}

// launchEnvWith is launchEnv with the version lookup passed in: kataVersion names the kata CLI the agent's commands run. In
// environ the route's KATA_HOME is the home they use.
func launchEnvWith(plan LaunchPlan, environ []string, kataVersion func() string) []string {
	withTranscript := ompext.WithCloseTranscript(plan.Operands[0], environ, environ, envname.CaseInsensitive, kataVersion)
	return agentEnv(withTranscript, plan, envname.CaseInsensitive)
}

// agentEnv returns environ for the agent plan runs: KATA_AUTHOR set to plan.Actor as childEnv does (left as inherited when it is
// empty), no inherited KATA_REF, KATA_INBOX_USER or KATA_TEAMMATE (the person's own inbox and teammate are not the agent's), and
// KATA_REF set to plan.AgentRef when it is not empty. An Agent address prefix (the agent loads tern-kata's omp extension) sets
// KATA_OMP_LIVE_INBOX=0, so kata-omp leaves live delivery to the extension, and in a block KATA_INBOX_USER to the agent's Agent
// address, from the block id in TERN_PANE, and KATA_TEAMMATE to <name>-<block id>, so its comments and requests carry its own
// teammate name; a name kata would refuse leaves KATA_TEAMMATE unset. plan.AgentForwardComments sets
// TERN_KATA_FORWARD_COMMENTS=1, which the extension reads, only when KATA_TEAMMATE is set (without it the agent's own comments
// would be forwarded back to it); an inherited value is dropped. plan.AgentMessageFrom sets TERN_KATA_MESSAGE_FROM (comma-separated)
// and plan.AgentVerifiedSenders (asked of the daemon only when there is a --message-from) TERN_KATA_VERIFIED_SENDERS=1, which the extension reads for whose messages it acts on; inherited values
// of both are dropped, so a person's shell cannot widen what the agent trusts. plan.AgentCoordinator sets TERN_KATA_COORDINATOR and
// plan.AgentCoordinating TERN_KATA_COORDINATING=1, with an address prefix only, which also drops inherited values of both.
// plan.AgentPromptFile sets ompext.PromptFileEnv; an inherited value is always dropped, so only the wrapper's own block names one.
// OSC7577_TOKEN is always dropped (run already takes it out of this process, through resume.New): without it omp reports no OSC 7577
// resume of its own, and Tern's restore of the Pane's command line, which runs the wrapper again, brings the agent back through the
// reopen hook. With the token, Tern 1.0.4 leaves the chat to the hook only when the report's command is a program named omp (a
// compiled omp found on PATH). An omp run as a script reports `bun .../cli.ts --restore`, which Tern runs itself, hook or not:
// without the wrapper, and continuing an interrupted turn.
func agentEnv(environ []string, plan LaunchPlan, caseInsensitive bool) []string {
	dropped := []string{"KATA_REF", "KATA_INBOX_USER", "KATA_TEAMMATE", "TERN_KATA_MESSAGE_FROM", "TERN_KATA_VERIFIED_SENDERS", ompext.PromptFileEnv, "OSC7577_TOKEN"}
	if plan.Actor != "" {
		dropped = append(dropped, "KATA_AUTHOR")
	}
	block := ""
	if plan.AgentAddressPrefix != "" {
		dropped = append(dropped, "KATA_OMP_LIVE_INBOX", "TERN_KATA_FORWARD_COMMENTS", "TERN_KATA_COORDINATOR", "TERN_KATA_COORDINATING")
		block = strings.TrimSpace(envValue(environ, "TERN_PANE", caseInsensitive))
	}
	env := envname.Without(environ, caseInsensitive, dropped...)
	if plan.Actor != "" {
		env = append(env, "KATA_AUTHOR="+plan.Actor)
	}
	if plan.AgentRef != "" {
		env = append(env, "KATA_REF="+plan.AgentRef)
	}
	if plan.AgentPromptFile != "" {
		env = append(env, ompext.PromptFileEnv+"="+plan.AgentPromptFile)
	}
	if plan.AgentAddressPrefix != "" {
		env = append(env, "KATA_OMP_LIVE_INBOX=0")
		if len(plan.AgentMessageFrom) > 0 {
			env = append(env, "TERN_KATA_MESSAGE_FROM="+strings.Join(plan.AgentMessageFrom, ","))
		}
		if plan.AgentVerifiedSenders {
			env = append(env, "TERN_KATA_VERIFIED_SENDERS=1")
		}
		if plan.AgentCoordinator != "" {
			env = append(env, "TERN_KATA_COORDINATOR="+plan.AgentCoordinator)
		}
		if plan.AgentCoordinating {
			env = append(env, "TERN_KATA_COORDINATING=1")
		}
		if block != "" {
			env = append(env, "KATA_INBOX_USER="+data.AgentAddress(plan.AgentAddressPrefix, block))
			name := plan.AgentAddressPrefix[strings.LastIndex(plan.AgentAddressPrefix, "/")+1:]
			if handle := name + "-" + block; teammate.Valid(handle) {
				env = append(env, "KATA_TEAMMATE="+handle)
				if plan.AgentForwardComments {
					env = append(env, "TERN_KATA_FORWARD_COMMENTS=1")
				}
			}
		}
	}
	return env
}

func envValue(environ []string, name string, caseInsensitive bool) string {
	value := ""
	for _, entry := range environ {
		if key, v, ok := strings.Cut(entry, "="); ok && envname.Equal(key, name, caseInsensitive) {
			value = v
		}
	}
	return value
}

// ternHelloWait is how long the Pane waits for Tern's answer to its hello in a pane of Tern. A Tern that is busy when the Pane
// starts can take longer than the SDK's one second, and the Pane then opened `kata tui` as if Tern had no TSP.
const ternHelloWait = 5 * time.Second

// helloWait is the wait for the hello's answer. Only a pane of Tern (TERM_PROGRAM=tern, which Tern sets for every pane's
// program) gets the long one: any other terminal passes the SDK's probe too and never answers, so the wait there is the time
// before `kata tui` opens, and stays the SDK's default (0).
func helloWait(getenv func(string) string) time.Duration {
	if getenv("TERM_PROGRAM") == "tern" {
		return ternHelloWait
	}
	return 0
}

func editorOptions() tern.Options {
	opts := tern.Options{App: "tern-kata", Version: buildVersion(), Features: []string{tern.FeatureEdit, tern.FeatureUndo}, Timeout: helloWait(os.Getenv)}
	paneInput(&opts)
	return opts
}

// editorSurfaceOptions are the Pane's surface options: Tern's sans face, in which machine strings take the mono span token.
// closable lets Tern close the Pane without asking; it is set only when kata's [tui].confirm_quit is false, so a Pane that
// asks before q quits is not lost to a close without warning.
func editorSurfaceOptions(closable bool) tern.SurfaceOptions {
	return tern.SurfaceOptions{ID: "kata", Mode: tern.Screen, Title: "tern-kata", Font: tern.FontSans, Discard: true, Closable: closable}
}

func openSurface(session *tern.Session, closable bool) (*tern.Surface, error) {
	surface, err := session.Open(editorSurfaceOptions(closable))
	if err != nil {
		return nil, err
	}
	if err := surface.Stylesheet("tern-kata", view.CSS); err != nil {
		surface.Close()
		return nil, err
	}
	return surface, nil
}

// resolveEditor is the editor command: $VISUAL, else $EDITOR, else vi as kata's own TUI falls back to. With none set and
// no vi on PATH it refuses, naming the variables to set.
func resolveEditor() (string, error) {
	if editor := cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR")); editor != "" {
		return editor, nil
	}
	if _, err := exec.LookPath("vi"); err != nil {
		return "", errors.New("no editor to open: set $VISUAL or $EDITOR")
	}
	return "vi", nil
}

// editInTerminal gives the terminal to the editor for the Draft and resumes the Pane. With no editor to run the Pane stays
// as it is and the refusal comes back as the result. When resuming fails after the editor succeeded, the edited text
// stays in its file, whose path is printed and named in the error.
func editInTerminal(t *terminal, draft model.OpenDraftEditor, build func(editor, file string) *exec.Cmd) (model.DraftEditorClosed, error) {
	editor, err := resolveEditor()
	if err != nil {
		// The refusal is the edit's result for the card to show; the Pane carries on.
		return model.DraftEditorClosed{UID: draft.UID, Text: draft.Text, Err: err}, nil
	}
	var result model.DraftEditorClosed
	var kept string
	// The editor owns the console: an interrupt meant for it must not end the Pane, until the Pane has reconnected.
	release := paneGate.hold()
	defer release()
	err = t.Suspend(func() { result, kept = editDraft(draft, editor, build) })
	if err != nil && kept != "" {
		fmt.Fprintf(os.Stderr, "tern-kata: could not reconnect to Tern; your edited Draft is kept in %s\n", kept)
		return result, fmt.Errorf("%w; your edited Draft is kept in %s", err, kept)
	}
	if kept != "" {
		os.Remove(kept)
	}
	return result, err
}

// dropEditorNewline undoes the final line break vi, vim and nano add on save: edited is original plus exactly one
// line break, and original did not end in one. Any other edit stays as typed.
func dropEditorNewline(original, edited string) string {
	if strings.HasSuffix(original, "\n") || strings.HasSuffix(original, "\r") {
		return edited
	}
	for _, br := range []string{"\n", "\r\n"} {
		if edited == original+br {
			return original
		}
	}
	return edited
}

// editDraft round-trips the Draft text through a temp file edited by the command build returns for editor. It returns
// the file's path only when the editor succeeded; the caller removes it once the text is safe.
func editDraft(cmd model.OpenDraftEditor, editor string, build func(editor, file string) *exec.Cmd) (model.DraftEditorClosed, string) {
	result := model.DraftEditorClosed{UID: cmd.UID, Text: cmd.Text}
	suffix := cmp.Or(cmd.Suffix, ".md")
	file, err := os.CreateTemp("", "tern-kata-Draft-*"+suffix)
	if err != nil {
		result.Err = err
		return result, ""
	}
	_, err = file.WriteString(cmd.Text)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(file.Name())
		result.Err = err
		return result, ""
	}
	process := build(editor, file.Name())
	process.Stdin = os.Stdin
	process.Stdout = os.Stdout
	process.Stderr = os.Stderr
	if err := process.Run(); err != nil {
		os.Remove(file.Name())
		result.Err = fmt.Errorf("editor %s: %w; original text kept", editor, err)
		return result, ""
	}
	text, err := os.ReadFile(file.Name())
	if err != nil {
		os.Remove(file.Name())
		result.Err = err
		return result, ""
	}
	result.Text = dropEditorNewline(cmd.Text, string(text))
	return result, file.Name()
}
