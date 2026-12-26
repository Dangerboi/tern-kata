package data

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
	"strconv"
)

func (c *Client) CreateIssue(ctx context.Context, cmd model.CreateIssueCmd) (model.IssueCreated, error) {
	body := g.CreateIssueBody{Title: cmd.Title, Body: &cmd.Body, Actor: &cmd.Actor, Labels: cmd.Labels, Priority: cmd.Priority}
	if cmd.Owner != "" {
		body.Owner = &cmd.Owner
	}
	if cmd.Force {
		body.ForceNew = &cmd.Force
	}
	if cmd.ParentUID != "" {
		body.Links = []g.CreateInitialLinkBody{{Type: "parent", ToRef: cmd.ParentUID}}
	}
	if cmd.ScheduledOn != "" || cmd.DeadlineOn != "" {
		body.Metadata = map[string]any{}
		if cmd.ScheduledOn != "" {
			body.Metadata[model.ScheduledKey] = cmd.ScheduledOn
		}
		if cmd.DeadlineOn != "" {
			body.Metadata[model.DeadlineKey] = cmd.DeadlineOn
		}
	}
	response, err := c.CreateIssueWithResponse(ctx, &g.CreateIssueRequestOptions{PathParams: &g.CreateIssuePath{ProjectID: strconv.FormatInt(cmd.ProjectID, 10)}, Body: &body, Header: &g.CreateIssueHeaders{IdempotencyKey: idempotencyKey(cmd.Key)}})
	if err != nil {
		return model.IssueCreated{}, createError(err)
	}
	created := model.IssueCreated{UID: response.JSON200.Issue.UID, ShortID: response.JSON200.Issue.ShortID}
	if cmd.Quick {
		created.Quick = quickRequest(cmd)
		if cmd.Claim {
			// A plain claim, no TTL. The Issue exists whatever the claim says, so its failure travels beside the Issue.
			_, claimErr := c.ClaimIssueWithResponse(ctx, &g.ClaimIssueRequestOptions{PathParams: &g.ClaimIssuePath{ProjectID: cmd.ProjectID, Ref: created.UID}, Body: &g.ClaimIssueBody{Actor: &cmd.Actor}})
			created.ClaimErr = daemonError(claimErr)
		}
	}
	return created, nil
}

// createError is daemonError, except that a refusal of the title as a duplicate comes typed, with the Issues kata matched and
// without its hint, which names a CLI flag.
func createError(err error) error {
	envelope, ok := errors.AsType[g.ErrorEnvelope](err)
	if !ok || envelope.ErrorData.Code != "duplicate_candidates" {
		return daemonError(err)
	}
	refusal := model.DuplicateIssue{Message: envelope.ErrorData.Message}
	var matched []model.MatchedIssue
	// A daemon that sends candidates of another shape still has its message shown.
	if raw, marshalErr := json.Marshal(envelope.ErrorData.Data["candidates"]); marshalErr == nil && json.Unmarshal(raw, &matched) == nil {
		for _, issue := range matched {
			if issue.ShortID != "" {
				refusal.Issues = append(refusal.Issues, issue)
			}
		}
	}
	return refusal
}

// quickRequest is a copy of cmd for the answer of a create-issue act, which carries the request back to the Pane.
func quickRequest(cmd model.CreateIssueCmd) *model.CreateIssueCmd { return &cmd }

func idempotencyKey(key string) *string {
	if key == "" {
		return nil
	}
	return &key
}
