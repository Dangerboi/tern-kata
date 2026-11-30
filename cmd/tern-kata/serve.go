package main

// tern-kata serve runs Panes for a client that is not Tern: a Herdr mod connects over a websocket on 127.0.0.1 and speaks
// TSP to the Pane, as Tern does over a pty, so the model, view and driver run unchanged.
//
// Wire: every binary message from the server is pty output (TSP messages, mode sequences). Every message from the client starts
// with a tag byte: 'i' and pty input after it (TSP replies and events, key bytes), or 'r' and the Pane's rows in decimal.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/Dangerboi/tern-kata/internal/data"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern-sdk/go/tern"
	"golang.org/x/net/websocket"
)

// serveEndpoint is what serve writes to its endpoint file and prints: where to connect and the token to connect with.
type serveEndpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

func runServe(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	endpointFile := flags.String("endpoint-file", "", "write the endpoint {url, token, pid} as JSON to this file")
	if err := flags.Parse(args); err != nil {
		return usageError{err}
	}
	plan, err := PlanLaunch(flags.Args(), lookupEnv, buildVersion())
	if err != nil {
		return err
	}
	// The SDK probes these for the process terminal; a serve session never speaks through it.
	for _, name := range []string{"TMUX", "TMUX_PANE", "STY", "ZELLIJ", "TERN_TSP"} {
		os.Unsetenv(name)
	}
	ctx, _, stop := withSignals(context.Background(), paneStopSignals...)
	defer stop()
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	endpoint := serveEndpoint{URL: "ws://" + listener.Addr().String() + "/pane", Token: rand.Text(), PID: os.Getpid()}
	text, err := json.Marshal(endpoint)
	if err != nil {
		return err
	}
	if *endpointFile != "" {
		if err := os.WriteFile(*endpointFile, text, 0o600); err != nil {
			return err
		}
		defer func() {
			// A newer serve may have written the file since; its endpoint stays.
			if now, err := os.ReadFile(*endpointFile); err == nil && string(now) == string(text) {
				os.Remove(*endpointFile)
			}
		}()
	}
	fmt.Println(string(text))
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: websocket.Server{
		Handshake: func(_ *websocket.Config, r *http.Request) error {
			if r.URL.Query().Get("token") != endpoint.Token {
				return errors.New("bad token")
			}
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			defer ws.Close()
			cwd := ws.Request().URL.Query().Get("cwd")
			if err := servePane(ctx, plan, ws, cwd); err != nil {
				fmt.Fprintln(os.Stderr, "tern-kata serve:", err)
			}
		},
	}}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// servePane runs one Pane for the client on ws until either side ends it.
func servePane(ctx context.Context, plan LaunchPlan, ws *websocket.Conn, cwd string) error {
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws.PayloadType = websocket.BinaryFrame
	input, feed := io.Pipe()
	rows := newSocketRows()
	go func() {
		defer cancel()
		defer feed.Close()
		for {
			var message []byte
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
		In: input, Out: socketWriter{ws}, CancelRead: input.Close, Timeout: tern.DefaultTimeout * 10,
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
	return runPane(ctx, plan, term, cwd, "", quitAtOnce, edit)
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
