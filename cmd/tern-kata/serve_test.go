package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stencil-hq/tern-sdk/go/tern"
	"golang.org/x/net/websocket"
)

// serveEnv restores what runServe unsets from the test process's environment.
func serveEnv(t *testing.T) {
	t.Helper()
	for _, name := range serveUnsetEnv {
		t.Setenv(name, os.Getenv(name))
	}
}

// A serve writes its endpoint, refuses a client with the wrong token or protocol, tells a client why it cannot open the Pane
// the client asked for, keeps a second serve of the same endpoint file out, and removes its endpoint when it stops.
func TestServeEndpointLockAndHandshake(t *testing.T) {
	serveEnv(t)
	file := filepath.Join(t.TempDir(), "serve.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, []string{"--endpoint-file", file}, &bytes.Buffer{}) }()

	var ep serveEndpoint
	deadline := time.Now().Add(10 * time.Second)
	for {
		text, err := os.ReadFile(file)
		if err == nil && json.Unmarshal(text, &ep) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no endpoint file: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ep.Protocol != serveProtocol || ep.Token == "" || !strings.HasPrefix(ep.URL, "ws://127.0.0.1:") {
		t.Fatalf("endpoint = %+v", ep)
	}
	own := strconv.Itoa(serveProtocol)
	for name, query := range map[string]string{
		"wrong token":    "?token=nope&protocol=" + own,
		"wrong protocol": "?token=" + ep.Token + "&protocol=" + strconv.Itoa(serveProtocol+1),
		"no protocol":    "?token=" + ep.Token,
	} {
		if ws, err := websocket.Dial(ep.URL+query, "", "http://localhost/"); err == nil {
			ws.Close()
			t.Errorf("%s: connected, want refused", name)
		}
	}
	for query, reason := range map[string]string{
		"&cwd=relative":                  `client folder "relative" is not absolute`,
		"&cwd=/tmp&page=jobs":            `not "jobs"`,
		"&cwd=/tmp&issue=demo%23ab12":    "<project>/<short_id>",
		"&cwd=/tmp&issue=demo/ab12&page": "\x1b_tsp;q;", // a valid ask opens a Pane: its hello, no reason
		"&cwd=/tmp&page=board":           "\x1b_tsp;q;",
		"&cwd=/tmp&page=inbox":           "\x1b_tsp;q;",
	} {
		ws, err := websocket.Dial(ep.URL+"?token="+ep.Token+"&protocol="+own+query, "", "http://localhost/")
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		var got string
		ws.SetReadDeadline(time.Now().Add(2 * time.Second)) //nolint:errcheck // the read below fails either way
		err = websocket.Message.Receive(ws, &got)
		ws.Close()
		if err != nil || !strings.Contains(got, reason) {
			t.Errorf("%s: %q, %v, want a message with %q", query, got, err, reason)
		}
	}

	err := runServe(context.Background(), []string{"--endpoint-file", file}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "already runs") {
		t.Fatalf("second serve: %v, want already runs", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("endpoint file left behind: %v", err)
	}
}

// serve keeps --endpoint-file and --help for itself and hands the Pane's arguments on; it refuses what only a Tern Pane or a
// subcommand takes.
func TestServeArguments(t *testing.T) {
	serveEnv(t)
	var out bytes.Buffer
	if err := runServe(context.Background(), []string{"--help"}, &out); err != nil || !strings.HasPrefix(out.String(), "usage: tern-kata serve") {
		t.Fatalf("--help: %v, %q", err, out.String())
	}
	file, help, rest, err := serveArgs([]string{"--as", "bob", "--endpoint-file=/x/e.json", "--issue", "demo/ab12"})
	if err != nil || help || file != "/x/e.json" || strings.Join(rest, " ") != "--as bob --issue demo/ab12" {
		t.Fatalf("serveArgs = %q, %v, %q, %v", file, help, rest, err)
	}
	for _, args := range [][]string{{"--endpoint-file"}, {"--endpoint-file="}, {"--endpoint-file", "--as", "bob"}, {"demo/ab12"}, {"worker", "status"}, {"--", "--wide"}} {
		err := runServe(context.Background(), args, &bytes.Buffer{})
		if _, refused := errors.AsType[usageError](err); !refused {
			t.Errorf("serve %q: %v, want a usage error", args, err)
		}
	}
}

// A renderer that is not Tern opens each gate by listing its feature; Tern still opens them by version, and a client that
// does neither gets the fallbacks.
func TestClientGatesFromVersionOrFeatures(t *testing.T) {
	tests := map[string]struct {
		caps tern.Caps
		want gates
	}{
		"old Tern":                   {tern.Caps{Ver: "v0.9.20"}, gates{}},
		"current Tern":               {tern.Caps{Ver: "v0.9.40"}, gates{inPlaceBody: true, hidesMenuItems: true, sendsOutside: true}},
		"Herdr mod without features": {tern.Caps{Term: "herdr"}, gates{}},
		"Herdr mod with two features": {
			tern.Caps{Term: "herdr", Features: []string{featureHidesMenuItems, featureSendsOutside}},
			gates{hidesMenuItems: true, sendsOutside: true},
		},
		"Herdr mod drawing docs": {tern.Caps{Term: "herdr", Features: []string{featureInPlaceBody}}, gates{inPlaceBody: true}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := clientGates(tt.caps); got != tt.want {
				t.Fatalf("clientGates = %+v, want %+v", got, tt.want)
			}
		})
	}
}
