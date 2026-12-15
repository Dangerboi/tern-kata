package data

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	g "go.kenn.io/kata/pkg/client/generated"
)

func (f *jobsFixture) why(t *testing.T, uid string) model.DispatchLoaded {
	t.Helper()
	return as[model.DispatchLoaded](t, run(t, f.gateway, model.LoadDispatch{Workspace: f.workspace, ProjectID: f.demo.ID, JobUID: uid, Request: 9}))
}

// watchPaths counts the GET requests to the Project's cron routes whose path ends in suffix, and the ones whose query holds include=delivery.
func watchPaths(srv *kataServer, answer func(w http.ResponseWriter, r *http.Request) bool) (dispatches, deliveryLists *atomic.Int32) {
	dispatches, deliveryLists = new(atomic.Int32), new(atomic.Int32)
	hook := func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasSuffix(r.URL.Path, "/dispatch"):
			dispatches.Add(1)
			if answer != nil {
				return answer(w, r)
			}
		case strings.HasSuffix(r.URL.Path, "/cron/jobs") && strings.Contains(r.URL.RawQuery, "include=delivery"):
			deliveryLists.Add(1)
		}
		return false
	}
	srv.intercept.Store(&hook)
	return dispatches, deliveryLists
}

func newJobsFixtureWatched(t *testing.T, version string, answer func(w http.ResponseWriter, r *http.Request) bool) (*jobsFixture, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	kata := startKata(t, version)
	gateway := newGateway(t, newLocator(kata.target()))
	workspace, demo := project(t, gateway, "demo")
	dispatches, lists := watchPaths(kata, answer)
	return &jobsFixture{gateway: gateway, client: kata.target().Client, workspace: workspace, demo: demo}, dispatches, lists
}

func activityList(t *testing.T, f *jobsFixture) model.JobsLoaded {
	t.Helper()
	loaded := as[model.JobsLoaded](t, run(t, f.gateway, model.LoadJobs{Workspace: f.workspace, ProjectID: f.demo.ID, Request: 7, Activity: true}))
	if loaded.Err != nil {
		t.Fatalf("list jobs %+v", loaded)
	}
	return loaded
}

func TestGatewayAKata027DaemonListsNativeDeliveryWithTheJobsPageRead(t *testing.T) {
	f, _, lists := newJobsFixtureWatched(t, "0.27.0", nil)
	parent := createIssue(t, f.gateway, f.workspace, f.demo, "Weekly report")
	f.native(t, "Report", parent)
	f.adapter(t, "Triage")

	jobs := activityList(t, f).Jobs
	native, adapter := jobNamed(t, jobs, "Report"), jobNamed(t, jobs, "Triage")
	d := native.Delivery
	if d == nil || d.State != "active" || d.Authority != "local" || d.Through.IsZero() || d.NextDue.IsZero() {
		t.Fatalf("native delivery %+v, want active, local, with its checkpoint and next due", d)
	}
	if adapter.Delivery != nil {
		t.Errorf("adapter job has delivery %+v", adapter.Delivery)
	}
	if n := lists.Load(); n != 1 {
		t.Errorf("%d delivery list reads, want the one Jobs Page read", n)
	}
	if plain := f.list(t, false).Jobs; jobNamed(t, plain, "Report").Delivery != nil || lists.Load() != 1 {
		t.Error("a read that is not the Jobs Page's asked for delivery")
	}
}

func TestGatewayADaemonBeforeKata027IsNotAskedForDelivery(t *testing.T) {
	f, _, lists := newJobsFixtureWatched(t, "0.26.0", nil)
	parent := createIssue(t, f.gateway, f.workspace, f.demo, "Weekly report")
	f.native(t, "Report", parent)

	if d := jobNamed(t, activityList(t, f).Jobs, "Report").Delivery; d != nil {
		t.Errorf("delivery %+v from a v0.26 daemon", d)
	}
	if n := lists.Load(); n != 0 {
		t.Errorf("%d reads asked for delivery, want none", n)
	}
}

