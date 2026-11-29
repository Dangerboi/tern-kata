package data

import (
	"context"
	"encoding/json"
	"strconv"

	g "go.kenn.io/kata/pkg/client/generated"
)

// labelsUpdateFloor is the first kata daemon that changes an Issue's labels in one request, all or nothing.
const labelsUpdateFloor = "v0.24.0"

// updatesLabels reports whether the connected daemon takes a label change as one request. An older one is written label by label.
func (c *Client) updatesLabels() bool {
	return c.atLeast(labelsUpdateFloor)
}

// labelChange is what one label request did: the Issue's labels after it, and the labels that request itself attached and
// detached, read from the label events kata recorded for it. A label another actor changed meanwhile, or one the request asked
// for that was already as asked, is in neither list.
type labelChange struct {
	Labels, Added, Removed []string
}

// updateLabels adds and removes labels in one request that applies fully or not at all, and returns what the request changed.
// Nothing to add or remove sends nothing.
func (c *Client) updateLabels(ctx context.Context, projectID int64, uid, actor string, add, remove []string) (issueWrite, labelChange, error) {
	if len(add) == 0 && len(remove) == 0 {
		return issueWrite{}, labelChange{}, nil
	}
	r, e := c.UpdateLabelsWithResponse(ctx, &g.UpdateLabelsRequestOptions{
		PathParams: &g.UpdateLabelsPath{ProjectID: strconv.FormatInt(projectID, 10), Ref: uid},
		Body:       &g.UpdateLabelsBody{Actor: &actor, Add: add, Remove: remove},
	})
	if e != nil {
		return issueWrite{}, labelChange{}, e
	}
	change := labelChange{Labels: r.JSON200.Labels}
	for _, event := range r.JSON200.Events {
		var payload struct {
			Label string `json:"label"`
		}
		if json.Unmarshal([]byte(event.Payload), &payload) != nil || payload.Label == "" {
			continue
		}
		switch event.Type {
		case "issue.labeled":
			change.Added = append(change.Added, payload.Label)
		case "issue.unlabeled":
			change.Removed = append(change.Removed, payload.Label)
		}
	}
	return written(r.JSON200.Changed, r.JSON200.Issue, nil), change, nil
}
