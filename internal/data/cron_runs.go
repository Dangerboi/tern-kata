package data

import (
	"context"
	"net/http"

	"go.kenn.io/kata/pkg/client"
	g "go.kenn.io/kata/pkg/client/generated"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/cronjobclient"
	"github.com/Dangerboi/tern-kata/internal/model"
)

// ListRuns reads one page of the Project's Runs, newest first, as kata orders them: by when each was first observed. Without a
// job it is every Run of the Project, those of workflows alone included; with one it is that job's. Kata offers no other filter
// and holds at most 100 Runs a page: a full page comes with the cursor of the next older one. Kata answers no Run of an archived
// Project, so there the answer is the Project's own state.
func (c *Client) ListRuns(ctx context.Context, cmd model.LoadRuns) (model.RunsLoaded, error) {
	limit := int64(runsPageSize)
	query := &g.ListCronRunsQuery{Limit: &limit}
	if cmd.JobUID != "" {
		query.JobUID = &cmd.JobUID
	}
	if cmd.Before != "" {
		query.BeforeUID = &cmd.Before
	}
	if cmd.Status != "" && c.atLeast(runStatusFloor) {
		query.Status = []g.ListCronRunsQueryStatus{g.ListCronRunsQueryStatus(cmd.Status)}
		if cmd.Status == cronjob.RunSkipped {
			// A succeeded run whose summary leads with gate_closed shows as skipped (cronjob.ShownStatus); the model keeps only those.
			query.Status = append(query.Status, g.ListCronRunsQueryStatus(cronjob.RunSucceeded))
		}
	}
	response, err := c.ListCronRunsWithResponse(ctx, &g.ListCronRunsRequestOptions{PathParams: &g.ListCronRunsPath{ProjectID: cmd.ProjectID}, Query: query})
	if err != nil {
		if gone, checkErr := c.projectArchived(ctx, cmd.ProjectID, err); checkErr != nil || gone {
			return model.RunsLoaded{Request: cmd.Request, Before: cmd.Before, ProjectArchived: gone}, checkErr
		}
		return model.RunsLoaded{}, daemonError(err)
	}
	wires := response.JSON200.Runs
	var names runNames
	if c.runsCarryNames() {
		names = c.pageIssues(ctx, wires)
	} else if names, err = c.readRunNames(ctx, cmd.ProjectID); err != nil {
		return model.RunsLoaded{}, err
	}
	runs := make([]model.Run, len(wires))
	for i, wire := range wires {
		runs[i] = names.translate(wire)
	}
	loaded := model.RunsLoaded{Request: cmd.Request, Runs: runs, Before: cmd.Before, Refresh: cmd.Refresh}
	if response.JSON200.NextBeforeUID != nil {
		loaded.NextBefore = *response.JSON200.NextBeforeUID
	}
	return loaded, nil
}

// runStatusFloor is the first kata daemon that filters Runs by status and answers the run statistics. Older ones ignore the
// status parameter, so the model keeps the matching Runs of the page it reads.
const runStatusFloor = "v0.25.0"

// ReadRunStats reads the Project's run statistics over kata's default window of 30 days, narrowed to one job's when the ask names
// one.
func (c *Client) ReadRunStats(ctx context.Context, cmd model.LoadRunStats) (model.RunStatsLoaded, error) {
	query := &g.GetCronRunStatsQuery{}
	if cmd.JobUID != "" {
		query.JobUID = &cmd.JobUID
	}
	response, err := c.GetCronRunStatsWithResponse(ctx, &g.GetCronRunStatsRequestOptions{PathParams: &g.GetCronRunStatsPath{ProjectID: cmd.ProjectID}, Query: query})
	if err != nil {
		return model.RunStatsLoaded{}, daemonError(err)
	}
	stats := response.JSON200
	return model.RunStatsLoaded{Request: cmd.Request, SuccessRate: stats.SuccessRate, ConsecutiveFailures: stats.ConsecutiveFailures}, nil
}

func (c *Client) ShowRun(ctx context.Context, cmd model.ShowRun) (model.RunShown, error) {
	response, err := c.ShowCronRunWithResponse(ctx, &g.ShowCronRunRequestOptions{PathParams: &g.ShowCronRunPath{ProjectID: cmd.ProjectID, RunUID: cmd.UID}})
	if err != nil {
		return model.RunShown{}, daemonError(err)
	}
	wire := response.JSON200.Run
	names, err := c.oneRunNames(ctx, cmd.ProjectID, wire)
	if err != nil {
		return model.RunShown{}, err
	}
	return model.RunShown{UID: cmd.UID, Run: names.translate(wire)}, nil
}

// oneRunNames resolves the names of one Run read on its own, as the page reads do for a list.
func (c *Client) oneRunNames(ctx context.Context, projectID int64, wire g.CronRun) (runNames, error) {
	if c.runsCarryNames() {
		return c.pageIssues(ctx, []g.CronRun{wire}), nil
	}
	return c.readOneRunNames(ctx, projectID, wire)
}

// runNamesFloor is the first kata daemon whose Runs carry the name of their job and workflow and the short id of their Issue,
// including the Runs of deleted jobs.
const runNamesFloor = "v0.24.0"

// runsCarryNames reports whether the daemon answers Runs with their names, by the version it answered its ping with.
func (c *Client) runsCarryNames() bool {
	return c.atLeast(runNamesFloor)
}

