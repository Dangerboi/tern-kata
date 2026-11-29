package data

import (
	"context"
	"strconv"

	"golang.org/x/mod/semver"
	g "go.kenn.io/kata/pkg/client/generated"
)

// labelsUpdateFloor is the first kata daemon that changes an Issue's labels in one request, all or nothing.
const labelsUpdateFloor = "v0.24.0"

// updatesLabels reports whether the connected daemon takes a label change as one request. An older one is written label by label.
func (c *Client) updatesLabels() bool {
	return semver.Compare(c.version, labelsUpdateFloor) >= 0
}

// updateLabels adds and removes labels in one request that applies fully or not at all, and returns the labels the Issue ended
// with. Nothing to add or remove sends nothing.
func (c *Client) updateLabels(ctx context.Context, projectID int64, uid, actor string, add, remove []string) (issueWrite, []string, error) {
	if len(add) == 0 && len(remove) == 0 {
		return issueWrite{}, nil, nil
	}
	r, e := c.UpdateLabelsWithResponse(ctx, &g.UpdateLabelsRequestOptions{
		PathParams: &g.UpdateLabelsPath{ProjectID: strconv.FormatInt(projectID, 10), Ref: uid},
		Body:       &g.UpdateLabelsBody{Actor: &actor, Add: add, Remove: remove},
	})
	if e != nil {
		return issueWrite{}, nil, e
	}
	return written(r.JSON200.Changed, r.JSON200.Issue, nil), r.JSON200.Labels, nil
}
