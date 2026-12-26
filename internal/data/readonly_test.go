package data

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// readOnlyTheInstanceAnswer makes the daemon's instance answer report a read-only token: the real answer with access read in its
// auth block.
func readOnlyTheInstanceAnswer(server *kataServer) {
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/instance" {
			return false
		}
		recorded := httptest.NewRecorder()
		server.handler.ServeHTTP(recorded, r)
		var body map[string]any
		if err := json.Unmarshal(recorded.Body.Bytes(), &body); err != nil {
			panic(err)
		}
		auth, _ := body["auth"].(map[string]any)
		auth["access"] = "read"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
		return true
	}
	server.intercept.Store(&hook)
}

func TestAConnectionIsReadOnlyWithAReadTokenOrAnInsecureReadonlyDaemon(t *testing.T) {
	for name, c := range map[string]struct {
		auth map[string]any
		want bool
	}{
		"a read token":              {map[string]any{"kind": "db_token", "access": "read"}, true},
		"--insecure-readonly":       {map[string]any{"kind": "insecure_readonly"}, true},
		"a write token":             {map[string]any{"kind": "db_token", "access": "write"}, false},
		"a daemon without access":   {map[string]any{"kind": "db_token"}, false},
		"an unauthenticated daemon": {map[string]any{"kind": "none"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			daemon := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/instance" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"instance_uid": "u", "version": "0.28.0", "auth": c.auth})
			}), "0.28.0")
			got := as[model.AuthCapabilitiesLoaded](t, run(t, newGateway(t, newLocator(daemon.target())), model.LoadAuthCapabilities{Workspace: t.TempDir(), Account: true}))
			if got.Err != nil || got.ReadOnly != c.want {
				t.Errorf("capabilities %+v, want ReadOnly %v", got, c.want)
			}
		})
	}
}

func TestNoAgentOrTeamStartsOnAReadOnlyConnection(t *testing.T) {
	h := newTeamHost(t, 2)
	readOnlyTheInstanceAnswer(h.kata)

	team := h.startTeam(2)
	if !errors.Is(team.Err, model.ErrReadOnly) {
		t.Errorf("team start: %v, want the read-only refusal", team.Err)
	}
	agent := as[model.AgentStarted](t, run(t, h.gateway, model.StartAgent{Placement: model.AgentSplit, IssueUID: h.parent, IssueRef: "demo#parent",
		IssueTitle: "The parent", ProjectID: h.project.ID, ProjectName: "demo", Workspace: h.workspace, PaneBlock: "7", Actor: "dana", Worktree: true}))
	if !errors.Is(agent.Err, model.ErrReadOnly) {
		t.Errorf("agent start: %v, want the read-only refusal", agent.Err)
	}
	if h.runCount() != 0 {
		t.Errorf("a refused start ran %q", h.runLines())
	}
}

// The in-process daemon runs without identity mode, where kata refuses a read token, so the create is answered here.
func TestAReadOnlyTokenIsAskedForAndAWriteTokenNamesNoAccess(t *testing.T) {
	kata := startKata(t, "0.28.0")
	gateway := newGateway(t, newLocator(kata.target()))
	var asked []g.CreateTokenBody
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/tokens" {
			return false
		}
		var body g.CreateTokenBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the create: %v", err)
		}
		asked = append(asked, body)
		access := g.TokenOutAccessWrite
		if body.Access != nil {
			access = g.TokenOutAccess(*body.Access)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(g.CreateTokenResponseBody{Plaintext: "fixed-secret", Token: g.TokenOut{ID: int64(len(asked)), Actor: body.Actor, Access: access, CreatedAt: time.Now(), State: "live"}})
		return true
	}
	kata.intercept.Store(&hook)
	workspace := t.TempDir()
	read := as[model.TokenCreated](t, run(t, gateway, model.CreateTokenCmd{Workspace: workspace, Actor: "viewer", ReadOnly: true, File: filepath.Join(t.TempDir(), "read.token")}))
	write := as[model.TokenCreated](t, run(t, gateway, model.CreateTokenCmd{Workspace: workspace, Actor: "writer", File: filepath.Join(t.TempDir(), "write.token")}))
	if read.Err != nil || write.Err != nil {
		t.Fatalf("created %v and %v", read.Err, write.Err)
	}
	if len(asked) != 2 || asked[0].Access == nil || *asked[0].Access != g.CreateTokenRequestBodyAccessRead || asked[1].Access != nil {
		t.Errorf("asked %+v, want access read and then none", asked)
	}
}

func TestAListedTokenCarriesItsAccess(t *testing.T) {
	kata := startKata(t, "0.28.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace := t.TempDir()
	write := as[model.TokenCreated](t, run(t, gateway, model.CreateTokenCmd{Workspace: workspace, Actor: "writer", File: filepath.Join(t.TempDir(), "write.token")}))
	if write.Err != nil {
		t.Fatal(write.Err)
	}
	if got := listed(t, gateway, workspace)[write.ID].Access; got != "write" {
		t.Errorf("access %q, want write", got)
	}
}

func TestAReadTokenADaemonMadeWithWriteAccessIsRevoked(t *testing.T) {
	kata := startKata(t, "0.25.0")
	gateway := newGateway(t, newLocator(kata.target()))
	revoked := false
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tokens":
			// A daemon older than read-only tokens ignores the field and answers a token with no access.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(g.CreateTokenResponseBody{Plaintext: "fixed-secret", Token: g.TokenOut{ID: 77, Actor: "viewer", CreatedAt: time.Now(), State: "live"}})
			return true
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tokens/77/actions/revoke":
			revoked = true
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		return false
	}
	kata.intercept.Store(&hook)
	created := as[model.TokenCreated](t, run(t, gateway, model.CreateTokenCmd{Workspace: t.TempDir(), Actor: "viewer", ReadOnly: true, File: filepath.Join(t.TempDir(), "read.token")}))
	if created.Err == nil || !revoked {
		t.Fatalf("created %+v, revoked %v; want a failure and the token revoked", created, revoked)
	}
}
