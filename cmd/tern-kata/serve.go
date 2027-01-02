package main

// tern-kata serve runs Panes for a client that is not Tern: a Herdr mod connects over a websocket on 127.0.0.1 and speaks
// TSP to the Pane, as Tern does over a pty, so the model, view and driver run unchanged.
//
// Wire: a client connects with the query token, protocol and its Pane's cwd, issue and page (clientPane). Every binary message
// from the server is pty output (TSP messages, mode sequences); one text message before a cut names why the Pane failed. Every
// message from the client, text or binary, starts with a tag byte: 'i' and pty input after it (TSP replies and events, key
// bytes), 'r' and the Pane's rows in decimal, or 'p' alone, the heartbeat (serveSilence).

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/filelock"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"golang.org/x/net/websocket"
)

// serveProtocol is the version of this wire and of the TSP subset serve's clients draw. A client names the one it speaks when
// it connects and serve refuses another; the endpoint file carries it too, so a client can say what to update before
// connecting. Raise it with any change a client of the old version would draw or send wrong.
const serveProtocol = 3

const serveUsage = `usage: tern-kata serve [--endpoint-file <path>] [--as <actor>] [--issue <project>/<short_id>]

Runs tern-kata's Pane for a client that is not Tern (the Herdr mod), over a websocket on 127.0.0.1. One serve runs per
endpoint file; the default is ~/.cache/tern-kata/serve.json.

Serve stops when the tern-kata binary it was started from is replaced by another that runs (an update or a reinstall), so
the client starts the new one; the Panes it ran end and lose what they held in memory.
`

// serveHelloTimeout is how long the Pane waits for its client's hello reply. Over a pty Tern gets paneHelloWait; a mod answers
// from a script that may still be loading when the socket opens, so it gets longer.
const serveHelloTimeout = 10 * time.Second

// serveEndTimeout bounds the last write to a client: the message that tells it why its Pane failed, or the close frame after a
// quit.
const serveEndTimeout = 2 * time.Second

// serveSilence is how long a client may send nothing before serve takes it for gone. A client sends a heartbeat ('p') well
// within it: a Herdr reload stops the old build's timers without closing its socket, so the old Pane ends here.
const serveSilence = 45 * time.Second

// serveUnsetEnv are the variables serve clears: the SDK probes the first five for the process terminal, and the Pane reads
// TERN_PANE and TERN_WINDOW_SOCKET to reach a Tern window; a serve session has neither.
var serveUnsetEnv = []string{"TMUX", "TMUX_PANE", "STY", "ZELLIJ", "TERN_TSP", "TERN_PANE", "TERN_WINDOW_SOCKET"}

// serveEndpoint is what serve writes to its endpoint file: where to connect, the token to connect with, and the protocol and
// tern-kata version it serves.
type serveEndpoint struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	PID      int    `json:"pid"`
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}

// defaultEndpointFile is where serve writes its endpoint unless told otherwise, and where the Herdr mod looks for it. It is
// built from the home folder alone because that is all the mod can compute: os.UserCacheDir also reads $XDG_CACHE_HOME and uses
// ~/Library/Caches on macOS.
func defaultEndpointFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "tern-kata", "serve.json"), nil
}

// serveArgs splits serve's own flags from the Pane's: --endpoint-file and --help are serve's, the rest goes to PlanLaunch. A
// bare word other than a flag's value is refused: a Pane reads the Issue to open from --issue only (a positional is kata tui's).
func serveArgs(args []string) (endpointFile string, help bool, rest []string, err error) {
	for i := 0; i < len(args); i++ { //nolint:intrange // parseFlagValue moves i past a flag's value through &i
		arg := args[i]
		switch {
		case arg == "--":
			return endpointFile, help, append(rest, args[i:]...), nil
		case arg == "-h" || arg == "--help":
			help = true
		case arg == "--endpoint-file" || strings.HasPrefix(arg, "--endpoint-file="):
			if endpointFile, err = parseFlagValue(args, &i, "--endpoint-file", "a path", false); err != nil {
				return "", false, nil, fmt.Errorf("serve: %w", err)
			}
		case !strings.HasPrefix(arg, "-") && (len(rest) == 0 || rest[len(rest)-1] != "--as" && rest[len(rest)-1] != "--issue"):
			return "", false, nil, fmt.Errorf("serve: unexpected argument %q; name the Issue with --issue", arg)
		default:
			rest = append(rest, arg)
		}
	}
	return endpointFile, help, rest, nil
}

