package data

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"go.kenn.io/kata/pkg/client"
	"go.kenn.io/kit/consolewindow"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
	"github.com/Dangerboi/tern-kata/internal/envname"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// kataRunTimeout bounds a kata run (`daemon restart` returns once the replacement daemon is ready, migrations included; `docbank
// setup` is bounded alike). The runs do not follow the Pane's cancellation: a Pane Tern closes would otherwise kill kata
// mid-run. A var so tests can shorten it.
var kataRunTimeout = 2 * time.Minute

// RestartDaemon restarts the local kata daemon the Pane is connected to for workspace: `kata daemon restart` with that daemon's
// KATA_HOME, the Pane's environment otherwise. kata keeps the replacement's listen address and flags (it re-executes the daemon
// with its own arguments), restarts only the daemon of that home, and refuses --daemon, so a catalog profile is reached through its
// home. A remote daemon is refused and nothing runs. Like the Docbank switch the run does not follow ctx's cancellation and Close
// waits for it.
func (g *Gateway) RestartDaemon(ctx context.Context, workspace string) error {
	c, err := g.client(ctx, workspace)
	if err != nil {
		return err
	}
	if c.kind == model.DaemonRemote {
		return errors.New("a remote daemon is restarted on its own machine: run `kata daemon restart` there")
	}
	home, profile := c.entry.Home, c.entry.Home != ""
	if !profile {
		if home, err = kataHome(); err != nil {
			return err
		}
	}
	done, ok := g.track()
	if !ok {
		return errors.New("the Pane is closing, so the daemon was not restarted")
	}
	defer done()
	env := os.Environ()
	if profile {
		env = profileEnv()
	}
	if err := runKata(ctx, home, env, "daemon", "restart"); err != nil {
		return err
	}
	// The connection read the old daemon's version when it was made: the next call connects again and reads the new one.
	g.forget(workspace, c)
	return nil
}

// restartRouteFloor is the first kata daemon with the restart route for search by meaning.
const restartRouteFloor = "v0.24.0"

// restartKataDaemon answers the Pane's RestartKataDaemon with the restart's outcome: through kata's restart route when the Pane
// asked for it and the daemon is new enough, otherwise by `kata daemon restart`.
func (g *Gateway) restartKataDaemon(ctx context.Context, cmd model.RestartKataDaemon) model.Msg {
	ctx = withConnection(ctx, cmd.Connection)
	var err error
	if cmd.Route && g.daemonAtLeast(ctx, cmd.Workspace, restartRouteFloor) {
		err = g.restartThroughRoute(ctx, cmd.Workspace)
	} else {
		err = g.RestartDaemon(ctx, cmd.Workspace)
	}
	return model.KataDaemonRestarted{Err: err, Connection: cmd.Connection, NotSent: notSent(err)}
}

// restartThroughRoute has the daemon restart itself. kata answers 202 before the restart is done, while the old daemon still
// serves, so the connection, which holds the old daemon's version, is kept until that daemon has gone away or been replaced; only
// then is it dropped and made again, against the new one. A daemon that is still the old one after restartWait fails the restart
// and keeps its connection. A switch to another daemon after kata accepted the restart ends the wait at once, in the wait and in the
// reconnect, and the restart answers as not sent: its outcome is the old connection's, which the Pane has left, so nothing is
// reported.
func (g *Gateway) restartThroughRoute(ctx context.Context, workspace string) error {
	c, err := g.client(ctx, workspace)
	if err != nil {
		return err
	}
	old := bootTime(ctx, c)
	if err := c.RestartLocalEmbeddings(ctx); err != nil {
		return err
	}
	deadline := time.Now().Add(restartWait)
	if err := g.waitForReplacement(ctx, c, old, deadline); err != nil {
		return err
	}
	g.forget(workspace, c)
	// The replacement may not be listening yet: connect until it does.
	for {
		if _, err = g.client(ctx, workspace); err == nil || notSent(err) || ctx.Err() != nil || !time.Now().Before(deadline) {
			return err
		}
		if !sleepContext(ctx, restartPoll) {
			return ctx.Err()
		}
	}
}

// restartWait bounds how long the Pane waits, after kata's restart route answered 202, for the old daemon to go away and the
// replacement to answer. It covers what kata does after the 202 besides the swap: waiting for the start lock, the startup check
// and migrations, each of which may take as long as a minute, so it is as long as kataRunTimeout, which bounds the same restart
// when kata is run. A var so tests can shorten it.
var restartWait = kataRunTimeout

// restartPoll is the pause between the reads that watch for the replacement. A var so tests can shorten it.
var restartPoll = 250 * time.Millisecond

