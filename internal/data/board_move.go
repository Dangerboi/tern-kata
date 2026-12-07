package data

import (
	"context"
	"net/http"

	"github.com/Dangerboi/tern-kata/internal/model"
	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
)

// MoveBoardCard applies a Board move's plan in the order kata's web Board does: reopen, one metadata patch, each label removed,
// claim, release. Every step but the claim is guarded by If-Match on the revision the last step left, starting from cmd.Revision;
// the claim takes no guard, because kata refuses it for another's live claim by itself. A step answered 412, or a step that is not
// the last one whose answer carries a revision other than the one it was sent or the next, means the Issue changed since the
// Board showed it: the move stops and says so.
func (c *Client) MoveBoardCard(ctx context.Context, cmd model.MoveBoardCardCmd) (model.BoardCardMoved, error) {
	moved, err := c.applyPlan(ctx, cmd.ProjectID, cmd.UID, cmd.Actor, cmd.Revision, cmd.Plan)
	moved.UID, moved.Connection = cmd.UID, cmd.Connection
	if err != nil && len(moved.Landed) > 0 {
		moved.Err, err = err, nil // steps landed: the answer carries the failure so the Board can say how far the move got
	}
	return moved, err
}

// applyPlan runs plan's steps against the Issue uid, ending at the first step that fails. Conflict is set when the Issue changed
// under it.
func (c *Client) applyPlan(ctx context.Context, projectID int64, uid, actor string, revision int64, plan model.BoardMovePlan) (model.BoardCardMoved, error) {
	type step struct {
		what    string
		guarded bool
		run     func(tag *string) (*g.Issue, error)
	}
	var steps []step
	if plan.Reopen {
		steps = append(steps, step{"reopened", true, func(tag *string) (*g.Issue, error) {
			r, err := c.ReopenIssueWithResponse(ctx, &g.ReopenIssueRequestOptions{PathParams: &g.ReopenIssuePath{ProjectID: projectID, Ref: uid}, Body: &g.ReopenIssueBody{Actor: &actor}, Header: &g.ReopenIssueHeaders{IfMatch: tag}})
			if err != nil {
				return nil, err
			}
			return &r.JSON200.Issue, nil
		}})
	}
	if len(plan.Metadata) > 0 {
		steps = append(steps, step{"its signals cleared", true, func(tag *string) (*g.Issue, error) {
			options, _ := metadataPatch(projectID, uid, actor, plan.Metadata)
			options.Header = &g.PatchIssueMetadataHeaders{IfMatch: tag}
			r, err := c.PatchIssueMetadataWithResponse(ctx, options)
			if err != nil {
				return nil, err
			}
			return &r.JSON200.Issue, nil
		}})
	}
	for _, label := range plan.RemoveLabels {
		steps = append(steps, step{"label " + label + " removed", true, func(tag *string) (*g.Issue, error) {
			r, err := c.RemoveLabelWithResponse(ctx, &g.RemoveLabelRequestOptions{PathParams: &g.RemoveLabelPath{ProjectID: projectID, Ref: uid, Label: label}, Query: &g.RemoveLabelQuery{Actor: &actor}, Header: &g.RemoveLabelHeaders{IfMatch: tag}})
			if err != nil {
				return nil, err
			}
			return &r.JSON200.Issue, nil
		}})
	}
	if plan.Claim {
		steps = append(steps, step{"claimed", false, func(*string) (*g.Issue, error) {
			r, err := c.ClaimIssueWithResponse(ctx, &g.ClaimIssueRequestOptions{PathParams: &g.ClaimIssuePath{ProjectID: projectID, Ref: uid}, Body: &g.ClaimIssueBody{Actor: &actor}})
			if err != nil {
				return nil, err
			}
			return &r.JSON200.Issue, nil
		}})
	}
	if plan.Release {
		steps = append(steps, step{"released", true, func(tag *string) (*g.Issue, error) {
			r, err := c.UnassignIssueWithResponse(ctx, &g.UnassignIssueRequestOptions{PathParams: &g.UnassignIssuePath{ProjectID: projectID, Ref: uid}, Body: &g.UnassignIssueBody{Actor: &actor}, Header: &g.UnassignIssueHeaders{IfMatch: tag}})
			if err != nil {
				return nil, err
			}
			return &r.JSON200.Issue, nil
		}})
	}
	rev := revision
	var landed []string
	for i, s := range steps {
		var tag *string
		if s.guarded {
			t := etag(rev)
			tag = &t
		}
		issue, err := s.run(tag)
		if client.StatusCode(err) == http.StatusPreconditionFailed {
			return model.BoardCardMoved{Conflict: true, Landed: landed}, nil
		}
		if err != nil {
			return model.BoardCardMoved{Landed: landed}, daemonError(err)
		}
		landed = append(landed, s.what)
		if i < len(steps)-1 {
			if issue.Revision != rev && issue.Revision != rev+1 {
				return model.BoardCardMoved{Conflict: true, Landed: landed}, nil
			}
			rev = issue.Revision
		}
	}
	return model.BoardCardMoved{}, nil
}
