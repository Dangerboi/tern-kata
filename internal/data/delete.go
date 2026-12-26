package data

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

// deleteConfirmation is the value of kata's X-Kata-Confirm header: "DELETE " and the Issue's project#short id, the form kata's
// `kata delete --confirm` takes. kata refuses a delete without it (confirm_required) or with another (confirm_mismatch).
func deleteConfirmation(qualifiedID string) string { return "DELETE " + qualifiedID }

// deleteRaw soft-deletes the Issue with kata's own error and answer. A non-empty reason goes to kata with the delete.
func (c *Client) deleteRaw(ctx context.Context, cmd model.DeleteIssueCmd) (issueWrite, error) {
	confirm := deleteConfirmation(cmd.QualifiedID)
	body := g.DeleteIssueBody{Actor: cmd.Actor}
	if reason := strings.TrimSpace(cmd.Reason); reason != "" {
		body.Reason = &reason
	}
	r, err := c.DeleteIssueWithResponse(ctx, &g.DeleteIssueRequestOptions{
		PathParams: &g.DeleteIssuePath{ProjectID: cmd.ProjectID, Ref: cmd.UID},
		Header:     &g.DeleteIssueHeaders{XKataConfirm: &confirm},
		Body:       &body,
	})
	if err != nil {
		return issueWrite{}, err
	}
	return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
}

func (c *Client) DeleteRecorded(ctx context.Context, cmd model.DeleteIssueCmd) (model.WriteRecord, error) {
	done := c.recorder(ctx, model.UndoDelete, cmd.ProjectID, cmd.UID, cmd.Actor)
	res, err := c.deleteRaw(ctx, cmd)
	return done(res, ambiguousWrite(err)), daemonError(err)
}

func (c *Client) restoreRaw(ctx context.Context, projectID int64, uid, actor string) (issueWrite, error) {
	r, err := c.RestoreIssueWithResponse(ctx, &g.RestoreIssueRequestOptions{
		PathParams: &g.RestoreIssuePath{ProjectID: projectID, Ref: uid},
		Body:       &g.RestoreIssueBody{Actor: actor},
	})
	if err != nil {
		return issueWrite{}, err
	}
	return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
}

// RestoreIssue restores the Issue and reports whether kata changed it: kata answers an Issue that is not deleted with no change.
func (c *Client) RestoreIssue(ctx context.Context, cmd model.RestoreIssueCmd) (model.IssueRestored, error) {
	res, err := c.restoreRaw(ctx, cmd.ProjectID, cmd.UID, cmd.Actor)
	if err != nil {
		return model.IssueRestored{}, daemonError(err)
	}
	return model.IssueRestored{UID: cmd.UID, Changed: res.Changed}, nil
}

func (c *Client) showIssueIncludingDeleted(ctx context.Context, projectID int64, uid string) (*g.ShowIssueResponseBody, error) {
	include := true
	r, err := c.ShowIssueWithResponse(ctx, &g.ShowIssueRequestOptions{
		PathParams: &g.ShowIssuePath{ProjectID: projectID, Ref: uid},
		Query:      &g.ShowIssueQuery{IncludeDeleted: &include},
	})
	if err != nil {
		return nil, err
	}
	return r.JSON200, nil
}

// showForEntry reads the Issue an Undo entry concerns: a deleted Issue is read with deleted Issues included, since it is the
// state the entry's change left.
func (c *Client) showForEntry(ctx context.Context, e model.UndoEntry) (*g.ShowIssueResponseBody, error) {
	if e.Kind == model.UndoDelete {
		return c.showIssueIncludingDeleted(ctx, e.ProjectID, e.UID)
	}
	return c.showIssue(ctx, e.ProjectID, e.UID)
}

// LookupDeleted reads the Issue the reference names with deleted Issues included. A ULID is read without a Project.
func (c *Client) LookupDeleted(ctx context.Context, cmd model.LookupDeleted) (model.DeletedLooked, error) {
	var shown *g.ShowIssueResponseBody
	if cmd.ByUID {
		include := true
		r, err := c.ShowIssueByUIDWithResponse(ctx, &g.ShowIssueByUIDRequestOptions{
			PathParams: &g.ShowIssueByUIDPath{UID: cmd.Ref},
			Query:      &g.ShowIssueByUIDQuery{IncludeDeleted: &include},
		})
		if err != nil {
			return model.DeletedLooked{}, daemonError(err)
		}
		shown = r.JSON200
	} else {
		var err error
		if shown, err = c.showIssueIncludingDeleted(ctx, cmd.ProjectID, cmd.Ref); err != nil {
			return model.DeletedLooked{}, daemonError(err)
		}
	}
	i := shown.Issue
	found := model.DeletedIssue{UID: i.UID, ProjectID: i.ProjectID, ShortID: i.ShortID, Title: i.Title, Deleted: i.DeletedAt != nil}
	if found.Deleted {
		c.fillDeleteRecord(ctx, cmd.Actor, shown, &found)
	}
	return model.DeletedLooked{Ref: cmd.Typed, Issue: found}, nil
}

// deleteReasonPrefix starts the comment that holds the reason of a delete made while the daemon recorded none on the event.
const deleteReasonPrefix = "Deleted: "

// fillDeleteRecord adds who deleted the Issue, when and why, from kata's issue.soft_deleted event. A delete with no reason on the
// event shows the newest "Deleted: " comment, where a delete made before kata v0.25 kept it. Whatever cannot be read is left
// empty: the card is the same without it.
func (c *Client) fillDeleteRecord(ctx context.Context, actor string, shown *g.ShowIssueResponseBody, found *model.DeletedIssue) {
	const page = 1000
	var newest, restored *g.EventEnvelope
	var after int64
	for {
		limit := int64(page)
		query := g.PollProjectEventsQuery{Issue: &found.UID, Limit: &limit}
		if after > 0 {
			query.AfterID = &after
		}
		if actor != "" {
			query.Actor = &actor
		}
		r, err := c.PollProjectEventsWithResponse(ctx, &g.PollProjectEventsRequestOptions{
			PathParams: &g.PollProjectEventsPath{ProjectID: found.ProjectID},
			Query:      &query,
		})
		if err != nil || r.JSON200 == nil {
			return
		}
		for i := range r.JSON200.Events {
			e := &r.JSON200.Events[i]
			switch {
			case e.Type == "issue.soft_deleted" && (newest == nil || e.EventID > newest.EventID):
				newest = e
			case e.Type == restoreEventType && (restored == nil || e.EventID > restored.EventID):
				restored = e
			}
		}
		if len(r.JSON200.Events) < page || r.JSON200.NextAfterID <= after {
			break
		}
		after = r.JSON200.NextAfterID
	}
	if newest == nil {
		return
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(newest.Payload, &payload)
	found.DeletedBy, found.DeletedAt, found.DeleteReason = newest.Actor, newest.CreatedAt, strings.TrimSpace(payload.Reason)
	if found.DeleteReason != "" {
		return
	}
	// A comment from an earlier delete (before a restore) or one written after this delete is not this delete's reason.
	var latest time.Time
	for _, comment := range shown.Comments {
		if restored != nil && !comment.CreatedAt.After(restored.CreatedAt) || comment.CreatedAt.After(newest.CreatedAt) {
			continue
		}
		if rest, ok := strings.CutPrefix(comment.Body, deleteReasonPrefix); ok && !comment.CreatedAt.Before(latest) {
			latest, found.DeleteReason = comment.CreatedAt, strings.TrimSpace(rest)
		}
	}
}

const restoreEventType = "issue.restored"
