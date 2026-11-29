package data

import (
	"context"
	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
	"slices"
	"strconv"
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
	case model.ClearOwnerAction:
		r, e := c.UnassignIssueWithResponse(ctx, &g.UnassignIssueRequestOptions{PathParams: &g.UnassignIssuePath{ProjectID: cmd.ProjectID, Ref: cmd.UID}, Body: &g.UnassignIssueBody{Actor: actor}})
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

func (c *Client) WriteFieldRecorded(ctx context.Context, cmd model.WriteField) (model.WriteRecord, error) {
	kind, undoable := fieldUndoKinds[cmd.Action]
	if !undoable {
		_, e := c.writeField(ctx, cmd)
		return model.WriteRecord{Unknown: ambiguousWrite(e)}, daemonError(e)
	}
	done := c.recorder(ctx, kind, cmd.ProjectID, cmd.UID, cmd.Actor)
	res, e := c.writeField(ctx, cmd)
	return done(res, ambiguousWrite(e), func(entry *model.UndoEntry) { entry.Label = cmd.Value }), daemonError(e)
}

func (c *Client) removeLink(ctx context.Context, projectID int64, uid, actor string, linkID int64) (issueWrite, error) {
	r, e := c.DeleteLinkWithResponse(ctx, &g.DeleteLinkRequestOptions{PathParams: &g.DeleteLinkPath{ProjectID: projectID, Ref: uid, LinkID: linkID}, Query: &g.DeleteLinkQuery{Actor: actor}})
	if e != nil {
		return issueWrite{}, e
	}
	return written(r.JSON200.Changed, r.JSON200.Issue, nil), nil
}

// moveStep is one label request a Move sent. Answered says kata answered it; Changed says its answer recorded the change. A
// request that failed or was never sent is not Answered.
type moveStep struct {
	Answered, Changed bool
}

// movePartial says kata answered some label as already as asked: someone else made that change, so the Move is not wholly its
// own and undo refuses. A request that failed or was never sent is the Move's own failure and does not count.
func movePartial(steps []moveStep) bool {
	return slices.ContainsFunc(steps, func(s moveStep) bool { return s.Answered && !s.Changed })
}

func (c *Client) move(ctx context.Context, cmd model.MoveIssueCmd) (added, removed []string, steps []moveStep, last issueWrite, err error) {
	write := model.WriteField{Workspace: cmd.Workspace, UID: cmd.UID, ProjectID: cmd.ProjectID, Actor: cmd.Actor}
	step := func(action model.Action, label string) bool {
		write.Action, write.Value = action, label
		res, e := c.writeField(ctx, write)
		if e != nil {
			err = e
			return false
		}
		steps = append(steps, moveStep{Answered: true, Changed: res.Changed})
		if res.Changed {
			last = res
			if action == model.AddLabelAction {
				added = append(added, label)
			} else {
				removed = append(removed, label)
			}
		}
		return true
	}
	if cmd.Add != "" && !step(model.AddLabelAction, cmd.Add) {
		return
	}
	for _, label := range cmd.Remove {
		if !step(model.RemoveLabelAction, label) {
			return
		}
	}
	return
}

func (c *Client) MoveRecorded(ctx context.Context, cmd model.MoveIssueCmd) (model.WriteRecord, error) {
	done := c.recorder(ctx, model.UndoLaneMove, cmd.ProjectID, cmd.UID, cmd.Actor)
	if c.updatesLabels() {
		return c.moveAtomic(ctx, cmd, done)
	}
	added, removed, steps, last, err := c.move(ctx, cmd)
	return done(last, ambiguousWrite(err), func(entry *model.UndoEntry) {
		entry.Added, entry.Removed = added, removed
		entry.Partial = movePartial(steps)
		after := slices.Clone(entry.Labels)
		for _, l := range added {
			if !slices.Contains(after, l) {
				after = append(after, l)
			}
		}
		after = slices.DeleteFunc(after, func(l string) bool { return slices.Contains(removed, l) })
		// The write answers carry no labels: read the Issue after the move so a label another actor added since the pre-move read
		// is kept. A read that does not show the move's own result (a rival changed the Lane since the last write) is not the
		// move's outcome, so the derived set stands and undo refuses.
		now, e := c.showIssue(ctx, cmd.ProjectID, cmd.UID)
		if e != nil {
			// No read, so no verified set: the derived one could hold a label a rival changed since the pre-move read and make a
			// legitimate undo refuse. Without a set, undo checks the labels the move itself added and removed.
			entry.Labels = nil
			return
		}
		if now.Issue.UID == entry.UID && now.Issue.ProjectID == cmd.ProjectID &&
			!slices.ContainsFunc(added, func(l string) bool { return !slices.Contains(now.Issue.Labels, l) }) &&
			!slices.ContainsFunc(removed, func(l string) bool { return slices.Contains(now.Issue.Labels, l) }) {
			after = now.Issue.Labels
		}
		entry.Labels = append([]string{}, after...)
	}), daemonError(err)
}

// moveAtomic is a Move as one label request: the Issue ends with every label change or none. What it added and removed is what
// kata's answer records for this request, not a comparison of the labels before the write with the labels after it, which would
// also count a label another actor changed between the read and the write.
func (c *Client) moveAtomic(ctx context.Context, cmd model.MoveIssueCmd, done func(issueWrite, bool, ...func(*model.UndoEntry)) model.WriteRecord) (model.WriteRecord, error) {
	var add []string
	if cmd.Add != "" {
		add = []string{cmd.Add}
	}
	res, change, err := c.updateLabels(ctx, cmd.ProjectID, cmd.UID, cmd.Actor, add, cmd.Remove)
	return done(res, ambiguousWrite(err), func(entry *model.UndoEntry) {
		entry.Added, entry.Removed = change.Added, change.Removed
		entry.Partial = movePartial(atomicSteps(add, change.Added, cmd.Remove, change.Removed))
		entry.Labels = slices.Clone(change.Labels)
	}), daemonError(err)
}

// atomicSteps reads one answered label request as a step per label it asked for: Changed when kata's answer recorded that label's
// change. The request applies fully or not at all, so every label is answered.
func atomicSteps(add, added, remove, removed []string) []moveStep {
	steps := make([]moveStep, 0, len(add)+len(remove))
	for _, l := range add {
		steps = append(steps, moveStep{Answered: true, Changed: slices.Contains(added, l)})
	}
	for _, l := range remove {
		steps = append(steps, moveStep{Answered: true, Changed: slices.Contains(removed, l)})
	}
	return steps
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
