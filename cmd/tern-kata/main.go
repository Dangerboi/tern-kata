package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // zone database for hosts without one, such as Windows

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/program"
	"github.com/Dangerboi/tern-kata/internal/resume"
	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"go.kenn.io/kit/consolewindow"
	xterm "golang.org/x/term"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "tern-kata:", printable(err.Error()))
		os.Exit(exitStatus(err))
	}
}

// exitStatus is the status main exits with after err: 2 for a command line refused before anything ran, 128 plus the signal
// for a command a signal stopped, 4 for `worker supervised` naming a worker that already runs, 1 for any other failure of
// a subcommand (which never opens a Pane; `serve` counts as one, though it runs Panes for its clients), else 3.
// Pane contract with window.luau: the Pane title is `tern-kata` (set in run), the Pane's own failures exit 3 and a refused
// command line 2, as a Go panic does. The plugin reads 2 and 3 as "failed to start", 1 as either (Windows reports every
// failing launch as 1), and any other early failing status as "not installed", so a Pane failure must never exit 1.
func exitStatus(err error) int {
	if stopped, ok := errors.AsType[interrupted](err); ok {
		return stopped.status()
	}
	if _, ok := errors.AsType[usageError](err); ok {
		return 2
	}
	if _, ok := errors.AsType[supervisedHeld](err); ok {
		return 4
	}
	if _, ok := errors.AsType[subcommandError](err); ok {
		return 1
	}
	return 3
}

// stoppedBy is err, or interrupted when a signal ended the command: a command that wound down cleanly on it (a worker returns
// nil) was still stopped by it and exits 128 plus its number.
func stoppedBy(s os.Signal, err error) error {
	if s != nil {
		return interrupted{s, err}
	}
	return err
}

// versionInfo is the line `--version --json` prints.
type versionInfo struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Build      string `json:"build"`
	SelfUpdate bool   `json:"self_update"`
}

// printInfo prints what --version, --help and `completion` answer to out, and reports whether plan was one of them. A failed
// write is a subcommandError (exit 1) like every subcommand's, not the Pane's start failure.
func printInfo(plan LaunchPlan, out io.Writer) (bool, error) {
	switch {
	case plan.Version != "" && plan.VersionJSON:
		kind, selfUpdate := buildKind(version, plan.Version)
		line, err := json.Marshal(versionInfo{Name: "tern-kata", Version: plan.Version, Build: kind, SelfUpdate: selfUpdate})
		if err != nil {
			return true, err
		}
		_, err = fmt.Fprintln(out, string(line))
		return true, err
	case plan.Version != "":
		_, err := fmt.Fprintln(out, "tern-kata", plan.Version)
		return true, err
	case plan.Help:
		_, err := fmt.Fprint(out, usage)
		return true, err
	case plan.Subcommand == "completion":
		return true, writeCompletion(plan.Operands[0], out)
	}
	return false, nil
}

