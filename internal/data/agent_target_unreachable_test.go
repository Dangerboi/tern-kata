package data

import (
	"context"
	"net/http"
	"testing"
	"time"

	"go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A verb that takes a short id falls back on the folder's Binding only when no daemon answered. A daemon that answered with a
// refusal or a server error, a connect that timed out in the call and an Issue it does not have are not that: AgentTarget.Unreachable
// is set from the connection's failure alone.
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
