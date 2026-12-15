package data

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/cronjobclient"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// cronDeliveryFloor is the first kata whose Jobs list sends each Native job's delivery view (`include=delivery`, API 0.119.0) and
// that explains a job's dispatch (API 0.118.0): both ship in kata v0.27.0, and the Pane tells daemons apart by release.
const cronDeliveryFloor = "v0.27.0"

// ListJobs reads the Cron jobs of the Project, the archived ones too when asked, each native one with its parent. Kata answers no
// job of an archived Project, so there the answer is the Project's own state: ProjectArchived and no jobs.
func (c *Client) ListJobs(ctx context.Context, cmd model.LoadJobs) (model.JobsLoaded, error) {
	archived := cmd.Archived
	query := &g.ListCronJobsQuery{IncludeDeleted: &archived}
	if cmd.Activity && c.atLeast(cronDeliveryFloor) {
		include := "delivery"
		query.Include = &include
	}
	response, err := c.ListCronJobsWithResponse(ctx, &g.ListCronJobsRequestOptions{
		PathParams: &g.ListCronJobsPath{ProjectID: cmd.ProjectID},
		Query:      query,
	})
	if err != nil {
		if gone, checkErr := c.projectArchived(ctx, cmd.ProjectID, err); checkErr != nil || gone {
			return model.JobsLoaded{Request: cmd.Request, ProjectArchived: gone}, checkErr
		}
		return model.JobsLoaded{}, daemonError(err)
	}
	parents := newParentReader(c, cmd.ProjectID)
	jobs := make([]model.CronJob, len(response.JSON200.Jobs))
	for i, wire := range response.JSON200.Jobs {
		if jobs[i], err = parents.translate(ctx, wire); err != nil {
			return model.JobsLoaded{}, err
		}
	}
	loaded := model.JobsLoaded{Request: cmd.Request, Jobs: jobs}
	if p := response.JSON200.ProjectPause; p != nil {
		loaded.CronPause = &model.CronPause{Reason: p.Reason, By: derefString(p.PausedBy), At: timeOrZero(p.PausedAt), Invalid: p.Invalid != nil && *p.Invalid}
	}
	if cmd.Activity {
		if loaded.Activity, err = c.jobActivity(ctx, cmd.ProjectID, jobs, parents); err != nil {
			return model.JobsLoaded{}, err
		}
	}
	return loaded, nil
}

const jobActivityPages = 5

// jobActivity is what each job has done lately: for a native job the children its parent holds that carry its uid in their
// cron.occurrence metadata, newest first; for the others the newest Runs of the Project, read page by page until every live
// adapter job has its share or kata has no more.
func (c *Client) jobActivity(ctx context.Context, projectID int64, jobs []model.CronJob, parents *parentReader) (map[string]model.JobActivity, error) {
	activity := map[string]model.JobActivity{}
	waiting := 0
	for _, job := range jobs {
		switch {
		case job.Native():
			if children := parents.children(job.Definition.Issue.ParentUID, job.UID); len(children) > 0 {
				activity[job.UID] = model.JobActivity{Children: children[:min(len(children), model.JobActivityShown)]}
			}
		case !job.Archived():
			waiting++
		}
	}
	if waiting == 0 {
		return activity, nil
	}
	before := ""
	for range jobActivityPages {
		limit := int64(runsPageSize)
		query := &g.ListCronRunsQuery{Limit: &limit}
		if before != "" {
			query.BeforeUID = &before
		}
		response, err := c.ListCronRunsWithResponse(ctx, &g.ListCronRunsRequestOptions{PathParams: &g.ListCronRunsPath{ProjectID: projectID}, Query: query})
		if err != nil {
			return nil, daemonError(err)
		}
		for _, wire := range response.JSON200.Runs {
			if run := (model.Run{Run: cronjobclient.Run(wire)}); run.JobUID != "" && !isNativeJob(jobs, run.JobUID) {
				if held := activity[run.JobUID]; len(held.Runs) < model.JobActivityShown {
					held.Runs = append(held.Runs, run)
					activity[run.JobUID] = held
				}
			}
		}
		if response.JSON200.NextBeforeUID == nil {
			break
		}
		before = *response.JSON200.NextBeforeUID
		if satisfied(jobs, activity) {
			break
		}
	}
	return activity, nil
}

func isNativeJob(jobs []model.CronJob, uid string) bool {
	return slices.ContainsFunc(jobs, func(j model.CronJob) bool { return j.UID == uid && j.Native() })
}

func satisfied(jobs []model.CronJob, activity map[string]model.JobActivity) bool {
	return !slices.ContainsFunc(jobs, func(j model.CronJob) bool {
		return !j.Native() && !j.Archived() && len(activity[j.UID].Runs) < model.JobActivityShown
	})
}