// applyPaneEnv makes pairs the Pane's whole daemon route. A Pane started with any --env (Tern's restore) runs in Tern's environment,
// not the shell's that carried the route, so every route variable the pairs do not give is removed first; with no --env the
// environment is left as the user's shell set it. Two exceptions, both so the route stays what the Pane ran on:
//   - KATA_AUTH_TOKEN stays when the final KATA_SERVER is the one the environment held (both empty counts), since the token was
//     for that server; any other server drops it.
//   - A KATA_HOME naming the default home is left unset: the same daemon, with the zero route a Pane on it always had, so the
//     agents it starts keep the block's own environment.
func applyPaneEnv(pairs []string) error {
	if len(pairs) == 0 {
		return nil
	}
	token, server := os.Getenv("KATA_AUTH_TOKEN"), strings.TrimSpace(os.Getenv("KATA_SERVER"))
	for _, name := range data.PaneRouteNames {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	defaultHome, homeErr := data.KataHome() // KATA_HOME is unset here
	for _, pair := range pairs {
		name, value, _ := strings.Cut(pair, "=")
		if name == "KATA_HOME" && homeErr == nil && value == defaultHome {
			if err := os.Unsetenv(name); err != nil {
				return err
			}
			continue
		}
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	if token != "" && strings.TrimSpace(os.Getenv("KATA_SERVER")) == server {
		return os.Setenv("KATA_AUTH_TOKEN", token)
	}
	return nil
}

// startWith applies the Pane's --env options and then calls read, which is where the route is first read: the gateway, the agent
// wrapper's routing or the fallback to kata tui.
func startWith(plan LaunchPlan, read func() error) error {
	if err := applyPaneEnv(plan.Env); err != nil {
		return err
	}
	return read()
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		ctx, received, stop := withSignals(context.Background(), stopSignals...)
		defer stop()
		err := runServe(ctx, os.Args[2:], printableWriter{os.Stdout})
		if _, refused := errors.AsType[usageError](err); err != nil && !refused {
			err = subcommandError{err}
		}
		return stoppedBy(received(), err)
	}
	// The terminal's resume token leaves the environment first, so nothing started from here (git, the kata tui fallbacks, the
	// SDK) inherits it.
	reporter := resume.New(os.Stdout)
	plan, err := PlanLaunch(os.Args[1:], lookupEnv, buildVersion())
	if err != nil {
		return err
	}
	if handled, err := printInfo(plan, printableWriter{os.Stdout}); handled {
		return err
	}
	return startWith(plan, func() error { return runPlan(plan, reporter) })
}

// runPlan runs what plan asks, once its --env options are in the environment.
func runPlan(plan LaunchPlan, reporter *resume.Reporter) error {
	var err error
	if plan.Subcommand == "agent" {
		windows := envname.CaseInsensitive
		block := strings.TrimSpace(envValue(os.Environ(), "TERN_PANE", windows))
		route := plan.AgentRoute
		if plan.AgentForkedFrom != "" {
			if route, err = route.Forked(block, plan.AgentForkedFrom); err != nil {
				return subcommandError{fmt.Errorf("agent: %w", err)}
			}
		}
		environ, err := routedEnv(os.Environ(), route, windows)
		if err != nil {
			return err
		}
		if len(plan.AgentMessageFrom) > 0 { // verified senders only decide whether a message_from actor's slot is delivered
			plan.AgentVerifiedSenders = verifyAgentRoute(environ)
		}
		// Read before the rerun, which drops the prompt word from a line it resumes.
		promptFile := data.CodexPromptFile(plan.Operands)
		reportRerun(&plan, environ, reporter)
		moveAgentHere(plan, cmp.Or(promptFile, plan.AgentPromptFile), block, environ, data.NewGateway(data.LocateWithKata).WithHost(data.HostName()), os.Stderr)
		// Codex is stayed beside only where something can be queued for it: elsewhere it starts as any other command, with the
		// prompt file named and not its text on the command line.
		if program.Of(plan.Operands) == program.Codex && program.Codex.Abilities().Has(program.Messages) {
			return runCodex(plan, environ, promptFile)
		}
		return execAgent(plan, environ)
	}
	if plan.Subcommand != "" {
		ctx, received, stop := withSignals(context.Background(), stopSignals...)
		defer stop()
		err := runCommand(ctx, plan)
		return stoppedBy(received(), err)
	}
	// A terminate or a hangup ends the Pane cleanly: the loop returns, so the surface and the gateway close.
	ctx, received, stop := withGatedSignals(context.Background(), paneGate, paneStopSignals...)
	defer stop()
	// Before the terminal is raw, as while tmux is asked, Ctrl+C is SIGINT, which unheard would end the process. From here every
	// way out keeps it caught to the exit, so that a repeated or held Ctrl+C cannot kill tern-kata halfway, or hands it over
	// (handOver) to the drawn Pane or kata tui.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	// The person quit, as q does: a Pane Tern restored must not come back.
	quitStart := func() error {
		reporter.ClearInherited()
		unpinRestored(plan, data.RunTern, os.Getenv("TERN_PANE"))
		return nil
	}
	// handOver gives SIGINT back, so that it does what it does to any program, and reports a press raised before that: the
	// start then ends, and SIGINT is heard again before anything else is done.
	handOver := func() (pressed bool) {
		if !stopHearing(interrupts) {
			return false
		}
		signal.Notify(interrupts, os.Interrupt)
		return true
	}
	openTUI := func(kata string) error {
		if handOver() {
			return quitStart()
		}
		// The stop signals are given back too: kata tui takes the process, and a signal caught now would be lost with it.
		stop()
		if received() != nil { // a stop signal since the wait for Tern
			return nil
		}
		return fallBack(kata, plan)
	}
	session, err := connectTern(ctx, editorOptions(), interrupts)
	if errors.Is(err, errCtrlC) {
		return quitStart()
	}
	if errors.Is(err, errWaitStopped) {
		return nil
	}
	if errors.Is(err, tern.ErrUnsupported) {
		kata, err := exec.LookPath("kata")
		if err != nil {
			return err
		}
		return openTUI(kata)
	}
	if err != nil {
		return err
	}
	if ver := session.Caps().Ver; model.TernTooOld(ver) {
		session.Close()
		kata, err := exec.LookPath("kata")
		if err != nil {
			return fmt.Errorf("this Tern is %s; the kata Pane needs Tern %s or newer, and kata tui cannot open instead: %w", ver, strings.TrimPrefix(model.MinTern, "v"), err)
		}
		fmt.Fprintf(os.Stderr, "tern-kata: this Tern is %s; the kata Pane needs Tern %s or newer, so kata tui opens instead. Update Tern to get the Pane.\n", ver, strings.TrimPrefix(model.MinTern, "v"))
		return openTUI(kata)
	}
	if len(plan.TUIArgs) > 0 {
		session.Close()
		return usageError{fmt.Errorf("%s: only kata tui takes these, and inside Tern tern-kata opens a Pane instead", strings.Join(plan.TUIArgs, " "))}
	}
	workspace, err := os.Getwd()
	if err != nil {
		session.Close()
		return err
	}
	// Pane contract with window.luau: this title identifies a kata Pane.
	if _, err := fmt.Fprint(os.Stdout, "\x1b]0;"+data.PaneTitle+"\x07"); err != nil {
		session.Close()
		return err
	}
	quitAtOnce := quitsAtOnce(data.ReadCatalog())
	surface, err := openSurface(session, quitAtOnce)
	if err != nil {
		session.Close()
		return err
	}
	// The Pane is drawn from here on.
	if handOver() {
		surface.Close()
		session.Close()
		return quitStart()
	}
	term := newTerminal(ctx, session, surface, connectPane(quitAtOnce), ttyRows{})
	// The pin comes off when the person quits, as the block may go on as the shell the Pane was typed in; any other way out
	// keeps it for the Pane Tern restores. Deferred before term.Close, so that the screen is given back before tern is waited on.
	unpin, userQuit := pinAwake(data.RunTern, os.Getenv("TERN_PANE")), false
	defer func() {
		if userQuit {
			unpin()
		}
	}()
	defer term.Close()
	// Tern restores the Pane with this command after it restarts: the same arguments, so it opens on the Issue it started with, or
	// else on its default Page, and the daemon route as --env options, since Tern runs it without the user's shell.
	reportResume(reporter, resumeProgram(), os.Args[1:], workspace, os.LookupEnv, filepath.Abs, data.KataHome)
	go rememberFolder(ctx, workspace)
	edit := func(draft model.OpenDraftEditor) (model.DraftEditorClosed, error) {
		return editInTerminal(term, draft, editorCommand)
	}
	return runPaneClearingOnQuit(ctx, plan, term, workspace, os.Getenv("TERN_PANE"), quitAtOnce, edit, func() {
		userQuit = true
		reporter.Clear()
	})
}

// rememberFolder notes the folder's Project for a command that names it from elsewhere. It is a hint, so a failure is not worth a word.
func rememberFolder(ctx context.Context, workspace string) {
	if dirs, err := worker.DefaultDirs(); err == nil && dirs.State != "" {
		_ = data.RememberFolder(ctx, dirs.State, workspace)
	}
}

// fallBack hands the Pane to `kata tui`: in a Tern pane (TERM_PROGRAM=tern, which Tern sets for every pane's program) it titles the
// terminal data.FallbackTitle first, which tells the window half that a failing exit from here on is kata's, not a failed start of
// tern-kata. Another terminal's title is left alone.
func fallBack(kata string, plan LaunchPlan) error {
	if os.Getenv("TERM_PROGRAM") == "tern" && xterm.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprint(os.Stdout, "\x1b]0;"+data.FallbackTitle+"\x07")
	}
	return execKata(kata, plan.FallbackArgs, os.Environ(), plan.fallbackAuthor)
}

