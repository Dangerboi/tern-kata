package data

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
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

func TestATeamDriveOnAReadOnlyConnectionClaimsNoChild(t *testing.T) {
	h := newTeamHost(t, 2)
	if started := h.startTeam(2); started.Err != nil {
		t.Fatal(started.Err)
	}
	readOnlyTheInstanceAnswer(h.kata)

	driven := h.drive(h.gateway)
	if driven.Err != nil || len(driven.Failures) != 0 || len(driven.Started) != 0 {
		t.Errorf("driven %+v, want nothing started and nothing failed", driven)
	}
	if team := h.team(); len(team.Children) != 0 {
		t.Errorf("claimed %+v", team.Children)
	}
	if h.runCount() != 1 {
		t.Errorf("ran %q, want the coordinator alone", h.runLines())
	}
}

func TestARefusedRequestOfAReadOnlyConnectionIsNamedSo(t *testing.T) {
	kata := startKata(t, "0.28.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, bound := project(t, gateway, "demo")
	raise := model.RaiseAgentAttention{Workspace: workspace, ProjectID: bound.ID, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", Actor: "dana", Address: "dana", Message: "which table?"}
	writable := as[model.AgentAttentionWritten](t, run(t, gateway, raise))
	if writable.Err == nil || errors.Is(writable.Err, model.ErrReadOnly) {
		t.Fatalf("writable: %v, want kata's own refusal", writable.Err)
	}
	readOnlyTheInstanceAnswer(kata)
	if got := as[model.AgentAttentionWritten](t, run(t, gateway, raise)); !errors.Is(got.Err, model.ErrReadOnly) {
		t.Errorf("read-only: %v", got.Err)
	}
}

// writesSeen makes the daemon read-only and counts what is sent to it that is not a read.
func writesSeen(server *kataServer) *[]string {
	readOnlyTheInstanceAnswer(server)
	instance := *server.intercept.Load()
	var sent []string
	var mu sync.Mutex
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			mu.Lock()
			sent = append(sent, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		return instance(w, r)
	}
	server.intercept.Store(&hook)
	return &sent
}

func TestAReadOnlyConnectionPublishesNoAgentRecordAtPaneStartOrSwitch(t *testing.T) {
	h := newTeamHost(t, 1)
	seedAgent(t, h.dirs, model.AgentEntry{Block: "3", IssueUID: h.parent, IssueRef: "demo#parent", ProjectID: h.project.ID, PaneBlock: "7", Teammate: "omp", Actor: "dana", Address: "dana/omp-3"})
	h.gateway.runTern = func(context.Context, []string) ([]byte, error) { return lsOf("3", "7"), nil }
	sent := writesSeen(h.kata)

	pruned := as[model.AgentsPruned](t, run(t, h.gateway, model.PruneAgents{Workspace: h.workspace, PaneBlock: "7"}))
	if pruned.Err != nil || len(*sent) != 0 {
		t.Errorf("Pane start: %v, sent %q", pruned.Err, *sent)
	}
	*sent = nil
	reconciled := as[model.AgentsReconciled](t, run(t, h.gateway, model.ReconcileAgents{Workspace: h.workspace, PaneBlock: "7"}))
	if reconciled.Err != nil || len(*sent) != 0 {
		t.Errorf("switch: %v, sent %q", reconciled.Err, *sent)
	}
}

func TestAWriteKataRefusesAsReadOnlyIsMarked(t *testing.T) {
	for name, c := range map[string]struct {
		status        int
		code, message string
		want          bool
	}{
		"a read token":        {http.StatusForbidden, "token_read_only", "this token is read-only; use a token with write access", true},
		"--insecure-readonly": {http.StatusUnauthorized, "auth_required", "mutations and event stream require authentication; daemon is in --insecure-readonly mode", true},
		"a missing token":     {http.StatusUnauthorized, "auth_required", "Authorization bearer required", false},
	} {
		t.Run(name, func(t *testing.T) {
			daemon := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": c.status, "error": map[string]any{"code": c.code, "message": c.message}})
			}), "0.28.0")
			got := as[model.ProjectSaved](t, run(t, newGateway(t, newLocator(daemon.target())), model.CreateProject{Workspace: t.TempDir(), Name: "demo"}))
			if got.Err == nil || got.Err.Error() != c.message || errors.Is(got.Err, model.ErrWriteRefused) != c.want {
				t.Errorf("error %v, want kata's words and marked %v", got.Err, c.want)
			}
		})
	}
}