// runServe runs serve until ctx ends: it refuses a command line serve cannot run (a usageError), and fails when another serve
// holds the endpoint file. It also ends, as a stop signal does (every Pane cut with no message, the endpoint file removed, a
// nil return), when the binary it was started from is replaced by another file that runs, so a client starts the new one. It
// returns once every Pane it ran has closed, and writes nothing to out after that unless out took longer than
// serveOutputWait to accept a line.
func runServe(ctx context.Context, args []string, out io.Writer) error {
	endpointFile, help, rest, err := serveArgs(args)
	if err != nil {
		return usageError{err}
	}
	if help {
		_, err := fmt.Fprint(out, serveUsage)
		return err
	}
	plan, err := PlanLaunch(rest, lookupEnv, buildVersion())
	if err != nil {
		return err
	}
	if plan.Subcommand != "" || plan.Help || plan.Version != "" || len(plan.TUIArgs) > 0 || len(plan.Env) > 0 {
		return usageError{fmt.Errorf("serve: unexpected arguments %q\n%s", rest, serveUsage)}
	}
	if endpointFile == "" {
		if endpointFile, err = defaultEndpointFile(); err != nil {
			return err
		}
	}
	for _, name := range serveUnsetEnv {
		os.Unsetenv(name)
	}
	if err := os.MkdirAll(filepath.Dir(endpointFile), 0o700); err != nil {
		return err
	}
	// A reader that has gone makes a write to stdout or stderr fail instead of ending the process (SIGPIPE) with the endpoint file and
	// the Panes left as they are. Caught rather than ignored, as programs serve starts would inherit that.
	broken := make(chan os.Signal, 1)
	signal.Notify(broken, syscall.SIGPIPE)
	defer signal.Stop(broken)
	output, problems := &serveOutput{out: out}, &serveOutput{out: os.Stderr}
	// These run after the deferred calls below: the lock is free by then.
	defer waitWritten(serveOutputWait, output, problems)
	// One serve per endpoint file: a second start finds the lock held and leaves the running one its endpoint.
	lock, err := os.OpenFile(endpointFile+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := filelock.TryLock(lock); err != nil {
		if errors.Is(err, filelock.ErrLocked) {
			return fmt.Errorf("serve: another tern-kata serve already runs; its endpoint is %s", endpointFile)
		}
		return err
	}
	defer filelock.Unlock(lock)
	// Each Pane ends with ctx, which ends below too when Serve fails on its own, so the wait cannot outlast the listener.
	ctx, stopPanes := context.WithCancel(ctx)
	defer stopPanes()
	// replaced is the watched binary once it was replaced.
	var replaced atomic.Pointer[string]
	// The watch starts before serve listens, and takes the file at the path then as the one serve runs. On Linux an unlinked
	// running image also counts, so a replacement between exec and this point is seen; elsewhere it is not.
	if binary, err := serveBinary(); err != nil {
		output.print(ctx, "tern-kata serve: not watching for a replaced binary: %v\n", err)
	} else if start, err := os.Stat(binary); err != nil {
		output.print(ctx, "tern-kata serve: not watching %s for a replacement: %v\n", binary, err)
	} else {
		fired := watchBinary(ctx, binary, start, serveImageGone, serveWatchEvery, serveProbe)
		go func() {
			select {
			case <-ctx.Done():
			case <-fired:
				replaced.Store(&binary)
				stopPanes()
			}
		}()
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	endpoint := serveEndpoint{URL: "ws://" + listener.Addr().String() + "/pane", Token: rand.Text(), PID: os.Getpid(), Protocol: serveProtocol, Version: buildVersion()}
	text, err := json.Marshal(endpoint)
	if err != nil {
		listener.Close()
		return err
	}
	if err := atomicfile.Write(endpointFile, text, atomicfile.Options{Mode: 0o600, Private: true}); err != nil {
		listener.Close()
		return err
	}
	// The lock makes this serve the file's only writer; check anyway, so a stale serve never removes a live endpoint.
	removeEndpoint := sync.OnceFunc(func() {
		if now, err := os.ReadFile(endpointFile); err == nil && string(now) == string(text) {
			os.Remove(endpointFile)
		}
	})
	defer removeEndpoint()
	if err := output.print(ctx, "tern-kata serve: protocol %d, endpoint in %s\n", serveProtocol, endpointFile); err != nil {
		listener.Close()
		return err
	}
	var panes serveTracker
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: websocket.Server{
		Handshake: func(_ *websocket.Config, r *http.Request) error {
			q := r.URL.Query()
			if q.Get("token") != endpoint.Token {
				return errors.New("bad token")
			}
			if q.Get("protocol") != strconv.Itoa(serveProtocol) {
				return fmt.Errorf("client speaks protocol %q; this serve speaks %d", q.Get("protocol"), serveProtocol)
			}
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			defer closeConnection(ws)
			if !panes.start() {
				return
			}
			defer panes.done()
			if err := servePane(ctx, plan, ws, ws.Request().URL.Query()); err != nil {
				problems.print(ctx, "tern-kata serve: %v\n", err) //nolint:errcheck // there is no other place to say it
			}
		},
	}}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	err = server.Serve(listener)
	stopPanes()
	// Clients stop finding this serve now; the lock stays until it returns, so a new serve starts once this one is gone.
	removeEndpoint()
	// server.Close leaves hijacked websockets to their handlers: wait for each Pane to close its gateway (a Docbank switch's
	// restore, the agents' Attention clears).
	panes.wait()
	// Said last, with nothing left to close or remove. ctx has ended by now, so print only starts the write and waitWritten bounds it.
	if binary := replaced.Load(); binary != nil {
		output.print(ctx, "tern-kata serve: %s was replaced; stopping so clients start the new one\n", *binary) //nolint:errcheck // nothing is left to stop
	}
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// serveOutputWait bounds how long serve, about to return, waits for its last lines to be taken.
const serveOutputWait = 2 * time.Second

// serveOutput writes serve's lines to out one at a time. out may be a pipe nobody drains, so no write holds up the stop.
type serveOutput struct {
	out     io.Writer
	mu      sync.Mutex
	writing sync.WaitGroup // the writes under way
}

func (o *serveOutput) printf(format string, args ...any) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, err := fmt.Fprintf(o.out, format, args...)
	return err
}

// print writes a line and returns once out has taken it or ctx has ended; a write still under way then goes on.
func (o *serveOutput) print(ctx context.Context, format string, args ...any) error {
	written := make(chan error, 1)
	o.writing.Go(func() { written <- o.printf(format, args...) })
	select {
	case err := <-written:
		return err
	case <-ctx.Done():
		return nil
	}
}

// waitWritten gives the writes under way up to limit in all to finish.
func waitWritten(limit time.Duration, outputs ...*serveOutput) {
	done := make(chan struct{})
	go func() {
		for _, o := range outputs {
			o.writing.Wait()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// serveTracker counts the Panes serve runs, so it returns only after they have closed; a Pane that would start after the
// wait began does not start.
type serveTracker struct {
	mu      sync.Mutex
	closing bool
	running sync.WaitGroup
}

func (t *serveTracker) start() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closing {
		return false
	}
	t.running.Add(1)
	return true
}

func (t *serveTracker) done() { t.running.Done() }

func (t *serveTracker) wait() {
	t.mu.Lock()
	t.closing = true
	t.mu.Unlock()
	t.running.Wait()
}

// servePane runs one Pane for the client on ws until either side ends it, as the client asks in query (clientPane).
//
// How the connection ends tells the client why: the Pane's surface close (x) before it means the Pane quit; a text message
// before a cut names why the Pane failed; a cut with neither means serve stopped, and the client may start serve again.
func servePane(ctx context.Context, plan LaunchPlan, ws *websocket.Conn, query url.Values) error {
	defer context.AfterFunc(ctx, func() { cutConnection(ws) })()
	var once sync.Once
	end := func(err error) { once.Do(func() { endConnection(ctx, ws, err) }) }
	err := runServedPane(ctx, plan, ws, query, end)
	if err != nil {
		end(err)
	}
	return err
}

// endConnection ends a connection the Pane did not end with its surface close: with the reason first when the Pane failed,
// or with a bare cut when serve stopped, whatever error the stop caused.
func endConnection(ctx context.Context, ws *websocket.Conn, err error) {
	if err != nil && ctx.Err() == nil && ws.SetWriteDeadline(time.Now().Add(serveEndTimeout)) == nil {
		websocket.Message.Send(ws, strings.ToValidUTF8(err.Error(), "\uFFFD")) //nolint:errcheck // best effort: the cut below is what the client acts on
	}
	cutConnection(ws)
}

// cutConnection ends the connection without a close frame: the deadline first, because a close waits on a write blocked on a
// client that stopped reading, and the deadline ends that write.
func cutConnection(ws *websocket.Conn) {
	ws.SetDeadline(time.Now()) //nolint:errcheck // the close below ends the connection either way
	ws.Close()
}

// closeConnection sends the close frame and closes the connection; a client that stopped reading holds it up for
// serveEndTimeout at most.
func closeConnection(ws *websocket.Conn) {
	ws.SetDeadline(time.Now().Add(serveEndTimeout)) //nolint:errcheck // the close below ends the connection either way
	ws.Close()
}

// clientPane is what the client asks of its own Pane, read from its connection's query: cwd is its folder, which must be
// absolute (empty is serve's own folder); issue (<project>/<short_id>) the Issue the Pane opens on, in place of serve's
// --issue; page the Page or Collection it opens on (model.StartBoard or model.StartInbox).
func clientPane(plan LaunchPlan, query url.Values) (LaunchPlan, string, error) {
	cwd := query.Get("cwd")
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return plan, "", err
		}
	}
	if !filepath.IsAbs(cwd) {
		return plan, "", fmt.Errorf("client folder %q is not absolute", cwd)
	}
	if issue := query.Get("issue"); issue != "" {
		if _, _, err := model.ParseIssueRef(issue); err != nil {
			return plan, "", err
		}
		plan.IssueRef = issue
	}
	switch page := query.Get("page"); page {
	case "", model.StartBoard, model.StartInbox:
		plan.StartPage = page
	default:
		return plan, "", fmt.Errorf("serve opens a Pane on page %q or %q, not %q", model.StartBoard, model.StartInbox, page)
	}
	return plan, cwd, nil
}

// runServedPane runs the Pane; end, which runs once, ends the connection before the Pane's surface close when the Pane failed
// or serve stopped.
func runServedPane(serveCtx context.Context, plan LaunchPlan, ws *websocket.Conn, query url.Values, end func(error)) error {
	plan, cwd, err := clientPane(plan, query)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(serveCtx)
	defer cancel()
	ws.PayloadType = websocket.BinaryFrame
	input, feed := io.Pipe()
	rows := newSocketRows()
	go func() {
		defer cancel()
		defer feed.Close()
		// A client gone quiet (no heartbeat) or gone is cut, so a Pane write blocked on it ends too.
		defer cutConnection(ws)
		for {
			var message []byte
			if ws.SetReadDeadline(time.Now().Add(serveSilence)) != nil {
				return
			}
			if err := websocket.Message.Receive(ws, &message); err != nil || len(message) == 0 {
				return
			}
			switch message[0] {
			case 'i':
				if _, err := feed.Write(message[1:]); err != nil {
					return
				}
			case 'r':
				if n, err := strconv.Atoi(string(message[1:])); err == nil && n > 0 {
					rows.set(n)
				}
			}
		}
	}()
	opts := tern.Options{
		App: "tern-kata", Version: buildVersion(), Features: []string{tern.FeatureEdit, tern.FeatureUndo},
		In: input, Out: socketWriter{ws}, CancelRead: input.Close, Timeout: serveHelloTimeout,
		MakeRaw: func() (func() error, error) { return func() error { return nil }, nil },
	}
	session, err := tern.Connect(ctx, opts)
	if err != nil {
		return err
	}
	quitAtOnce := quitsAtOnce(data.ReadCatalog())
	surface, err := openSurface(session, quitAtOnce)
	if err != nil {
		session.Close()
		return err
	}
	noReconnect := func(context.Context) (paneSession, paneSurface, error) {
		return nil, nil, errors.New("tern-kata serve cannot hand its client to another program")
	}
	term := newTerminal(ctx, session, surface, noReconnect, rows)
	defer term.Close()
	edit := func(draft model.OpenDraftEditor) (model.DraftEditorClosed, error) {
		return model.DraftEditorClosed{UID: draft.UID, Text: draft.Text, Err: errors.New("no $EDITOR outside Tern yet")}, nil
	}
	_, err = runPane(ctx, plan, term, cwd, "", quitAtOnce, edit)
	if err != nil || serveCtx.Err() != nil {
		end(err) // before term.Close: the client must not read a failed Pane or a stop as a quit
	}
	return err
}

// socketWriter sends each write as one binary message.
type socketWriter struct{ ws *websocket.Conn }

func (w socketWriter) Write(p []byte) (int, error) {
	if err := websocket.Message.Send(w.ws, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// socketRows is the Pane's height as its client reports it.
type socketRows struct {
	mu      sync.Mutex
	rows    int
	changes chan struct{}
}

func newSocketRows() *socketRows { return &socketRows{changes: make(chan struct{}, 1)} }

func (r *socketRows) Rows() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rows
}

func (r *socketRows) Changes(context.Context) <-chan struct{} { return r.changes }

func (r *socketRows) set(n int) {
	r.mu.Lock()
	r.rows = n
	r.mu.Unlock()
	select {
	case r.changes <- struct{}{}:
	default:
	}
}
