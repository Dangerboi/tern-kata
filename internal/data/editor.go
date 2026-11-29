package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Dangerboi/tern-kata/internal/model"
	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"
)

// contentRevisionFloor is the first kata daemon that refuses an edit made against an old title or body (API 0.53.0); older
// daemons reject the field, so they keep the check-then-write.
const contentRevisionFloor = "v0.24.0"

// contentGuard is the revision an edit of the title or body names, or nil for a daemon that does not take one.
func (c *Client) contentGuard(revision int64) *int64 {
	if !c.atLeast(contentRevisionFloor) {
		return nil
	}
	return &revision
}

// revisionConflict reports kata's refusal of an edit made against a title or body that has since changed.
func revisionConflict(err error) bool {
	return client.StatusCode(err) == http.StatusPreconditionFailed && daemonCode(err) == "revision_conflict"
}

// contentRetries is how many times an edit refused for a moved content revision is read and written again while only the other
// part of the content (the title) moved.
const contentRetries = 3

// errIssueKeptChanging is the end of the retries when only the title kept moving: nothing was written, and the body is still what
// the caller read, so it is not a body conflict.
var errIssueKeptChanging = errors.New("the Issue kept changing while its text was being written; nothing was saved, try again")

// editWhileBodyIs runs edit at the content revision the caller read. kata's content revision moves on a title edit as well as a
// body edit, so a refusal is read again: while the body is still body, edit runs once more at the new revision, up to
// contentRetries times. A body that changed ends as the revision conflict; a title that kept changing through every attempt ends
// as errIssueKeptChanging. A failed re-read is a localFailure: the refused write stored nothing.
func (c *Client) editWhileBodyIs(ctx context.Context, projectID int64, uid, body string, revision int64, edit func(revision int64) (*g.EditIssueResp, error)) (*g.EditIssueResp, error) {
	r, err := edit(revision)
	for retry := 0; revisionConflict(err); retry++ {
		now, readErr := c.showIssue(ctx, projectID, uid)
		if readErr != nil {
			return nil, localFailure{readErr}
		}
		if now.Issue.Body != body {
			break
		}
		if retry == contentRetries {
			return nil, localFailure{errIssueKeptChanging}
		}
		r, err = edit(now.Issue.ContentRevision)
	}
	return r, err
}

// SaveDraft is a Guarded write: it conflicts only when the Issue's text differs from the text the
// Draft started against, and then reports a DraftConflict, not an error. A revision that moved for
// any other reason (owner, status, claim, expiry) does not matter.
func (c *Client) SaveDraft(ctx context.Context, cmd model.SaveDraft) (model.Msg, error) {
	current, err := c.showIssue(ctx, cmd.ProjectID, cmd.UID)
	if err != nil {
		return nil, daemonError(err)
	}
	// shortcut: on kata v0.21 to v0.23 this is check-then-write, so a body edit landing between this check and the write is
	// overwritten (their edit-issue takes no content revision); v0.24 and later refuse the write instead (see editWhileBodyIs).
	if current.Issue.Body != cmd.BaseText {
		return c.draftConflict(ctx, cmd.UID)
	}
	actor := cmd.Actor
	var done func(issueWrite, bool, ...func(*model.UndoEntry)) model.WriteRecord
	if !cmd.Comment {
		done = c.recorder(ctx, model.UndoBody, cmd.ProjectID, cmd.UID, cmd.Actor)
	}
	var werr error
	var record model.WriteRecord
	if cmd.Comment {
		body := &g.CreateCommentBody{Body: cmd.Text, Actor: &actor}
		if cmd.ReplyTo != "" {
			kind := g.CommentRequestBodyKind(cmd.ReplyKind)
			body.ReplyTo, body.Kind = &cmd.ReplyTo, &kind
			if cmd.Force {
				body.Force = &cmd.Force
			}
		}
		_, werr = c.CreateCommentWithResponse(ctx, &g.CreateCommentRequestOptions{PathParams: &g.CreateCommentPath{ProjectID: fmt.Sprint(cmd.ProjectID), Ref: cmd.UID}, Body: body, Header: &g.CreateCommentHeaders{IdempotencyKey: idempotencyKey(cmd.Key)}})
	} else {
		edit := func(revision int64) (*g.EditIssueResp, error) {
			return c.EditIssueWithResponse(ctx, &g.EditIssueRequestOptions{PathParams: &g.EditIssuePath{ProjectID: fmt.Sprint(cmd.ProjectID), Ref: cmd.UID}, Body: &g.EditIssueBody{Body: &cmd.Text, Actor: &actor, ExpectedContentRevision: c.contentGuard(revision)}})
		}
		var edited *g.EditIssueResp
		edited, werr = c.editWhileBodyIs(ctx, cmd.ProjectID, cmd.UID, cmd.BaseText, current.Issue.ContentRevision, edit)
		if revisionConflict(werr) {
			return c.draftConflict(ctx, cmd.UID)
		}
		var res issueWrite
		if werr == nil {
			res = written(edited.JSON200.Changed, edited.JSON200.Issue, nil)
		}
		// On a daemon that guards the content revision the write replaced the text the Draft started against, whatever a read
		// between that check and the write saw, so an undo restores that text. Older daemons check and then write: a rival's text
		// landing between the two is not what the undo may restore, so the entry keeps what the write read.
		record = done(res, ambiguousWrite(werr), func(entry *model.UndoEntry) {
			if c.atLeast(contentRevisionFloor) {
				entry.Before.Body = cmd.BaseText
			}
		})
	}
	if cmd.ReplyTo != "" && daemonCode(werr) == "duplicate_reply" {
		// kata's hint names the CLI's --force; the card offers Send anyway instead.
		envelope, _ := errors.AsType[g.ErrorEnvelope](werr)
		envelope.ErrorData.Hint = nil
		return model.DraftFailed{UID: cmd.UID, Err: model.DuplicateReply{Message: daemonError(envelope).Error()}}, nil
	}
	if werr != nil {
		if record.Unknown {
			return model.DraftFailed{UID: cmd.UID, Err: daemonError(werr), Record: record}, nil
		}
		return nil, daemonError(werr)
	}
	return model.DraftSaved{UID: cmd.UID, Record: record}, nil
}

func (c *Client) draftConflict(ctx context.Context, uid string) (model.Msg, error) {
	detail, err := c.ReadDetail(ctx, uid)
	if err != nil {
		return nil, err
	}
	if detail.Selected.Issue == nil {
		return nil, fmt.Errorf("kata returned no current Issue for conflict")
	}
	return model.DraftConflict{UID: uid, Issue: *detail.Selected.Issue}, nil
}
