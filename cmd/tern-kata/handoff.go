package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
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
// plan.AgentCrunch sets TERN_KATA_CRUNCH to the run it leads and TERN_KATA_BIN to this tern-kata binary; inherited values of both
// are always dropped, so an agent started from a lead's shell is not taken for a lead.
// plan.AgentCrunchWorker sets TERN_KATA_CRUNCH_WORKER and TERN_KATA_BIN for the agent a run started on an Issue; an inherited
// value is dropped, so no other agent reports as that one.
// plan.AgentPromptFile sets ompext.PromptFileEnv; an inherited value is always dropped, so only the wrapper's own block names one.
// plan.AgentEnv is set last, over an inherited value of the same name.
// OSC7577_TOKEN is always dropped (run already takes it out of this process, through resume.New): without it omp reports no OSC 7577
// resume of its own, and Tern's restore of the Pane's command line, which runs the wrapper again, brings the agent back through the
// reopen hook. With the token, Tern 1.0.4 leaves the chat to the hook only when the report's command is a program named omp (a
// compiled omp found on PATH). An omp run as a script reports `bun .../cli.ts --restore`, which Tern runs itself, hook or not:
// without the wrapper, and continuing an interrupted turn.
func agentEnv(environ []string, plan LaunchPlan, caseInsensitive bool) []string {
	dropped := []string{"KATA_REF", "KATA_INBOX_USER", "KATA_TEAMMATE", "TERN_KATA_MESSAGE_FROM", "TERN_KATA_VERIFIED_SENDERS", ompext.PromptFileEnv, "OSC7577_TOKEN", "TERN_KATA_CRUNCH", "TERN_KATA_BIN", crunchWorkerEnv, data.ClaudeStateEnv}
	if plan.Actor != "" {
		dropped = append(dropped, "KATA_AUTHOR")
	}
	block := ""
	if plan.AgentAddressPrefix != "" {
		dropped = append(dropped, "KATA_OMP_LIVE_INBOX", "TERN_KATA_FORWARD_COMMENTS", "TERN_KATA_COORDINATOR", "TERN_KATA_COORDINATING", "KATA_CLAUDE_LIVE_INBOX", "KATA_PI_LIVE_INBOX")
		block = strings.TrimSpace(envValue(environ, "TERN_PANE", caseInsensitive))
	}
	env := envname.Without(environ, caseInsensitive, dropped...)
	if plan.Actor != "" {
		env = append(env, "KATA_AUTHOR="+plan.Actor)
	}
	if plan.AgentRef != "" {
		env = append(env, "KATA_REF="+plan.AgentRef)
	}
	if plan.AgentCrunch != "" {
		env = append(env, "TERN_KATA_CRUNCH="+plan.AgentCrunch, "TERN_KATA_BIN="+resumeProgram())
	}
	if plan.AgentCrunchWorker != "" {
		env = append(env, crunchWorkerEnv+"="+plan.AgentCrunchWorker, "TERN_KATA_BIN="+resumeProgram())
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
	// The program's own variables replace inherited ones.
	for _, pair := range plan.AgentEnv {
		name, _, _ := strings.Cut(pair, "=")
		env = append(envname.Without(env, caseInsensitive, name), pair)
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

// paneHelloWait is how long the Pane waits for Tern's answer to its hello. A Tern that is busy when the Pane starts, or when it
// comes back from an editor, can take longer than the SDK's one second, and the Pane then took it for a terminal without TSP.
// Another terminal does not sit the wait out: outside tmux the SDK asks for the device attributes with the hello, and a
// terminal that answers those first is refused at once. What waits this long before `kata tui` opens is a terminal that
// answers neither, and a tmux session that still carries Tern's mark (@tern-tsp) with no Tern drawing it. The tmux commands
// before the hello share a limit of the same length (paneTmux), so inside a slow or hung tmux the wait can be twice as long.
const paneHelloWait = 5 * time.Second

func editorOptions() tern.Options {
	opts := tern.Options{App: "tern-kata", Version: buildVersion(), Features: []string{tern.FeatureEdit, tern.FeatureUndo}, Timeout: paneHelloWait}
	paneInput(&opts)
	return opts
}

// tmuxUndoWait is the SDK's own limit for a tmux command. It stays the limit of what runs when a session closes, so a hung
// tmux does not hold up quitting or opening the editor for longer. A variable so a test on a loaded machine can give its
// stand-in tmux longer to start.
var tmuxUndoWait = 500 * time.Millisecond

// tmuxPipeWait is how long a tmux command's output is read after its process ended: a wrapper script's child can keep it open.
const tmuxPipeWait = 100 * time.Millisecond

// paneTmux sets opts to run tmux for one connect. What Connect asks before the hello shares the limit of before, which is
// longer than the SDK's 500 ms because a busy machine can take longer and the SDK then takes tmux for a terminal without TSP;
// before ends with the wait, so whatever ends the wait ends the command too. From the hello on, each command has tmuxUndoWait.
func paneTmux(before context.Context, hello *helloWriter, opts *tern.Options) {
	if os.Getenv("TMUX") == "" {
		return
	}
	undo := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), tmuxUndoWait)
		defer cancel()
		return runTmux(ctx, args...)
	}
	opts.RunTmux = func(args ...string) (string, error) {
		if hello.started() {
			return undo(args...)
		}
		answer, err := runTmux(before, args...)
		// A set-option that was cut short may have reached tmux, and the SDK restores only what it saw succeed.
		if err != nil && args[0] == "set-option" {
			_, _ = undo("set-option", "-pu", "-t", os.Getenv("TMUX_PANE"), "allow-set-title")
		}
		return answer, err
	}
}