// restartStatusPoll is the pause between reads of the embeddings status that look for a failed helper. The read costs the old daemon
// more than a health read (kata inspects the local embedding set-up each time), so it is made as often as the Pane's own status
// poll, not as often as the health read. A var so tests can shorten it.
var restartStatusPoll = 2 * time.Second

// bootTime is when the daemon started, as its health answer says, empty when it cannot be read. kata keeps its instance uid and
// its pid across a restart (the daemon re-executes itself), so only the start time tells a replacement from the daemon it replaced.
func bootTime(ctx context.Context, c *Client) string {
	ctx, cancel := context.WithTimeout(ctx, restartPoll*4+time.Second)
	defer cancel()
	health, err := c.HealthWithResponse(ctx)
	if err != nil || health.JSON200 == nil {
		return ""
	}
	return health.JSON200.StartedAt.UTC().Format(time.RFC3339Nano)
}

// waitForReplacement returns once the daemon c reaches has gone away or answers with a start time other than old: it was
// replaced at the same address. A daemon that stops answering in time is hung, not gone. With no old start time only a daemon that
// went away ends the wait. The wait running out is an error. A switch to another daemon, seen before each read, ends it with
// errStaleConnection, and the left daemon is read no more.
func (g *Gateway) waitForReplacement(ctx context.Context, c *Client, old string, deadline time.Time) error {
	var statusAt time.Time
	for {
		g.mu.Lock()
		stale := g.staleFor(ctx)
		g.mu.Unlock()
		if stale {
			return errStaleConnection
		}
		readCtx, cancel := context.WithDeadline(ctx, deadline)
		health, err := c.HealthWithResponse(readCtx)
		cancel()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil && client.StatusCode(err) == 0 && !errors.Is(err, context.DeadlineExceeded):
			return nil
		case err == nil && health.JSON200 != nil && old != "" && health.JSON200.StartedAt.UTC().Format(time.RFC3339Nano) != old:
			return nil
		}
		if now := time.Now(); !now.Before(statusAt) {
			statusAt = now.Add(restartStatusPoll)
			if err := restartHelperFailure(ctx, c, deadline); err != nil {
				return err
			}
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the kata daemon did not restart within %s", restartWait)
		}
		if !sleepContext(ctx, restartPoll) {
			return ctx.Err()
		}
	}
}

// restartHelperFailure is kata's reason when the restart it answered 202 to has failed: its helper (which runs the startup check
// on the new configuration) ended with an error, which kata leaves on the setup job, back at the restart it owes and no longer
// restarting. The daemon is still the old one then and stays so, so waiting for it to be replaced would only run out the clock.
// Nil while the status cannot be read or shows no such failure.
func restartHelperFailure(ctx context.Context, c *Client, deadline time.Time) error {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	loaded, err := c.EmbeddingsStatus(ctx, model.LoadEmbeddingsStatus{})
	if err != nil {
		return nil
	}
	if s := loaded.Status; s.RestartOwed() && !s.RestartInProgress && s.Job.Error != "" {
		return errors.New(oneLine(s.Job.Error))
	}
	return nil
}

// sleepContext waits d and reports false when ctx ended first.
func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// profileEnv is the Pane's environment without the route and storage variables (KATA_DB, KATA_DSN and the rest of routeNames):
// kata reads them before a catalog profile's own storage, so they would name another runtime namespace than the profile's.
func profileEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(routeNames, func(r string) bool { return envname.Equal(name, r, envname.CaseInsensitive) })
	})
}

// track registers a run that must outlive ctx's cancellation so Close waits for it. It reports false once the Gateway is
// closing; otherwise done must be called when the run ends.
func (g *Gateway) track() (done func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, false
	}
	g.switches.Add(1)
	return g.switches.Done, true
}

// runKata runs kata with args and env plus KATA_HOME=kataHome, on a context that ignores ctx's cancellation and ends after
// kataRunTimeout. Its error is kata's last non-empty stderr line, or the run's own error when kata printed none; a kata killed at
// the timeout is reported as not having answered in time.
func runKata(ctx context.Context, kataHome string, env []string, args ...string) error {
	exe := kataExecutable()
	if exe == "" {
		return errors.New("kata is not on PATH")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), kataRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(env, "KATA_HOME="+kataHome)
	cmd.WaitDelay = ompext.KataRunWaitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	consolewindow.Hide(cmd)
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("kata did not answer within %s", kataRunTimeout)
	}
	if line := lastLine(stderr.String()); line != "" {
		return errors.New(line)
	}
	return err
}
