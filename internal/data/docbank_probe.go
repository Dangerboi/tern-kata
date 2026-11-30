package data

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	"go.kenn.io/kata/pkg/client"

	"github.com/Dangerboi/tern-kata/internal/model"
)

const (
	// docbankProbeFloor is the first kata release whose daemon answers GET /api/v1/docbank/probe (API 0.54.0).
	docbankProbeFloor = "v0.24.0"
	// docbankProbeBudget bounds the whole probe, connect included. The daemon limits its own Docbank call to 5 s, so this is a little
	// above it: a slow Docbank is answered by the daemon, and only a daemon that does not answer at all is given up on here.
	docbankProbeBudget = 7 * time.Second
)

// loadDocbankProbe asks the default local kata daemon, the one whose config.toml the Docbank row describes and not the daemon the
// Pane is switched to, whether Docbank answers and accepts the daemon's key. kata's discovery picks that daemon only when nothing
// selects another (see defaultDaemonSelected); otherwise no daemon is asked and the row adds nothing. It runs apart from
// LoadConfigFiles, so a slow Docbank never holds the Page's rows. An answer with no Line adds nothing to the row.
func (g *Gateway) loadDocbankProbe(ctx context.Context, cmd model.LoadDocbankProbe) model.Msg {
	ctx, cancel := context.WithTimeout(ctx, docbankProbeBudget)
	defer cancel()
	return model.DocbankProbeLoaded{Request: cmd.Request, Line: g.docbankProbeLine(ctx)}
}

func (g *Gateway) docbankProbeLine(ctx context.Context) string {
	if g.defaultLocate == nil || !g.defaultDaemonSelected(ctx) {
		return ""
	}
	c, err := connectLocated(ctx, g.defaultLocate, "")
	// connectLocated discovers again, so a `kata daemon use` since defaultDaemonSelected may have moved discovery to a remote daemon.
	// The located target tells remote from local and no more: a switch to a local profile in that window is not seen (shortcut: kata's
	// public client exposes only Remote of the daemon it chose).
	if err != nil || c.kind == model.DaemonRemote || !c.atLeast(docbankProbeFloor) {
		return ""
	}
	response, err := c.ProbeDocbankWithResponse(ctx)
	if err != nil {
		if client.StatusCode(err) == http.StatusServiceUnavailable && daemonCode(err) == "docbank_key_unavailable" {
			return "key does not resolve: kata cannot read its Docbank API key"
		}
		return ""
	}
	if response.JSON200 == nil {
		return ""
	}
	return docbankProbeWords(response.JSON200.Reachable, response.JSON200.KeyAccepted, response.JSON200.HTTPStatus)
}

// defaultDaemonSelected says kata's discovery, run from the Pane's working directory with no switch, lands on the home's default
// local daemon: no KATA_SERVER, no .kata.local.toml pin, and no active_daemon naming a remote or a local profile. Discovery then
// yields the daemon whose config.toml the Docbank row reads; kata's public client has no way to ask for that daemon alone. A
// catalog or a pin that cannot be read decides nothing here, so each counts as not selected. A pin naming the default local entry
// is no case of its own: kata v0.24.0 refuses it (server.daemon requires an explicit local profile with home and instance_uid), so
// discovery fails and nothing is asked.
func (g *Gateway) defaultDaemonSelected(ctx context.Context) bool {
	if os.Getenv("KATA_SERVER") != "" {
		return false
	}
	pinCtx, cancel := context.WithTimeout(ctx, g.deadline)
	defer cancel()
	pin, err := workspacePin(pinCtx, g.workspace)
	if err != nil || pin.URL != "" || pin.Daemon != "" {
		return false
	}
	catalog, err := ReadCatalog()
	if err != nil || catalog.Active == "" {
		return err == nil
	}
	entry, found := catalog.Entry(catalog.Active)
	return found && entry.Local && entry.Home == ""
}

// docbankProbeWords words kata's probe answer: Docbank answered and took the key, answered and refused it (401 or 403), answered
// with another status, did not answer, or something answered at the url that was not Docbank (reachable, no key accepted and no
// status: the case kata doctor words as "Something answered at the [docbank] url, but not as Docbank").
func docbankProbeWords(reachable, keyAccepted bool, status *int64) string {
	switch {
	case !reachable:
		return "Docbank is not reachable"
	case keyAccepted:
		return "Docbank answers and accepts the key"
	case status == nil:
		return "Something answers at the Docbank url, but not as Docbank"
	case *status == http.StatusUnauthorized || *status == http.StatusForbidden:
		return "Docbank refuses the key (HTTP " + strconv.FormatInt(*status, 10) + ")"
	}
	return "Docbank answered HTTP " + strconv.FormatInt(*status, 10)
}
