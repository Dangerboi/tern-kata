package data

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// errNoSuchIssue marks a ref that names no Issue: kata's 404 or 400 on the read, an unknown Project, or a bare ref in an unbound
// workspace. Its message is the underlying one.
type errNoSuchIssue struct{ error }

func (e errNoSuchIssue) Unwrap() error { return e.error }

// issueReadError is daemonError, marked errNoSuchIssue when kata says there is no such Issue.
func issueReadError(err error) error {
	switch client.StatusCode(err) {
	case http.StatusNotFound, http.StatusBadRequest:
		return errNoSuchIssue{daemonError(err)}
	}
	return daemonError(err)
}

// ulid is the shape of a kata Issue UID.
var ulid = model.IssueUIDPattern

type issueTarget struct {
	issue   g.ShowIssueOut
	binding model.Project
}

// readIssueTarget reads the Issue ref names, as kata show takes it, and the Project the workspace is bound to.
func (c *Client) readIssueTarget(ctx context.Context, workspace, ref string) (issueTarget, error) {
	given := ref
	ref = strings.TrimSpace(ref)
	projectName, shortID, qualified := strings.Cut(ref, "#")
	if ref == "" || qualified && shortID == "" {
		return issueTarget{}, errNoSuchIssue{fmt.Errorf("%q is not a valid issue ref", given)}
	}
	loaded, err := c.ReadProject(ctx, workspace)
	if err != nil {
		return issueTarget{}, err
	}
	target := issueTarget{binding: loaded.Project}
	if ulid.MatchString(ref) {
		response, err := c.ShowIssueByUIDWithResponse(ctx, &g.ShowIssueByUIDRequestOptions{PathParams: &g.ShowIssueByUIDPath{UID: ref}})
		if err != nil {
			return issueTarget{}, issueReadError(err)
		}
		target.issue = response.JSON200.Issue
		return target, nil
	}
	if !qualified {
		projectName, shortID = "", ref
	}
	projectID := target.binding.ID
	if projectName != "" {
		projects, err := c.projectNames(ctx)
		if err != nil {
			return issueTarget{}, err
		}
		projectID = 0
		for id, name := range projects {
			if name == projectName {
				projectID = id
			}
		}
		if projectID == 0 {
			return issueTarget{}, errNoSuchIssue{fmt.Errorf("kata Project %q not found", projectName)}
		}
	} else if target.binding.UID == "" {
		return issueTarget{}, errNoSuchIssue{fmt.Errorf("This workspace is not bound to a kata Project, so %q does not name an Issue; give <project>#<short id> or the Issue's ULID.", ref)}
	}
	response, err := c.ShowIssueWithResponse(ctx, &g.ShowIssueRequestOptions{PathParams: &g.ShowIssuePath{ProjectID: projectID, Ref: shortID}})
	if err != nil {
		return issueTarget{}, issueReadError(err)
	}
	target.issue = response.JSON200.Issue
	return target, nil
}

func (c *Client) projectNames(ctx context.Context) (map[int64]string, error) {
	response, err := c.ListProjectsWithResponse(ctx, &g.ListProjectsRequestOptions{})
	if err != nil {
		return nil, daemonError(err)
	}
	names := map[int64]string{}
	for _, p := range response.JSON200.Projects {
		names[p.ID] = p.Name
	}
	return names, nil
}

// ReadAgentTarget reads the Issue cmd.Ref names as the Agent card holds it, for the commands that start, stop or tidy an Issue's
// agents from the command line. The Project's name comes from the Project list: kata's Issue read carries no qualified id.
func (c *Client) ReadAgentTarget(ctx context.Context, hostID string, cmd model.LoadAgentTarget) (model.AgentTarget, error) {
	target, err := c.readIssueTarget(ctx, cmd.Workspace, cmd.Ref)
	if _, missing := errors.AsType[errNoSuchIssue](err); missing {
		return model.AgentTarget{Ref: cmd.Ref, HostID: hostID, Err: err, NotFound: true}, nil
	}
	if err != nil {
		return model.AgentTarget{}, err
	}
	names, err := c.projectNames(ctx)
	if err != nil {
		return model.AgentTarget{}, err
	}
	i := target.issue
	name := names[i.ProjectID]
	issue := model.Issue{
		AssignmentExpiresOn: i.AssignmentExpiresOn, Author: i.Author, Body: i.Body, ClosedAt: i.ClosedAt, ClosedReason: i.ClosedReason, CreatedAt: i.CreatedAt,
		DeadlineOnDate: i.DeadlineOnDate, ID: i.ID, Labels: i.Labels, Metadata: i.Metadata, Owner: i.Owner, Priority: i.Priority, ProjectID: i.ProjectID,
		ProjectName: name, ProjectUID: i.ProjectUID, RecurrenceID: i.RecurrenceID, Revision: i.Revision, ScheduledOnDate: i.ScheduledOnDate,
		ShortID: i.ShortID, Status: i.Status, Title: i.Title, UID: i.UID, UpdatedAt: i.UpdatedAt,
	}
	issue.QualifiedID = issue.Qualified()
	return model.AgentTarget{Ref: cmd.Ref, Issue: issue, HostID: hostID}, nil
}