// pageIssues reads the Issues the given Runs name, once each, for their titles: the Run carries the short id but not the title,
// and a short id alone says little about what a Run was for. The titles come through the Pane's one title cache and read pool
// (issueTitles); an Issue kata no longer answers for stays untitled.
func (c *Client) pageIssues(ctx context.Context, wires []g.CronRun) runNames {
	names := newRunNames()
	names.carried = true
	var uids []string
	for _, wire := range wires {
		if uid := cronjobclient.Str(wire.IssueUID); uid != "" {
			uids = append(uids, uid)
		}
	}
	for uid, title := range c.issueTitles(ctx, uids, true) {
		names.issues[uid] = model.Run{IssueTitle: title}
	}
	return names
}

// readOneRunNames reads only the names one Run holds: its Issue (deleted or not), its job and its workflow, one request each.
// What kata no longer answers for stays unnamed.
func (c *Client) readOneRunNames(ctx context.Context, projectID int64, wire g.CronRun) (runNames, error) {
	names := newRunNames()
	run := cronjobclient.Run(wire)
	if run.JobUID != "" {
		response, err := c.ShowCronJobWithResponse(ctx, &g.ShowCronJobRequestOptions{PathParams: &g.ShowCronJobPath{ProjectID: projectID, CronUID: run.JobUID}})
		switch {
		case client.StatusCode(err) == http.StatusNotFound:
		case err != nil:
			return names, daemonError(err)
		default:
			names.jobs[run.JobUID] = response.JSON200.Job.Name
		}
	}
	if run.WorkflowUID != "" {
		response, err := c.ShowCronWorkflowWithResponse(ctx, &g.ShowCronWorkflowRequestOptions{PathParams: &g.ShowCronWorkflowPath{ProjectID: projectID, CronUID: run.WorkflowUID}})
		switch {
		case client.StatusCode(err) == http.StatusNotFound:
		case err != nil:
			return names, daemonError(err)
		default:
			names.workflows[run.WorkflowUID] = response.JSON200.Workflow.Name
		}
	}
	if run.IssueUID != "" {
		deleted := true
		response, err := c.ShowIssueWithResponse(ctx, &g.ShowIssueRequestOptions{
			PathParams: &g.ShowIssuePath{ProjectID: projectID, Ref: run.IssueUID},
			Query:      &g.ShowIssueQuery{IncludeDeleted: &deleted},
		})
		switch {
		case client.StatusCode(err) == http.StatusNotFound:
		case err != nil:
			return names, daemonError(err)
		default:
			names.issues[run.IssueUID] = model.Run{IssueShortID: response.JSON200.Issue.ShortID, IssueTitle: response.JSON200.Issue.Title}
		}
	}
	return names, nil
}

const runsPageSize = 100

// runNames resolves the uids a Run holds to the names a row shows: the job's, the workflow's and the Issue's short id and title.
// ListRuns reads each kind once for the Project, however many Runs there are. What kata does not list stays unnamed: a deleted Issue then
// shows by its uid.
type runNames struct {
	jobs      map[string]string
	workflows map[string]string
	issues    map[string]model.Run
	// carried marks names read for a daemon whose Runs carry their own job, workflow and short id; translate then takes those
	// from the Run and uses issues only for the title.
	carried bool
}

func newRunNames() runNames {
	return runNames{jobs: map[string]string{}, workflows: map[string]string{}, issues: map[string]model.Run{}}
}

func (c *Client) readRunNames(ctx context.Context, projectID int64) (runNames, error) {
	names := newRunNames()
	archived := true
	jobs, err := c.ListCronJobsWithResponse(ctx, &g.ListCronJobsRequestOptions{PathParams: &g.ListCronJobsPath{ProjectID: projectID}, Query: &g.ListCronJobsQuery{IncludeDeleted: &archived}})
	if err != nil {
		return names, daemonError(err)
	}
	for _, job := range jobs.JSON200.Jobs {
		names.jobs[job.UID] = job.Name
	}
	workflows, err := c.ListCronWorkflowsWithResponse(ctx, &g.ListCronWorkflowsRequestOptions{PathParams: &g.ListCronWorkflowsPath{ProjectID: projectID}, Query: &g.ListCronWorkflowsQuery{IncludeDeleted: &archived}})
	if err != nil {
		return names, daemonError(err)
	}
	for _, workflow := range workflows.JSON200.Workflows {
		names.workflows[workflow.UID] = workflow.Name
	}
	issues, err := c.ListIssuesWithResponse(ctx, &g.ListIssuesRequestOptions{PathParams: &g.ListIssuesPath{ProjectID: projectID}})
	if err != nil {
		return names, daemonError(err)
	}
	for _, issue := range issues.JSON200.Issues {
		names.issues[issue.UID] = model.Run{IssueShortID: issue.ShortID, IssueTitle: issue.Title}
	}
	return names, nil
}

func (n runNames) translate(wire g.CronRun) model.Run {
	run := model.Run{Run: cronjobclient.Run(wire)}
	run.JobName, run.WorkflowName = n.jobs[run.JobUID], n.workflows[run.WorkflowUID]
	issue := n.issues[run.IssueUID]
	run.IssueShortID, run.IssueTitle = issue.IssueShortID, issue.IssueTitle
	if n.carried {
		run.JobName, run.WorkflowName = cronjobclient.Str(wire.JobName), cronjobclient.Str(wire.WorkflowName)
		run.IssueShortID = cronjobclient.Str(wire.IssueShortID)
	}
	return run
}
