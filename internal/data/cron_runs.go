package data

import (
	"context"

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
	if cmd.Status != "" {
		query.Status = []g.ListCronRunsQueryStatus{g.ListCronRunsQueryStatus(cmd.Status)}
		if cmd.Status == cronjob.RunSkipped {
			// A succeeded run whose summary leads with gate_closed shows as skipped (cronjob.ShownStatus); the model keeps only those.
			query.Status = append(query.Status, g.ListCronRunsQueryStatus(cronjob.RunSucceeded))
		}
	}
	response, err := c.ListCronRunsWithResponse(ctx, &g.ListCronRunsRequestOptions{PathParams: &g.ListCronRunsPath{ProjectID: cmd.ProjectID}, Query: query})
	if err != nil {
		if projectArchived(err) {
			return model.RunsLoaded{Request: cmd.Request, Before: cmd.Before, ProjectArchived: true}, nil
		}
		return model.RunsLoaded{}, daemonError(err)
	}
	runs := c.translateRuns(ctx, response.JSON200.Runs)
	loaded := model.RunsLoaded{Request: cmd.Request, Runs: runs, Before: cmd.Before, Refresh: cmd.Refresh}
	if response.JSON200.NextBeforeUID != nil {
		loaded.NextBefore = *response.JSON200.NextBeforeUID
	}
	return loaded, nil
}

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
	return model.RunShown{UID: cmd.UID, Run: c.translateRuns(ctx, []g.CronRun{response.JSON200.Run})[0]}, nil
}

const runsPageSize = 100

// translateRuns translates Runs as kata answers them, adding each one's Issue title: a Run carries the names of its job and
// workflow and its Issue's short id, and a short id alone says little about what a Run was for. The titles come through the Pane's
// one title cache and read pool (issueTitles), each Issue read once; an Issue kata no longer answers for stays untitled.
func (c *Client) translateRuns(ctx context.Context, wires []g.CronRun) []model.Run {
	var uids []string
	for _, wire := range wires {
		if uid := cronjobclient.Str(wire.IssueUID); uid != "" {
			uids = append(uids, uid)
		}
	}
	titles := c.issueTitles(ctx, uids, true)
	runs := make([]model.Run, len(wires))
	for i, wire := range wires {
		run := model.Run{Run: cronjobclient.Run(wire)}
		run.JobName, run.WorkflowName = cronjobclient.Str(wire.JobName), cronjobclient.Str(wire.WorkflowName)
		run.IssueShortID, run.IssueTitle = cronjobclient.Str(wire.IssueShortID), titles[run.IssueUID]
		runs[i] = run
	}
	return runs
}
