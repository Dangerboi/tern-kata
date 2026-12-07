//go:build !windows

package worker_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/worker"
	"github.com/Dangerboi/tern-kata/internal/worker/workertest"
)

// asOmp makes the agent the stub stands for a program named omp, which is what makes the worker count its session as one of omp's.
func (h *harness) asOmp() {
	h.t.Helper()
	link := filepath.Join(h.t.TempDir(), "omp")
	if err := os.Symlink(h.stub, link); err != nil {
		h.t.Fatal(err)
	}
	h.config = strings.Replace(h.config, "command = "+quote(h.stub), "command = "+quote(link), 1)
	h.dirs = workertest.WriteConfig(h.t, h.config)
}

func TestAnOmpRunListsItsSessionInKatasRecordOfTheRun(t *testing.T) {
	h := newHarness(t)
	h.asOmp()
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runOnce(r, job.UID)
	run := h.kataRun(uid)
	if len(run.Sessions) != 1 || run.Sessions[0].Agent != "omp" || run.Sessions[0].SessionID == "" || run.Sessions[0].Step != "" || run.SessionsIncomplete {
		t.Fatalf("run %q sessions %+v incomplete %v, want the one omp session", run.Status, run.Sessions, run.SessionsIncomplete)
	}
}

func TestADaemonWithoutSessionRecordsIsSentNone(t *testing.T) {
	h := newHarness(t)
	h.asOmp()
	h.capabilitiesWithoutFeature("cron_run_sessions_v1")
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runOnce(r, job.UID)
	if run := h.kataRun(uid); len(run.Sessions) != 0 {
		t.Fatalf("sessions %+v sent to a daemon that does not record them", run.Sessions)
	}
}

func TestARunOfAnAgentThatIsNotOmpSaysItsSessionsAreIncomplete(t *testing.T) {
	h := newHarness(t)
	job := h.kata.CreateJob(t, h.proj, workertest.Job{Name: "review", Prompt: "Do it.", Checkout: "repo"})
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runOnce(r, job.UID)
	if run := h.kataRun(uid); len(run.Sessions) != 0 || !run.SessionsIncomplete {
		t.Fatalf("sessions %+v incomplete %v, want none and incomplete", run.Sessions, run.SessionsIncomplete)
	}
}

func TestAWorkflowRunListsTheSessionOfEachPromptStepByItsKey(t *testing.T) {
	h := newHarness(t)
	h.asOmp()
	_, job := h.workflowJob("review flow",
		workertest.Step{Key: "build", Command: "echo built"},
		workertest.Step{Key: "review", Prompt: "Review what build made.", After: []string{"build"}},
	)
	r := h.start(worker.Hooks{})
	h.admitting(r)
	uid := h.runWorkflow(r, job)
	h.settled(uid)
	run := h.kataRun(uid)
	if len(run.Sessions) != 1 || run.Sessions[0].Agent != "omp" || run.Sessions[0].Step != "review" || run.SessionsIncomplete {
		t.Fatalf("sessions %+v incomplete %v, want the review step's omp session", run.Sessions, run.SessionsIncomplete)
	}
}
