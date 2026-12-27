package data

import (
	"context"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// linkPeer reads the far end of link, by its UID, after a write to or undo of the link at the Issue uid, and says the revision it
// stands at. kata raised it by one, so the history moves an older entry at one less along; any other write in between leaves a
// larger gap and that entry stays refused. Nil when the read fails.
func (c *Client) linkPeer(ctx context.Context, uid string, link *model.UndoLink) []model.PeerRevision {
	if link == nil {
		return nil
	}
	far := link.ToUID
	if link.ToUID == uid {
		far = link.FromUID
	}
	r, err := c.ShowIssueByUIDWithResponse(ctx, &g.ShowIssueByUIDRequestOptions{PathParams: &g.ShowIssueByUIDPath{UID: far}})
	if err != nil || r.JSON200 == nil {
		return nil
	}
	return []model.PeerRevision{{UID: far, After: r.JSON200.Issue.Revision}}
}
