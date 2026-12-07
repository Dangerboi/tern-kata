package data

import (
	"context"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// peerRevisionFloor is the first kata that raises an Issue's revision on a link write at both ends of the link, and on the old
// parent when a parent is replaced. Before it the far end's revision does not move, so nothing is read.
const peerRevisionFloor = "v0.25.0"

// peerRevisions holds the revisions of the other Issues a link write is about to move, read before it. A nil value (an older
// daemon, or a read that failed) records nothing, and the history then keeps its older entries on those Issues as they are.
type peerRevisions struct {
	before map[string]int64
}

// peersBeforeLink reads the far end of the link a field write adds. The Pane never replaces a parent (kata refuses a second one
// without replace), so no old parent's revision moves.
func (c *Client) peersBeforeLink(ctx context.Context, cmd model.WriteField) *peerRevisions {
	if !c.atLeast(peerRevisionFloor) {
		return nil
	}
	p := &peerRevisions{before: map[string]int64{}}
	if far, err := c.showIssue(ctx, cmd.ProjectID, cmd.Value); err == nil && far.Issue.UID != cmd.UID {
		p.before[far.Issue.UID] = far.Issue.Revision
	}
	return p
}

// peersBefore reads the revision of each Issue by UID.
func (c *Client) peersBefore(ctx context.Context, uids ...string) *peerRevisions {
	if !c.atLeast(peerRevisionFloor) {
		return nil
	}
	p := &peerRevisions{before: map[string]int64{}}
	for _, uid := range uids {
		if rev, ok := c.revisionOf(ctx, uid); ok {
			p.before[uid] = rev
		}
	}
	return p
}

// after reads the same Issues again and returns those whose revision moved.
func (p *peerRevisions) after(ctx context.Context, c *Client) []model.PeerRevision {
	if p == nil {
		return nil
	}
	var moved []model.PeerRevision
	for uid, before := range p.before {
		if now, ok := c.revisionOf(ctx, uid); ok && now != before {
			moved = append(moved, model.PeerRevision{UID: uid, Before: before, After: now})
		}
	}
	return moved
}

func (c *Client) revisionOf(ctx context.Context, uid string) (int64, bool) {
	r, err := c.ShowIssueByUIDWithResponse(ctx, &g.ShowIssueByUIDRequestOptions{PathParams: &g.ShowIssueByUIDPath{UID: uid}})
	if err != nil || r.JSON200 == nil {
		return 0, false
	}
	return r.JSON200.Issue.Revision, true
}

// farEnd is the Issue of the link that is not uid.
func farEnd(uid string, l *model.UndoLink) string {
	if l.FromUID == uid {
		return l.ToUID
	}
	return l.FromUID
}
