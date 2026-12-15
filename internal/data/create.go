package data

import (
	"context"
	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
	"strconv"
)

func (c *Client) CreateIssue(ctx context.Context, cmd model.CreateIssueCmd) (model.IssueCreated, error) {
	body := g.CreateIssueBody{Title: cmd.Title, Body: &cmd.Body, Actor: &cmd.Actor, Labels: cmd.Labels, Priority: cmd.Priority}
	if cmd.Owner != "" {
		body.Owner = &cmd.Owner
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
		return model.IssueCreated{}, daemonError(err)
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

// quickRequest is a copy of cmd for the answer of a create-issue act, which carries the request back to the Pane.
func quickRequest(cmd model.CreateIssueCmd) *model.CreateIssueCmd { return &cmd }

func idempotencyKey(key string) *string {
	if key == "" {
		return nil
	}
	return &key
}
