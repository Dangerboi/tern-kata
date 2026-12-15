package data

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A verb that takes a short id falls back on the folder's Binding only when no daemon answered. A daemon that answered with a
// refusal or a server error, a call that ran out of its budget after it connected and an Issue it does not have are not that:
// AgentTarget.Unreachable is set from the connection's failure alone. A connect that never completes within the connect budget is
// that failure: no daemon answered.
func TestAnAgentTargetIsUnreachableOnlyWhenNoDaemonAnswered(t *testing.T) {
	read := func(gateway *Gateway, workspace string) model.AgentTarget {
		return as[model.AgentTarget](t, run(t, gateway, model.LoadAgentTarget{Workspace: workspace, Ref: "aa11"}))
	}

	t.Run("no daemon is located", func(t *testing.T) {
		gateway := NewGateway(func(context.Context, string) (Target, error) { return Target{}, client.ErrDaemonUnavailable })
		t.Cleanup(gateway.Close)
		if got := read(gateway, t.TempDir()); got.Err == nil || !got.Unreachable || got.NotFound {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the connect hangs", func(t *testing.T) {
		gateway := NewGateway(func(ctx context.Context, _ string) (Target, error) { <-ctx.Done(); return Target{}, ctx.Err() })
		t.Cleanup(gateway.Close)
		gateway.deadline = 50 * time.Millisecond
		if got := read(gateway, t.TempDir()); got.Err == nil || !got.Unreachable {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the connection is refused", func(t *testing.T) {
		kata := startKata(t, "0.21.0")
		target := kata.target()
		kata.Close()
		gateway := newGateway(t, newLocator(target))
		if got := read(gateway, t.TempDir()); got.Err == nil || !got.Unreachable {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the daemon answers with a server error", func(t *testing.T) {
		kata := startKata(t, "0.21.0")
		gateway := newGateway(t, newLocator(kata.target()))
		workspace, _ := project(t, gateway, "demo")
		hook := func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/api/v1/projects/resolve" {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":500,"error":{"code":"internal","message":"boom"}}`))
			return true
		}
		kata.intercept.Store(&hook)
		if got := read(gateway, workspace); got.Err == nil || got.Unreachable || got.NotFound {
			t.Errorf("%+v", got)
		}
	})
	t.Run("the daemon has no such Issue", func(t *testing.T) {
		kata := startKata(t, "0.21.0")
		gateway := newGateway(t, newLocator(kata.target()))
		workspace, _ := project(t, gateway, "demo")
		if got := read(gateway, workspace); got.Err == nil || got.Unreachable || !got.NotFound {
			t.Errorf("%+v", got)
		}
	})
}

// The read carries the uid of the daemon it was made on, from the same connection, for every answer a daemon gave; with no daemon
// there is none to carry.
func TestAnAgentTargetCarriesTheUidOfTheDaemonThatAnsweredIt(t *testing.T) {
	kata := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, demo := project(t, gateway, "demo")
	issue := createIssue(t, gateway, workspace, demo, "an issue")
	uid, _ := gateway.CurrentDaemon(context.Background(), workspace)
	if uid == "" {
		t.Fatal("the test daemon names no instance")
	}
	read := func(ref string) model.AgentTarget {
		return as[model.AgentTarget](t, run(t, gateway, model.LoadAgentTarget{Workspace: workspace, Ref: ref}))
	}
	if got := read(issue); got.Err != nil || got.DaemonUID != uid {
		t.Errorf("found: %+v, want uid %q", got, uid)
	}
	if got := read("zzzz"); !got.NotFound || got.DaemonUID != uid {
		t.Errorf("not found: %+v, want uid %q", got, uid)
	}
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/projects/resolve" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":500,"error":{"code":"internal","message":"boom"}}`))
		return true
	}
	kata.intercept.Store(&hook)
	if got := read("aa11"); got.Err == nil || got.NotFound || got.Unreachable || got.DaemonUID != uid {
		t.Errorf("server error: %+v, want uid %q", got, uid)
	}
	kata.intercept.Store(nil)

	down := NewGateway(func(context.Context, string) (Target, error) { return Target{}, client.ErrDaemonUnavailable })
	t.Cleanup(down.Close)
	if got := as[model.AgentTarget](t, run(t, down, model.LoadAgentTarget{Workspace: workspace, Ref: "aa11"})); !got.Unreachable || got.DaemonUID != "" {
		t.Errorf("unreachable: %+v, want no uid", got)
	}
}

// A folder bound to a Project the reached daemon has not initialised is a daemon that says no such Issue: the folder's Project is
// another daemon's, whose entries the verbs then match by the Binding.
func TestAnAgentTargetInAFolderBoundToAProjectTheDaemonLacksIsNotFound(t *testing.T) {
	kata := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n\n[project]\nname = \"only-on-d2\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	uid, _ := gateway.CurrentDaemon(context.Background(), workspace)
	got := as[model.AgentTarget](t, run(t, gateway, model.LoadAgentTarget{Workspace: workspace, Ref: "aa11"}))
	if got.Err == nil || !got.NotFound || got.Unreachable || got.DaemonUID != uid {
		t.Errorf("%+v, want NotFound from daemon %q", got, uid)
	}
}

// A call that connects and then runs out of its budget is another error: a daemon was there, so a verb refuses instead of matching
// by the folder's Binding.
func TestAnAgentTargetCallThatTimesOutAfterConnectingIsNotUnreachable(t *testing.T) {
	kata := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, _ := project(t, gateway, "demo")
	gateway.callBudget = 100 * time.Millisecond
	// The handler never reads the request body, so the server does not notice the client leaving: the test lets it go.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	stall := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v1/projects/resolve" {
			return false
		}
		<-release
		return true
	}
	kata.intercept.Store(&stall)
	got := as[model.AgentTarget](t, run(t, gateway, model.LoadAgentTarget{Workspace: workspace, Ref: "aa11"}))
	if got.Err == nil || got.Unreachable || got.NotFound {
		t.Errorf("%+v, want another error", got)
	}
}

// Only a bare short id is read against the folder's Binding, so only it is told "no such Issue" when the daemon lacks the bound
// Project. A qualified ref or a uid keeps the daemon's own words as a failed read.
func TestAnAgentTargetOfAQualifiedRefOrUidInAFolderBoundToAProjectTheDaemonLacksKeepsTheDaemonsWords(t *testing.T) {
	kata := startKata(t, "0.21.0")
	gateway := newGateway(t, newLocator(kata.target()))
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, ".kata.toml"), []byte("version = 1\n\n[project]\nname = \"only-on-d2\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"other#bb22", "01HZZZZZZZZZZZZZZZZZZZZZZZ"} {
		got := as[model.AgentTarget](t, run(t, gateway, model.LoadAgentTarget{Workspace: workspace, Ref: ref}))
		if got.Err == nil || got.NotFound || got.Unreachable || !strings.Contains(got.Err.Error(), "is not set up on this daemon") {
			t.Errorf("%s: %+v, want the daemon's words as a failed read, not NotFound", ref, got)
		}
	}
}