// runPaneClearingOnQuit runs the Pane and calls clearResume only when the user quit it: a signal, a closed input or a failure
// leaves Tern's restore of the Pane in place.
func runPaneClearingOnQuit(ctx context.Context, plan LaunchPlan, term *terminal, workspace, paneBlock string, quitAtOnce bool, edit func(model.OpenDraftEditor) (model.DraftEditorClosed, error), clearResume func()) error {
	quit, err := runPane(ctx, plan, term, workspace, paneBlock, quitAtOnce, edit)
	if quit {
		clearResume()
	}
	return err
}

// paneCommands counts the commands runPane has started and not yet seen return. Production never waits on it: a Pane's process
// exits with them, and serve's end with the connection's context (an agent-request write runs on a context of its own, which the
// gateway's call budget bounds); a test waits on it so that none still writes into its folders after the test is over.
var paneCommands sync.WaitGroup

// withClientKinds records which of the kinds not every client draws caps lists.
func withClientKinds(m model.Model, caps tern.Caps) model.Model {
	m.InPlaceBody, m.NativeMenu = caps.HasKind("doc"), caps.HasKind("menu")
	return m
}

// runPane runs the Pane on term until it quits, a stop signal arrives or its input ends. edit takes a Draft to the person's
// editor and back; paneBlock is Tern's block id for the Pane, empty outside Tern. quit is true only when the Pane ended because the
// user quit it.
func runPane(ctx context.Context, plan LaunchPlan, term *terminal, workspace, paneBlock string, quitAtOnce bool, edit func(model.OpenDraftEditor) (model.DraftEditorClosed, error)) (quit bool, err error) {
	host := data.HostName()
	caps := term.Caps()
	size := model.ResizeMsg{Cols: caps.Cols, Rows: term.Rows()}
	state := driver.State{Model: model.Model{Cols: size.Cols, Rows: size.Rows, Actor: plan.Actor, InboxUser: plan.InboxUser, Host: host, HostID: data.ThisHostID(), PaneBlock: paneBlock, QuitAtOnce: quitAtOnce,
		Versions: model.Versions{Running: buildVersion()}}}
	state.Model = withClientKinds(state.Model, caps)
	results := make(chan model.Msg)
	var chains writeChains // orders the agent-request writes of each Issue
	loopEnded := make(chan struct{})
	gateway := data.NewGateway(data.LocateWithKata).WithHost(host).WithWorkspace(workspace)
	if exe, err := os.Executable(); err == nil {
		gateway = gateway.WithExecutable(exe)
	}
	defer gateway.Close()
	input := any(model.Start{Workspace: workspace, IssueRef: plan.IssueRef, Nonce: rand.Text(), Page: plan.StartPage})
	loopErr := func() error {
		for {
			if ctx.Err() != nil { // a stop signal that arrived while an editor ran
				return nil //nolint:nilerr // a stop signal ends the Pane cleanly
			}
			out := driver.Step(state, input, time.Now())
			state = out.State
			if out.Err != nil {
				return out.Err
			}
			if out.Quit {
				quit = true
				return nil
			}
			if out.View != nil {
				if err := term.Render(*out.View); err != nil {
					return err
				}
			}
			for _, op := range out.Ops {
				if err := term.surface.Send(op); err != nil {
					return err
				}
			}
			for _, cmd := range out.Cmds {
				paneCommands.Add(1)
				if uid, ok := agentWriteIssue(cmd); ok {
					chains.start(ctx, uid, cmd, gateway.Run, results, loopEnded)
					continue
				}
				go func() {
					defer paneCommands.Done()
					gateway.Run(ctx, cmd, results)
				}()
			}
			if out.Editor != nil {
				closed, err := edit(*out.Editor)
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, errWaitStopped) {
						return nil //nolint:nilerr // a stop during the edit or the reconnect after it ends the Pane cleanly
					}
					return err
				}
				input, state = closed, state.Fresh()
				// The editor had the terminal meanwhile: take the size the Pane came back to.
				if caps := term.Caps(); caps.Cols > 0 {
					state.Model.Cols, state.Model.Rows = caps.Cols, term.Rows()
				}
				continue
			}
			select {
			case input = <-term.Inputs():
			case input = <-results:
			case err := <-term.InputErrors():
				if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			case <-ctx.Done():
				return nil
			}
		}
	}()
	close(loopEnded)
	quitAgentAttention(state.Model, gateway.Run, &chains, quitClearDeadline)
	return quit, loopErr
}