// helloWriter owns whether the hello goes out or the wait is over: a session's first write is the hello, and it is refused
// when waiting has ended by then. A hello that is not sent has no answer to reach the shell.
type helloWriter struct {
	w       io.Writer
	waiting context.Context

	mu sync.Mutex
	// first is set by the first write, refused or not: what the SDK asks tmux from then on only undoes.
	first bool
}

var errHelloRefused = errors.New("the wait for Tern ended before the hello")

func (h *helloWriter) Write(p []byte) (int, error) {
	h.mu.Lock()
	refused := !h.first && h.waiting.Err() != nil
	h.first = true
	h.mu.Unlock()
	if refused {
		return 0, errHelloRefused
	}
	return h.w.Write(p)
}

func (h *helloWriter) started() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.first
}

// endUnsent ends the wait if the hello has not gone out, and reports whether it did.
func (h *helloWriter) endUnsent(end context.CancelFunc) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.first {
		end()
	}
	return !h.first
}

func runTmux(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "tmux", args...)
	ownProcessGroup(cmd)
	cmd.WaitDelay = tmuxPipeWait
	out, err := cmd.Output()
	// Go reports ErrWaitDelay only for a command that succeeded.
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return string(out), err
}

var (
	// errCtrlC is connectTern's answer at the start when the person pressed Ctrl+C before the Pane had the input.
	errCtrlC = errors.New("ended with Ctrl+C before the Pane was drawn")
	// errWaitStopped is connectTern's answer when the end of the terminal's input or a stop signal ended the wait for Tern.
	errWaitStopped = errors.New("stopped while waiting for Tern")
)

// ctrlCGrace is how long a Ctrl+C at the start still lets Tern's answer to the hello arrive, so that a late answer is not
// typed at the shell's prompt. One that comes later than this still is.
const ctrlCGrace = time.Second

