package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// ListAttention reads every open Issue of the daemon, in every Project, that holds a request for cmd.Address, as kata's own TUI
// does: one read of all Projects with the address's slot key as a presence filter and no limit. The slot is read with the model's
// reader; one that does not read is counted, not listed. The requests come newest Issue update first.
func (c *Client) ListAttention(ctx context.Context, cmd model.LoadAttention) (model.AttentionLoaded, error) {
	key := model.NotificationKey(cmd.Address)
	open, unlimited := g.ListAllIssuesQueryStatusOpen, int64(0)
	listed, err := c.ListAllIssuesWithResponse(ctx, &g.ListAllIssuesRequestOptions{
		Query: &g.ListAllIssuesQuery{Status: &open, Limit: &unlimited, Meta: []string{key}},
	})
	if err != nil {
		return model.AttentionLoaded{}, daemonError(err)
	}
	// The slot is read from the body as sent, so its raw value is what kata holds, not a re-encoding of a decoded one.
	var body struct {
		Issues []struct {
			UID         string                     `json:"uid"`
			ShortID     string                     `json:"short_id"`
			Title       string                     `json:"title"`
			Status      string                     `json:"status"`
			ProjectID   int64                      `json:"project_id"`
			ProjectName string                     `json:"project_name"`
			UpdatedAt   time.Time                  `json:"updated_at"`
			Metadata    map[string]json.RawMessage `json:"metadata"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(listed.Body, &body); err != nil {
		return model.AttentionLoaded{}, err
	}
	out := model.AttentionLoaded{Request: cmd.Request, Requests: make([]model.AttentionRequest, 0, len(body.Issues))}
	for _, issue := range body.Issues {
		raw, held := issue.Metadata[key]
		if !held || issue.Status != "open" {
			continue
		}
		slot, err := model.ReadNotificationSlot(key, string(raw))
		if err != nil {
			out.Skipped++
			continue
		}
		out.Requests = append(out.Requests, model.AttentionRequest{
			IssueUID: issue.UID, ProjectID: issue.ProjectID, ProjectName: issue.ProjectName, ShortID: issue.ShortID,
			Title: issue.Title, Updated: issue.UpdatedAt, Slot: slot,
		})
	}
	model.OrderAttention(out.Requests)
	return out, nil
}

// ClearAttention clears the request at cmd.Key through the guarded metadata patch the Dates card uses, guarded on the value the
// Page showed, as the Pane's actor. A slot that no longer holds that value is left alone and reported as changed.
func (c *Client) ClearAttention(ctx context.Context, cmd model.ClearAttention) (model.AttentionCleared, error) {
	changed, err := c.clearSlot(ctx, cmd.ProjectID, cmd.UID, cmd.Actor, cmd.Key, cmd.Seen)
	return model.AttentionCleared{UID: cmd.UID, Changed: changed}, err
}

// RaiseAgentAttention sends the request for cmd.Address on an Issue through kata's notify route, naming cmd.Actor as the sender and
// the waiting agent as teammate when it has a name. The route writes the slot without a guard: it replaces an earlier request, which
// is how a newly waiting agent's message lands. It does not keep the actor sent as the slot's `from`: kata writes the credential's
// account, or a federated spoke's bound actor, so it returns the `from` the slot holds in the answer ("" when the answer carries no
// readable slot), which is who the request reads as written by. An Issue that is closed, which kata refuses (it gives code
// "validation" and the message "cannot notify on a closed issue", no code of its own), has nothing to raise: no error, no `from`.
func (c *Client) RaiseAgentAttention(ctx context.Context, cmd model.RaiseAgentAttention) (from string, err error) {
	body := &g.NotifyIssueBody{Actor: &cmd.Actor, To: &cmd.Address, Message: cmd.Message}
	if cmd.Teammate != "" {
		body.Teammate = &cmd.Teammate
	}
	notified, err := c.NotifyIssueWithResponse(ctx, &g.NotifyIssueRequestOptions{
		PathParams: &g.NotifyIssuePath{ProjectID: fmt.Sprint(cmd.ProjectID), Ref: cmd.UID}, Body: body,
	})
	if err != nil {
		if envelope, ok := errors.AsType[g.ErrorEnvelope](err); ok && envelope.ErrorData.Code == "validation" && strings.Contains(envelope.ErrorData.Message, "closed issue") {
			return "", nil
		}
		return "", daemonError(err)
	}
	if slot, ok := notified.JSON200.Issue.Metadata[model.NotificationKey(cmd.Address)].(map[string]any); ok {
		from, _ = slot["from"].(string)
	}
	return from, nil
}

// HandOffAgent writes what an agent that stops without closing its Issue writes: work.attention = needs-human and work.attention_msg
// = the reason in one metadata patch, then, when asked, the label ready-for-agent removed and ready-for-human added, as the Pane's
// actor. It stops at the first write that fails; a v0.24+ daemon takes the label swap as one request.
func (c *Client) HandOffAgent(ctx context.Context, cmd model.HandOffAgent) error {
	options, _ := metadataPatch(cmd.ProjectID, cmd.UID, cmd.Actor, map[string]any{
		model.WorkAttentionKey: model.WorkAttentionNeedsHuman, model.WorkAttentionMsgKey: cmd.Message,
	})
	_, err := c.PatchIssueMetadataWithResponse(ctx, options)
	if err != nil {
		return daemonError(err)
	}
	if !cmd.SwapLabels {
		return nil
	}
	_, err = c.writeLabelSteps(ctx, model.WriteField{ProjectID: cmd.ProjectID, UID: cmd.UID, Actor: cmd.Actor}, []labelStep{
		{model.RemoveLabelAction, "ready-for-agent"}, {model.AddLabelAction, "ready-for-human"}})
	return daemonError(err)
}

// ClearAgentAttention removes the request for cmd.Address on an Issue as `kata notify --clear` does, but only while it still
// reads as cmd.From wrote it (whatever its teammate) with one of cmd.Messages, and guarded on the value read, so a request someone
// else wrote since survives. A slot that is gone, someone else's, or rewritten between the read and the write counts as cleared.
func (c *Client) ClearAgentAttention(ctx context.Context, cmd model.ClearAgentAttention) error {
	key := model.NotificationKey(cmd.Address)
	// A slot that does not read as a request, or reads as someone else's, is not this Pane's to clear.
	return c.clearSlotIf(ctx, cmd.ProjectID, cmd.UID, cmd.Actor, key, func(raw string) bool {
		slot, err := model.ReadNotificationSlot(key, raw)
		return err == nil && slot.From == cmd.From && slices.Contains(cmd.Messages, slot.Message)
	})
}

// SendAgentMessage writes a message to an agent's Agent address on an Issue as `kata notify` does, as cmd.Actor (the Pane's actor,
// or an agent's) with cmd.Teammate on the slot when set, guarded on the address holding nothing or, when the person agreed to
// replace it, the value they saw. A guard that fails reads the slot again: a value there is held and nothing is written; a slot gone
// since is written as an empty one.
func (c *Client) SendAgentMessage(ctx context.Context, cmd model.SendAgentMessage) (model.AgentMessageSent, error) {
	key := model.NotificationKey(cmd.Address)
	value := notifyValue(cmd.Actor, cmd.Message, cmd.Re, cmd.Teammate)
	sent := model.AgentMessageSent{UID: cmd.UID, Address: cmd.Address}
	if cmd.Replacing == "" && c.atLeast(notifyHoldFloor) {
		got, err := c.sendKeepingHeld(ctx, cmd, key, sent)
		if !errors.Is(err, errNotifyRefused) {
			return got, err
		}
		// kata's notify route refuses a closed Issue, which the guarded write below does not: it sends the message all the same.
	}
	var expect *string
	if cmd.Replacing != "" {
		expect = &cmd.Replacing
	}
	for range guardedAttempts {
		_, err := c.patchMetadataKey(ctx, cmd.ProjectID, cmd.UID, cmd.Actor, key, value, expect)
		if daemonCode(err) != "metadata_guard_failed" {
			return sent, daemonError(err)
		}
		raw, held, err := c.readSlot(ctx, cmd.ProjectID, cmd.UID, key)
		if err != nil {
			return sent, err
		}
		if held && (expect == nil || raw != *expect) {
			return heldMessage(sent, key, raw), nil
		}
		expect = nil
		if held {
			expect = &raw
		}
	}
	return sent, errors.New("what kata holds for the agent kept changing; send the message again")
}

// notifyHoldFloor is the first kata whose notify route takes replace:false and refuses to replace a request the recipient holds.
const notifyHoldFloor = "v0.25.0"

// errNotifyRefused is a 400 validation refusal of the notify route (a closed Issue, a message over 1024 bytes, a teammate name or a
// field the daemon does not know), which the guarded metadata write does not make: it delivers a longer message whole.
var errNotifyRefused = errors.New("kata's notify route refused the message")

// heldMessage fills sent with the request an address already holds: the raw slot a later replacing send guards on, and its first
// line and sender, with control characters made spaces: both are shown to people, and text another actor wrote must not steer a terminal.
func heldMessage(sent model.AgentMessageSent, key, raw string) model.AgentMessageSent {
	sent.Held = raw
	if slot, err := model.ReadNotificationSlot(key, raw); err == nil {
		first, _, _ := strings.Cut(strings.TrimSpace(slot.Message), "\n")
		sent.Unread, sent.UnreadFrom = model.PlainText(first), model.PlainText(slot.From)
	}
	return sent
}

// sendKeepingHeld sends the message through kata's notify route with replace:false, so kata keeps a request the address holds
// (409 notification_held). The held request is then read for the answer. A request gone by the time it is read is sent for once
// more; held again, the second read's request is reported.
func (c *Client) sendKeepingHeld(ctx context.Context, cmd model.SendAgentMessage, key string, sent model.AgentMessageSent) (model.AgentMessageSent, error) {
	replace := false
	body := g.NotifyIssueBody{Actor: &cmd.Actor, To: &cmd.Address, Message: cmd.Message, Replace: &replace}
	if cmd.Re != "" {
		body.Re = &cmd.Re
	}
	if cmd.Teammate != "" {
		body.Teammate = &cmd.Teammate
	}
	for attempt := 0; ; attempt++ {
		_, err := c.NotifyIssueWithResponse(ctx, &g.NotifyIssueRequestOptions{
			PathParams: &g.NotifyIssuePath{ProjectID: strconv.FormatInt(cmd.ProjectID, 10), Ref: cmd.UID},
			Body:       &body,
		})
		if envelope, ok := errors.AsType[g.ErrorEnvelope](err); ok && envelope.ErrorData.Code == "validation" {
			return sent, errNotifyRefused
		}
		if daemonCode(err) != "notification_held" {
			return sent, daemonError(err)
		}
		raw, held, err := c.readSlot(ctx, cmd.ProjectID, cmd.UID, key)
		if err != nil {
			return sent, err
		}
		if held {
			return heldMessage(sent, key, raw), nil
		}
		if attempt > 0 {
			return sent, errors.New("what kata holds for the agent kept changing; send the message again")
		}
	}
}

// ClearAgentAddress removes whatever is left at an exited agent's Agent address on an Issue, whoever wrote it: nobody reads that
// address again. The clear is guarded on the value read, so a write that lands in between stays.
func (c *Client) ClearAgentAddress(ctx context.Context, cmd model.ClearAgentAddress) error {
	return c.clearSlotIf(ctx, cmd.ProjectID, cmd.UID, cmd.Actor, model.NotificationKey(cmd.Address), func(string) bool { return true })
}

// A slot that is gone, or rewritten between the read and the write, counts as cleared.
func (c *Client) clearSlotIf(ctx context.Context, projectID int64, uid, actor, key string, mine func(raw string) bool) error {
	raw, held, err := c.readSlot(ctx, projectID, uid, key)
	if err != nil || !held || !mine(raw) {
		return err
	}
	_, err = c.clearSlot(ctx, projectID, uid, actor, key, raw)
	return err
}

func (c *Client) readSlot(ctx context.Context, projectID int64, uid, key string) (raw string, held bool, err error) {
	metadata, _, err := c.readMetadata(ctx, projectID, uid)
	value, held := metadata[key]
	return string(value), held, err
}

// clearSlot removes the slot under key while it still holds seen. A slot rewritten since is left alone and reported as changed.
func (c *Client) clearSlot(ctx context.Context, projectID int64, uid, actor, key, seen string) (changed bool, err error) {
	if _, err := c.patchMetadataKey(ctx, projectID, uid, actor, key, nil, &seen); err != nil {
		if daemonCode(err) == "metadata_guard_failed" {
			return true, nil
		}
		return false, daemonError(err)
	}
	return false, nil
}

func notifyValue(from, message, re, teammate string) map[string]any {
	value := map[string]any{"from": from, "message": message}
	if re != "" {
		value["re"] = re
	}
	if teammate != "" {
		value["teammate"] = teammate
	}
	return value
}

func (c *Client) ReadSweepComments(ctx context.Context, cmd model.ReadSweepComments) (model.SweepCommentsRead, error) {
	shown, err := c.showIssue(ctx, cmd.ProjectID, cmd.UID)
	if err != nil {
		return model.SweepCommentsRead{}, daemonError(err)
	}
	read := model.SweepCommentsRead{UID: cmd.UID, Address: cmd.Address}
	for _, comment := range shown.Comments {
		if comment.Teammate != nil && *comment.Teammate == cmd.Teammate && !comment.CreatedAt.Before(cmd.Since) {
			read.Commented = true
		}
	}
	return read, nil
}

func (c *Client) ReadAgentIssue(ctx context.Context, cmd model.ReadAgentIssue) (model.AgentIssueRead, error) {
	shown, err := c.showIssue(ctx, cmd.ProjectID, cmd.UID)
	if err != nil {
		return model.AgentIssueRead{}, daemonError(err)
	}
	return model.AgentIssueRead{UID: cmd.UID, Status: shown.Issue.Status}, nil
}