func TestGatewayExplainsWhyADisabledNativeJobDoesNotDispatch(t *testing.T) {
	f, dispatches, _ := newJobsFixtureWatched(t, "0.27.0", nil)
	parent := createIssue(t, f.gateway, f.workspace, f.demo, "Weekly report")
	job := f.native(t, "Report", parent)

	idle := f.why(t, job.UID)
	if idle.Err != nil || idle.JobUID != job.UID || idle.Request != 9 || idle.Dispatch == nil || idle.Dispatch.Reason != "idle" || idle.Dispatch.Detail != "" {
		t.Fatalf("explanation of a job with nothing due %+v", idle)
	}

	def := job.Definition
	disabled := g.CronJobDefinition{
		Version: 1, Kind: "job", Enabled: false, Overlap: "allow", Catchup: "all",
		Trigger: g.Trigger{Kind: "interval", IntervalSeconds: new(int64(3600))},
		Action:  g.Action{Kind: "notify", Recipient: new("current-owner-or-author")},
		Issue:   &g.IssuePolicy{Kind: "per-run", ParentUID: &parent, Title: def.Issue.Title},
	}
	if _, err := f.client.ReplaceCronJobWithResponse(context.Background(), &g.ReplaceCronJobRequestOptions{
		PathParams: &g.ReplaceCronJobPath{ProjectID: f.demo.ID, CronUID: job.UID},
		Body:       &g.PutCronJobBody{Actor: new("tester"), Name: "Report", Definition: disabled, ExpectedEventUID: &job.DefinitionEventUID},
	}); err != nil {
		t.Fatal(err)
	}
	why := f.why(t, job.UID)
	if why.Err != nil || why.Dispatch == nil || why.Dispatch.Reason != "disabled" || why.Dispatch.Detail != "" {
		t.Fatalf("explanation of a disabled job %+v", why)
	}
	if why.Dispatch.Last != nil || why.Dispatch.LastNonIdle != nil || !why.Dispatch.ObservingSince.IsZero() {
		t.Errorf("sweeps %+v recorded by a daemon with no recorder", why.Dispatch)
	}
	if n := dispatches.Load(); n != 2 {
		t.Errorf("%d dispatch requests, want 2", n)
	}
}

func TestGatewayADaemonBeforeKata027IsNotAskedWhy(t *testing.T) {
	f, dispatches, _ := newJobsFixtureWatched(t, "0.26.0", nil)
	parent := createIssue(t, f.gateway, f.workspace, f.demo, "Weekly report")
	job := f.native(t, "Report", parent)

	if why := f.why(t, job.UID); why.Err != nil || why.Dispatch != nil || why.JobUID != job.UID || why.Request != 9 {
		t.Errorf("answer %+v, want nothing for the job and request", why)
	}
	if n := dispatches.Load(); n != 0 {
		t.Errorf("%d dispatch requests, want none", n)
	}
}

func TestGatewayAJobKataDoesNotKnowOrCannotEvaluateShowsNoExplanation(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		answer := func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"x","message":"x"}}`))
			return true
		}
		f, dispatches, _ := newJobsFixtureWatched(t, "0.27.0", answer)
		parent := createIssue(t, f.gateway, f.workspace, f.demo, "Weekly report")
		job := f.native(t, "Report", parent)
		if why := f.why(t, job.UID); why.Err != nil || why.Dispatch != nil || why.JobUID != job.UID {
			t.Errorf("status %d: answer %+v, want no explanation and no error", status, why)
		}
		if n := dispatches.Load(); n != 1 {
			t.Errorf("status %d: %d dispatch requests, want 1", status, n)
		}
	}
}

func TestGatewayExplainsAClosedParentAndShowsItPausedInDelivery(t *testing.T) {
	f, _, _ := newJobsFixtureWatched(t, "0.27.0", nil)
	parent := createIssue(t, f.gateway, f.workspace, f.demo, "Weekly report")
	job := f.native(t, "Report", parent)
	(&childCountFixture{gateway: f.gateway, workspace: f.workspace}).setClosed(t, parent, f.demo, true)

	why := f.why(t, job.UID)
	if why.Dispatch == nil || why.Dispatch.Reason != "parent_closed" {
		t.Fatalf("explanation %+v, want parent_closed", why)
	}
	d := jobNamed(t, activityList(t, f).Jobs, "Report").Delivery
	if d == nil || d.State != "paused" || d.Reason != "parent_not_open" {
		t.Errorf("delivery %+v, want paused for parent_not_open", d)
	}
}
