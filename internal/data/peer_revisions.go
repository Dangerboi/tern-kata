package data

import (
	"context"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// peerRevisionFloor is the first kata that raises an Issue's revision on a link write at both ends of the link. Before it the far
// end's revision does not move, so nothing is read.
const peerRevisionFloor = "v0.25.0"

func (c *Client) linksMoveBothRevisions() bool { return c.atLeast(peerRevisionFloor) }

// linkPeer reads the far end of link, by its UID, after a write to or undo of the link at the Issue uid, and says the revision it
// stands at. kata raised it by one, so the history moves an older entry at one less along; any other write in between leaves a
// larger gap and that entry stays refused. Nil on an older daemon or when the read fails.
func (c *Client) linkPeer(ctx context.Context, uid string, link *model.UndoLink) []model.PeerRevision {
	if link == nil || !c.linksMoveBothRevisions() {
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