// connectTern is tern.Connect for a Pane that has nothing on screen: what is typed or pasted until it returns is dropped, so
// it does not act on a Pane the person had not seen. The end of the input and ctx end the wait at once. A start passes the
// SIGINT its caller owns as interrupts, which is only read here: Ctrl+C then ends the start (errCtrlC, at once before the
// hello and within ctrlCGrace after), and the stop gate is held for the wait. When the Pane comes back from an editor,
// interrupts is nil and Ctrl+C is dropped like any other key, as it may have been meant for the editor; SIGINT and the gate
// are then editInTerminal's.
func connectTern(ctx context.Context, opts tern.Options, interrupts <-chan os.Signal) (*tern.Session, error) {
	waiting, cancel := context.WithCancel(ctx)
	defer cancel()
	hello := &helloWriter{w: cmp.Or[io.Writer](opts.Out, os.Stdout), waiting: waiting}
	opts.Out = hello

	var ctrlC atomic.Bool
	pressed := func() {
		if interrupts == nil || ctrlC.Swap(true) {
			return
		}
		if !hello.endUnsent(cancel) {
			time.AfterFunc(ctrlCGrace, cancel)
		}
	}
	heard := func() {}
	if interrupts != nil {
		// Where Ctrl+C is an interrupt (Windows' console until connected) it must not end ctx while it is read here. Without
		// the grace, a later one, which the console may forward late, still ends the Pane.
		heard = readInterrupts(interrupts, pressed, paneGate.holdWithoutGrace())
	}
	connected := paneWaiting(&opts, pressed, cancel)
	before, done := context.WithTimeout(waiting, paneHelloWait)
	defer done()
	paneTmux(before, hello, &opts)

	session, err := tern.Connect(waiting, opts)
	if err == nil {
		if err = connected(); err != nil {
			session.Close()
			session = nil
		}
	}
	if session != nil {
		// With its context already cancelled, Next hands out what is queued and then returns. An input error stays for the
		// Pane's own reads, and resize, theme and motion changes are in the session's caps already.
		queued, drained := context.WithCancel(context.Background())
		drained()
		for {
			in, err := session.Next(queued)
			if err != nil {
				break
			}
			if key, ok := in.(tern.Key); ok && key.Name == "c" && key.Ctrl && !key.Alt && !key.Shift && !key.Meta {
				pressed()
			}
		}
	}
	// An interrupt already received is part of this wait.
	heard()
	// The Ctrl+C and Tern's answer can arrive together: the mark decides, whatever Connect returned.
	switch {
	case ctrlC.Load():
		err = errCtrlC
	case waiting.Err() != nil:
		err = errWaitStopped
	case err == nil:
		return session, nil
	}
	if session != nil {
		session.Close()
	}
	return nil, err
}

// readInterrupts calls pressed for each of interrupts until the returned heard, which opens the gate with release and returns
// once the ones received by then have been handled.
func readInterrupts(interrupts <-chan os.Signal, pressed, release func()) (heard func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-interrupts:
				pressed()
			case <-quit:
				return
			}
		}
	}()
	return func() {
		close(quit)
		<-done
		// The gate goes before the last look, so that no interrupt is swallowed: one from here on also ends the Pane's context.
		release()
		select {
		case <-interrupts:
			pressed()
		default:
		}
	}
}

// stopHearing gives SIGINT back and reports whether one raised before that is still unread. signal.Stop returns only once
// those have been delivered.
func stopHearing(interrupts chan os.Signal) (waiting bool) {
	signal.Stop(interrupts)
	select {
	case <-interrupts:
		return true
	default:
		return false
	}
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
// as it is and the refusal comes back as the result. When the editor succeeded but the Pane does not take the text, because
// resuming failed or a stop came, the file stays and its path is printed, and named in the error if there is one.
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
	// Once the editor has left the terminal cooked, another Ctrl+C is a SIGINT. It is caught, not ignored, which the editor
	// would inherit, and nothing reads it.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	err = t.Suspend(func() { result, kept = editDraft(draft, editor, build) })
	// A stop can arrive just after the Pane is back: it then ends before it takes the text.
	stopped := t.ctx.Err() != nil || errors.Is(err, errWaitStopped)
	if kept != "" && (err != nil || stopped) {
		what := "could not reconnect to Tern"
		if stopped {
			what = "stopped before the Pane took your edit"
		}
		fmt.Fprintf(os.Stderr, "tern-kata: %s; your edited Draft is kept in %s\n", what, kept)
		if err != nil {
			err = fmt.Errorf("%w; your edited Draft is kept in %s", err, kept)
		}
		return result, err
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