// agentWriteIssue is the Issue UID of an agent-request write.
func agentWriteIssue(cmd model.Cmd) (string, bool) {
	uid, _, ok := agentWriteOf(cmd)
	return uid, ok
}

// agentWriteOf is the Issue UID and daemon connection of an agent-request write.
func agentWriteOf(cmd model.Cmd) (uid string, connection int, ok bool) {
	switch c := cmd.(type) {
	case model.RaiseAgentAttention:
		return c.UID, c.Connection, true
	case model.ClearAgentAttention:
		return c.UID, c.Connection, true
	}
	return "", 0, false
}

// writeChains runs the agent-request writes of one Issue one at a time, in the order they were enqueued, so kata applies a
// clear only after the raise before it has returned. Writes for different Issues run in parallel.
type writeChains struct {
	mu    sync.Mutex
	tails map[string]chan struct{}
	// senders is, per Issue, the sender kata reported on the last raise it answered and the daemon connection that answer came from.
	// It is set by the write's own goroutine, so it holds whether or not the loop ever stepped the answer.
	senders map[string]writeSender
	// words are, per Issue, what the Gateway said raises sent in place of their Message (a waiting tool approval). A clear is
	// built without them when its raise has not answered yet, and it only takes a request whose words it names.
	words map[string][]string
}

