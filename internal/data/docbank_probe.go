package data

import (
	"context"
	"net/http"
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

// loadDocbankProbe asks the default kata daemon, the one whose config.toml the Docbank row describes and not the daemon the Pane
// is switched to, whether Docbank answers and accepts the daemon's key. It runs apart from LoadConfigFiles, so a slow Docbank never
// holds the Page's rows. An answer with no Line adds nothing to the row.
func (g *Gateway) loadDocbankProbe(ctx context.Context, cmd model.LoadDocbankProbe) model.Msg {
	ctx, cancel := context.WithTimeout(ctx, docbankProbeBudget)
	defer cancel()
	return model.DocbankProbeLoaded{Request: cmd.Request, Line: g.docbankProbeLine(ctx)}
}

func (g *Gateway) docbankProbeLine(ctx context.Context) string {
	if g.defaultLocate == nil {
		return ""
	}
	c, err := connectLocated(ctx, g.defaultLocate, "")
	if err != nil || !c.atLeast(docbankProbeFloor) {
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

// docbankProbeWords words kata's probe answer: Docbank answered and took the key, answered and refused it (401 or 403), answered
// with another status, or did not answer.
func docbankProbeWords(reachable, keyAccepted bool, status *int64) string {
	switch {
	case !reachable:
		return "Docbank is not reachable"
	case keyAccepted:
		return "Docbank answers and accepts the key"
	case status == nil:
		return "Docbank answers but does not accept the key"
	case *status == http.StatusUnauthorized || *status == http.StatusForbidden:
		return "Docbank refuses the key (HTTP " + strconv.FormatInt(*status, 10) + ")"
	}
	return "Docbank answered HTTP " + strconv.FormatInt(*status, 10)
}