// archivedHintFloor is the first kata that answers an archived Project the caller may read with a hint on its "project not found".
const archivedHintFloor = "v0.24.0"

// restoreCommand is the command kata's hint for an archived Project names. Kata words the rest of the hint freely, so this is all
// that is matched.
const restoreCommand = "kata projects restore"

// projectArchived tells apart the two reasons a Project's cron routes answer "project not found": the Project is archived, or
// it is gone. It reports true only when kata says the Project is archived; any other failure is err as it came. A daemon from
// kata v0.24.0 says so in the error's hint, so nothing is read; a caller kata would not let read the Project gets no hint and
// sees it as gone. An older daemon is asked for its Projects, archived ones included, and the Project's own state decides.
func (c *Client) projectArchived(ctx context.Context, projectID int64, err error) (bool, error) {
	envelope, ok := errors.AsType[g.ErrorEnvelope](err)
	if !ok || envelope.ErrorData.Code != "project_not_found" {
		return false, nil
	}
	if c.atLeast(archivedHintFloor) {
		hint := envelope.ErrorData.Hint
		return hint != nil && strings.Contains(*hint, restoreCommand), nil
	}
	include := "archived"
	response, listErr := c.ListProjectsWithResponse(ctx, &g.ListProjectsRequestOptions{Query: &g.ListProjectsQuery{Include: &include}})
	if listErr != nil {
		return false, daemonError(listErr)
	}
	for _, p := range response.JSON200.Projects {
		if p.ID == projectID && p.DeletedAt != nil {
			return true, nil
		}
	}
	return false, nil
}

type parentReader struct {
	c         *Client
	projectID int64
	read      map[string]readParent
}

func newParentReader(c *Client, projectID int64) *parentReader {
	return &parentReader{c: c, projectID: projectID, read: map[string]readParent{}}
}

func (p *parentReader) children(parentUID, jobUID string) []model.CronChild {
	return p.read[parentUID].children[jobUID]
}

func (p *parentReader) translate(ctx context.Context, wire g.CronJob) (model.CronJob, error) {
	job := model.CronJob{Job: cronjobclient.Job(wire)}
	if !job.Native() {
		return job, nil
	}
	issue, err := p.parent(ctx, job.Definition.Issue.ParentUID)
	if err != nil {
		return model.CronJob{}, err
	}
	job.Parent = &issue.parent
	if progress, ok := cronjob.ReadProgress(issue.metadata[cronjob.ProgressKeyPrefix+job.UID]); ok {
		job.Parent.Progress = &progress
	}
	return job, nil
}

type readParent struct {
	parent   model.CronJobParent
	metadata map[string]any
	children map[string][]model.CronChild
}

func (p *parentReader) parent(ctx context.Context, uid string) (readParent, error) {
	if read, ok := p.read[uid]; ok {
		return read, nil
	}
	deleted := true
	response, err := p.c.ShowIssueWithResponse(ctx, &g.ShowIssueRequestOptions{
		PathParams: &g.ShowIssuePath{ProjectID: p.projectID, Ref: uid},
		Query:      &g.ShowIssueQuery{IncludeDeleted: &deleted},
	})
	var read readParent
	switch {
	case client.StatusCode(err) == http.StatusNotFound:
		// Kata has no such Issue: it was purged, which reads as deleted.
		read = readParent{parent: model.CronJobParent{UID: uid, Deleted: true}}
	case err != nil:
		return readParent{}, daemonError(err)
	default:
		issue := response.JSON200.Issue
		read = readParent{
			parent:   model.CronJobParent{UID: issue.UID, ShortID: issue.ShortID, Title: issue.Title, Status: issue.Status, Deleted: issue.DeletedAt != nil},
			metadata: issue.Metadata,
			children: cronChildren(response.JSON200.Children),
		}
	}
	p.read[uid] = read
	return read, nil
}

func cronChildren(wire []g.IssueOut) map[string][]model.CronChild {
	byJob := map[string][]model.CronChild{}
	for _, child := range wire {
		occurrence := translateOccurrence(child.Metadata)
		if occurrence == nil || child.DeletedAt != nil {
			continue
		}
		byJob[occurrence.JobUID] = append(byJob[occurrence.JobUID], model.CronChild{
			UID: child.UID, ShortID: child.ShortID, Title: child.Title, Status: child.Status, ScheduledAt: occurrence.ScheduledAt, CreatedAt: child.CreatedAt,
		})
	}
	for _, children := range byJob {
		slices.SortStableFunc(children, func(a, b model.CronChild) int { return b.When().Compare(a.When()) })
	}
	return byJob
}
