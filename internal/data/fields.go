package data

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

type issueWrite struct {
	Changed bool
	Issue   *g.Issue
	Link    *g.LinkOut
	// ParentReady is the parent a close left with no open children, nil when the daemon does not say.
	ParentReady *g.IssueRef
}

func written(changed bool, issue g.Issue, link *g.LinkOut) issueWrite {
	return issueWrite{Changed: changed, Issue: &issue, Link: link}
}

func (c *Client) writeField(ctx context.Context, cmd model.WriteField) (issueWrite, error) {
	actor := &cmd.Actor
	switch cmd.Action {
	case model.AddLabelAction:
		r, e := c.AddLabelWithResponse(ctx, &g.AddLabelRequestOptions{PathParams: &g.AddLabelPath{ProjectID: strconv.FormatInt(cmd.ProjectID, 10), Ref: cmd.UID}, Body: &g.AddLabelBody{Actor: actor, Label: cmd.Value}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.RemoveLabelAction:
		r, e := c.RemoveLabelWithResponse(ctx, &g.RemoveLabelRequestOptions{PathParams: &g.RemoveLabelPath{ProjectID: cmd.ProjectID, Ref: cmd.UID, Label: cmd.Value}, Query: &g.RemoveLabelQuery{Actor: actor}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.AssignOwnerAction:
		r, e := c.AssignIssueWithResponse(ctx, &g.AssignIssueRequestOptions{PathParams: &g.AssignIssuePath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.AssignIssueBody{Actor: actor, Owner: cmd.Value}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.TimedAssignAction:
		seconds, e := strconv.ParseInt(cmd.Value, 10, 64)
		if e != nil {
			return issueWrite{}, localFailure{e}
		}
		r, e := c.ClaimIssueWithResponse(ctx, &g.ClaimIssueRequestOptions{PathParams: &g.ClaimIssuePath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.ClaimIssueBody{Actor: actor, TTLSeconds: &seconds}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.ClaimAction:
		r, e := c.ClaimIssueWithResponse(ctx, &g.ClaimIssueRequestOptions{PathParams: &g.ClaimIssuePath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.ClaimIssueBody{Actor: actor}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.ClearOwnerAction:
		r, e := c.UnassignIssueWithResponse(ctx, &g.UnassignIssueRequestOptions{PathParams: &g.UnassignIssuePath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.UnassignIssueBody{Actor: actor}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.NotifyOnUnblockAction:
		var value any // a null patch value removes the key, as `kata meta unset` does
		if cmd.Value == "on" {
			value = true
		}
		options, _ := metadataPatch(cmd.ProjectID, cmd.UID, cmd.Actor, map[string]any{model.NotifyOnUnblockKey: value})
		r, e := c.PatchIssueMetadataWithResponse(ctx, options)
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.PriorityAction:
		var priority *int64
		if cmd.Value != "-" {
			n, e := strconv.ParseInt(cmd.Value, 10, 64)
			if e != nil {
				return issueWrite{}, localFailure{e}
			}
			priority = &n
		}
		r, e := c.SetIssuePriorityWithResponse(ctx, &g.SetIssuePriorityRequestOptions{PathParams: &g.SetIssuePriorityPath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.SetIssuePriorityBody{Actor: actor, Priority: priority}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
	case model.SetParentAction, model.AddBlockerAction, model.AddRelatedAction:
		linkType := g.CreateLinkRequestBodyTypeParent
		switch cmd.Action {
		case model.AddBlockerAction:
			linkType = g.CreateLinkRequestBodyTypeBlocks
		case model.AddRelatedAction:
			linkType = g.CreateLinkRequestBodyTypeRelated
		}
		r, e := c.CreateLinkWithResponse(ctx, &g.CreateLinkRequestOptions{PathParams: &g.CreateLinkPath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.CreateLinkBody{Actor: actor, Type: linkType, ToRef: cmd.Value}})
		if e != nil {
			return issueWrite{}, e
		}
		return written(r.JSON200.Changed, r.JSON200.Issue, &r.JSON200.Link), nil
	}
	return issueWrite{}, nil
}

var fieldUndoKinds = map[model.Action]model.UndoKind{
	model.AddLabelAction:    model.UndoLabelAdd,
	model.RemoveLabelAction: model.UndoLabelRemove,
	model.AssignOwnerAction: model.UndoOwner,
	model.ClearOwnerAction:  model.UndoOwner,
	model.PriorityAction:    model.UndoPriority,
	model.SetParentAction:   model.UndoLinkAdd,
	model.AddBlockerAction:  model.UndoLinkAdd,
	model.AddRelatedAction:  model.UndoLinkAdd,
}

// fieldError is the text of a refused field write: kata's two refusals of a Link between Projects on different kata servers in
// the Pane's words, any other failure as daemonError gives it.
func fieldError(err error) error {
	envelope, _ := errors.AsType[g.ErrorEnvelope](err)
	switch envelope.ErrorData.Code {
	case "link_server_mismatch":
		if to, _ := envelope.ErrorData.Data["other_project"].(string); to != "" {
			from, _ := envelope.ErrorData.Data["spoke_project"].(string)
			return fmt.Errorf("Project %s is not on the same kata server as %s, so their Issues cannot be linked. Connect %s to that server first.", to, from, to)
		}
		return errors.New("These Projects are not on the same kata server, so their Issues cannot be linked. Connect both to one server first.")
	case "relay_link_unsupported":
		return errors.New("kata cannot link Issues of different Projects when one of them is relayed from another kata server.")
	}
	return daemonError(err)
}

func (c *Client) WriteFieldRecorded(ctx context.Context, cmd model.WriteField) (model.WriteRecord, error) {
	kind, undoable := fieldUndoKinds[cmd.Action]
	if !undoable {
		_, e := c.writeField(ctx, cmd)
		return model.WriteRecord{Unknown: ambiguousWrite(e)}, fieldError(e)
	}
	done := c.recorder(ctx, kind, cmd.ProjectID, cmd.UID, cmd.Actor)
	res, e := c.writeField(ctx, cmd)
	return done(res, ambiguousWrite(e), func(entry *model.UndoEntry) {
		entry.Label = cmd.Value
		entry.Peers = c.linkPeer(ctx, entry.UID, entry.Link)
	}), fieldError(e)
}

func (c *Client) removeLink(ctx context.Context, projectID int64, uid, actor string, linkID int64) (issueWrite, error) {
	r, e := c.DeleteLinkWithResponse(ctx, &g.DeleteLinkRequestOptions{PathParams: &g.DeleteLinkPath{ProjectID: projectID, Ref: uid, LinkID: linkID}, Query: &g.DeleteLinkQuery{Actor: actor}})
	if e != nil {
		return issueWrite{}, e
	}
	return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
}

func (c *Client) FieldLabels(ctx context.Context, cmd model.LoadFieldLabels) (model.FieldLabelsLoaded, error) {
	r, e := c.ListLabelsWithResponse(ctx, &g.ListLabelsRequestOptions{PathParams: &g.ListLabelsPath{ProjectID: cmd.ProjectID}})
	if e != nil {
		return model.FieldLabelsLoaded{}, daemonError(e)
	}
	labels := []string{}
	for _, l := range r.JSON200.Labels {
		labels = append(labels, l.Label)
	}
	return model.FieldLabelsLoaded{UID: cmd.UID, Labels: labels}, nil
}
