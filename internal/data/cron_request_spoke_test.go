package data

import (
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worker"
)

// A federation spoke refuses run and cancel requests as its hub's, so the Gateway asks this machine's worker; the hub's daemon takes
// them, and there the worker is not asked.
func TestOnAFederationSpokeRunNowAndCancelGoToThisMachinesWorker(t *testing.T) {
	rig := startEnrollRig(t)
	_, acme := project(t, rig.hubGateway(t), "acme")
	if enrolled := rig.enroll(t, replicaDraft(acme)); enrolled.Err != nil {
		t.Fatal(enrolled.Err)
	}
	spokes := rig.spokeProjects(t)
	if len(spokes) != 1 {
		t.Fatalf("spokes %+v, want the replica", spokes)
	}
	const job, runUID = "01M00000000000000000000001", "01M00000000000000000000002"
	ask := func(g *Gateway, project int64) (model.JobRunAsked, model.RunCancelAsked) {
		return as[model.JobRunAsked](t, run(t, g, model.RequestJobRun{Workspace: t.TempDir(), ProjectID: project, JobUID: job, JobName: "Look", Actor: "tester"})),
			as[model.RunCancelAsked](t, run(t, g, model.RequestRunCancel{Workspace: t.TempDir(), ProjectID: project, RunUID: runUID, Actor: "tester"}))
	}
	dirs, seen := fakeWorker(t, map[string]worker.Response{
		"run":     {OK: true, Run: &worker.RunAccepted{RunUID: "R9", JobUID: job}},
		"abandon": {OK: true, Transition: &worker.RunTransition{RunUID: runUID, State: "cancelling"}},
	})
	at := func(g *Gateway, dirs worker.Dirs) *Gateway {
		g.workerDirs = func() (worker.Dirs, error) { return dirs, nil }
		return g
	}

	asked, cancelled := ask(at(rig.spokeGateway(t), dirs), spokes[0].ProjectID)
	if asked.Err != nil || asked.JobName != "Look" || asked.RunUID != "R9" {
		t.Errorf("run now on the spoke: %+v, want the worker's run R9", asked)
	}
	if cancelled.Err != nil || cancelled.State != "cancelling" {
		t.Errorf("cancel on the spoke: %+v, want the worker's cancelling", cancelled)
	}
	if len(*seen) != 2 || (*seen)[0].Job != job || !(*seen)[0].ForKata || (*seen)[1].Run != runUID || !(*seen)[1].ForKata || (*seen)[1].Actor != "tester" {
		t.Errorf("the worker saw %+v, want the job and the run, asked in place of kata, the cancel as tester", *seen)
	}

	asked, cancelled = ask(at(rig.hubGateway(t), dirs), acme.ID)
	if asked.Err == nil || cancelled.Err == nil || len(*seen) != 2 {
		t.Errorf("the hub's own refusal (no such job or run) went to the worker: %+v %+v, %d asks", asked, cancelled, len(*seen))
	}

	asked, cancelled = ask(at(rig.spokeGateway(t), worker.Dirs{Config: "/nonexistent", State: "/nonexistent"}), spokes[0].ProjectID)
	for _, err := range []error{asked.Err, cancelled.Err} {
		if err == nil || !strings.Contains(err.Error(), "to the Project's hub, and no worker is running on this machine") {
			t.Errorf("with no worker: %v, want why nobody took it", err)
		}
	}

	refusing, _ := fakeWorker(t, map[string]worker.Response{"run": {Error: "its Project has no free slot"}, "abandon": {Error: "not held"}})
	asked, cancelled = ask(at(rig.spokeGateway(t), refusing), spokes[0].ProjectID)
	if asked.Err == nil || asked.Err.Error() != "its Project has no free slot" || errors.Is(cancelled.Err, errHubOwned) || cancelled.Err == nil {
		t.Errorf("the worker's refusals: %v, %v", asked.Err, cancelled.Err)
	}
}