// withWords is messages with the words raises of uid sent in their place.
func (c *writeChains) withWords(uid string, messages []string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	messages = slices.Clip(messages)
	for _, w := range c.words[uid] {
		if !slices.Contains(messages, w) {
			messages = append(messages, w)
		}
	}
	return messages
}

// await returns once uid's writes enqueued so far have returned, or ctx ends.
func (c *writeChains) await(ctx context.Context, uid string) {
	c.mu.Lock()
	tail := c.tails[uid]
	c.mu.Unlock()
	if tail == nil {
		return
	}
	select {
	case <-tail:
	case <-ctx.Done():
	}
}

type writeSender struct {
	from       string
	connection int
}

// senderOf is the sender kata reported for uid's raise on connection, or "".
func (c *writeChains) senderOf(uid string, connection int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.senders[uid]; s.connection == connection {
		return s.from
	}
	return ""
}

// enqueue runs write on its Issue's chain once the Issue's earlier writes have returned, then passes its answer to deliver. It
// returns at once; the channel closes when the write has returned. A write whose ctx ends before its turn does not run.
func (c *writeChains) enqueue(ctx context.Context, uid string, write func() <-chan model.Msg, deliver func(model.Msg)) <-chan struct{} {
	done := make(chan struct{})
	c.mu.Lock()
	if c.tails == nil {
		c.tails, c.senders, c.words = map[string]chan struct{}{}, map[string]writeSender{}, map[string][]string{}
	}
	prev := c.tails[uid]
	c.tails[uid] = done
	c.mu.Unlock()
	go func() {
		var answer <-chan model.Msg
		ran := prev == nil
		if prev != nil {
			select {
			case <-prev:
				ran = true
			case <-ctx.Done():
			}
		}
		if ran {
			answer = write()
		}
		var got model.Msg
		if answer != nil {
			select {
			case got = <-answer:
			default:
			}
		}
		c.mu.Lock()
		if w, ok := got.(model.AgentAttentionWritten); ok && w.Err == nil && !w.Clear && w.From != "" {
			c.senders[uid] = writeSender{from: w.From, connection: w.Connection}
		}
		// A failed write may still have landed, so its words count too.
		if w, ok := got.(model.AgentAttentionWritten); ok && !w.NotSent && w.Written != "" && !slices.Contains(c.words[uid], w.Written) {
			c.words[uid] = append(c.words[uid], w.Written)
		}
		c.mu.Unlock()
		close(done)
		c.mu.Lock()
		if c.tails[uid] == done {
			delete(c.tails, uid)
		}
		c.mu.Unlock()
		if got != nil {
			deliver(got)
		}
	}()
	return done
}

