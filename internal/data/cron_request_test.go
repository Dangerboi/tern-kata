package data

import (
	"context"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

func TestGatewayAsksKataForARunOfAnAdapterJobAndRefusesWhatKataRefuses(t *testing.T) {
	f := newJobsFixture(t)
	def := cronjob.Definition{
		Enabled: true, Overlap: "forbid", Catchup: model.CatchupSkip, TimeoutSeconds: 600,
		Trigger: cronjob.Trigger{Kind: cronjob.TriggerInterval, IntervalSeconds: 3600},
		Action:  cronjob.Action{Kind: cronjob.ActionExecute, Prompt: "look"},
		Issue:   &cronjob.IssuePolicy{Kind: cronjob.IssuePerRun, Title: "Look"},
	}
	created := f.create(t, "Look", def, "", "")
	if created.Err != nil || created.Job == nil {
		t.Fatalf("create %+v", created)
	}
	asked := as[model.JobRunAsked](t, run(t, f.gateway, model.RequestJobRun{Workspace: f.workspace, ProjectID: f.demo.ID, JobUID: created.Job.UID, JobName: "Look", Actor: "tester"}))
	if asked.Err != nil || asked.JobName != "Look" {
		t.Fatalf("answer %+v", asked)
	}
	state := g.ListCronRequestsQueryState("pending")
	listed, err := f.client.ListCronRequestsWithResponse(context.Background(), &g.ListCronRequestsRequestOptions{
		PathParams: &g.ListCronRequestsPath{ProjectID: f.demo.ID}, Query: &g.ListCronRequestsQuery{State: &state}})
	if err != nil {
		t.Fatal(err)
	}
	if reqs := listed.JSON200.Requests; len(reqs) != 1 || reqs[0].Kind != "run" || reqs[0].RequestedBy != "tester" || reqs[0].JobUID == nil || *reqs[0].JobUID != created.Job.UID {
		t.Fatalf("requests %+v, want one pending run request for the job by tester", reqs)
	}

	cancelled := as[model.RunCancelAsked](t, run(t, f.gateway, model.RequestRunCancel{Workspace: f.workspace, ProjectID: f.demo.ID, RunUID: "01M00000000000000000000000", Actor: "tester"}))
	if cancelled.Err == nil {
		t.Fatalf("a cancel request for a run kata does not hold was taken")
	}
}