// start runs the agent-request write cmd on its Issue's chain and sends its answer to results until loopEnded closes. The write
// runs on a context a stop signal does not cancel, so one already sent is not aborted; the gateway's call budget still bounds it,
// and the gateway refuses a write asked on a daemon connection it no longer holds.
func (c *writeChains) start(ctx context.Context, uid string, cmd model.Cmd, run func(context.Context, model.Cmd, chan<- model.Msg), results chan<- model.Msg, loopEnded <-chan struct{}) {
	wctx := context.WithoutCancel(ctx)
	c.enqueue(wctx, uid, func() <-chan model.Msg {
		defer paneCommands.Done()
		if clear, ok := cmd.(model.ClearAgentAttention); ok {
			clear.Messages = c.withWords(uid, clear.Messages)
			cmd = clear
		}
		answer := make(chan model.Msg, 1)
		run(wctx, cmd, answer)
		return answer
	}, func(m model.Msg) {
		select {
		case results <- m:
		case <-loopEnded:
		}
	})
}

// quitAgentAttention clears the Attention requests the Pane raised for waiting agents. The loop drops the Cmds of a quitting
// Step and a stop signal ended its context, so this runs the clears itself: each after its Issue's writes still out, all within
// wait, and as the sender kata reported on a raise of the Issue on the clear's connection. When wait passes the clears still
// queued are dropped and the started ones are cancelled; it returns once they have, so none outlives it.
func quitAgentAttention(m model.Model, run func(context.Context, model.Cmd, chan<- model.Msg), chains *writeChains, wait time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	var dones []<-chan struct{}
	for _, cmd := range m.QuitAgentAttention() {
		uid, ok := agentWriteIssue(cmd)
		if !ok {
			continue
		}
		dones = append(dones, chains.enqueue(ctx, uid, func() <-chan model.Msg {
			if clear, ok := cmd.(model.ClearAgentAttention); ok {
				if from := chains.senderOf(uid, clear.Connection); from != "" {
					clear.From = from
				}
				clear.Messages = chains.withWords(uid, clear.Messages)
				cmd = clear
			}
			answer := make(chan model.Msg, 1) // read by no one: the Pane is leaving
			run(ctx, cmd, answer)
			return answer
		}, func(model.Msg) {}))
	}
	// The requests raised on another daemon cannot be cleared from here: they are kept for that daemon (agents.json).
	if held := m.QuitHeldClears(); len(held.Clears) > 0 {
		for i, clear := range held.Clears {
			chains.await(ctx, clear.IssueUID)
			held.Clears[i].Messages = chains.withWords(clear.IssueUID, clear.Messages)
		}
		// Kept even when the wait used up the deadline.
		run(context.WithoutCancel(ctx), held, make(chan model.Msg, 1))
	}
	for _, done := range dones {
		<-done
	}
}

const quitClearDeadline = 3 * time.Second

func lookupEnv(key string) (string, bool) {
	if key != gitUserNameKey {
		return os.LookupEnv(key)
	}
	cmd := exec.Command("git", "config", "user.name")
	consolewindow.Hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// runCommand runs one of the subcommands, which need no Tern. What they print goes through printable: it holds text kata
// answered.
func runCommand(ctx context.Context, plan LaunchPlan) error {
	out := printableWriter{os.Stdout}
	if plan.Subcommand == "update" && plan.Preflight {
		env, err := newPreflightEnv()
		if err != nil {
			return err
		}
		return runPreflight(ctx, env, plan.PreflightText, out)
	}
	if plan.Subcommand == "update" {
		env, err := newUpdateEnv()
		if err != nil {
			return err
		}
		return runUpdate(ctx, plan, env, out)
	}
	if isWorkerCommand(plan) {
		env, err := newWorkerEnv(plan)
		if err != nil {
			return err
		}
		return runWorkerCommand(ctx, plan, env, out)
	}
	return runSubcommand(ctx, plan, data.NewGateway(data.LocateWithKata).WithHost(data.HostName()), out)
}

// quitsAtOnce is kata's [tui].confirm_quit = false. A config kata itself would refuse is not this Pane's to report: it
// keeps asking before it quits.
func quitsAtOnce(catalog data.Catalog, err error) bool {
	return err == nil && !catalog.ConfirmQuit
}
