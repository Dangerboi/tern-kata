package driver_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// The worker widget's card sends resume-run, abandon-run and show-jobs; the Pane runs the worker's verb and answers with a toast.

func cardAct(name, value string) model.Msg { return view.DecodeAction("", name, value) }

func TestResumeRunAndAbandonRunAskTheWorkerForAHeldRun(t *testing.T) {
	s := localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1")).State
	if got := step(t, s, cardAct("resume-run", "R1")).Cmds; len(got) != 1 || got[0] != (model.ResumeLocalRun{UID: "R1", Toast: true}) {
		t.Errorf("resume-run: cmds %#v, want the worker's resume with its answer as a toast", got)
	}
	if got := step(t, s, cardAct("abandon-run", "R1")).Cmds; len(got) != 1 || got[0] != (model.AbandonLocalRun{UID: "R1", Toast: true}) {
		t.Errorf("abandon-run: cmds %#v, want the worker's abandon with its answer as a toast", got)
	}
}

// The card is up to a poll old: a run that resumed since was running when the Pane last read the worker, and the worker's abandon
// would cancel it, as A does on the Runs Page. The act refuses it instead.
func TestAbandonRunNeverCancelsARunThatHasResumed(t *testing.T) {
	running := heldRun("R1")
	running.Held, running.State, running.Hold = false, "running", ""
	s := localRunsPane(t, servingWorker(running), heldKataRun("R1")).State
	for _, name := range []string{"abandon-run", "resume-run"} {
		out := step(t, s, cardAct(name, "R1"))
		for _, cmd := range out.Cmds {
			if _, wait := cmd.(model.WaitToast); !wait {
				t.Errorf("%s of a run that is running asked %#v", name, cmd)
			}
		}
		if got := toastText(t, out); !strings.Contains(got, "it is no longer held") || !strings.HasPrefix(got, "Cannot "+strings.TrimSuffix(name, "-run")) {
			t.Errorf("%s of a run that is running toasted %q, want the refusal that it is no longer held", name, got)
		}
	}
}

// A Pane the plugin has just started has not read the worker yet, so it knows no run: the worker decides.
func TestResumeRunAndAbandonRunOnAFreshPaneAskTheWorkerAnyway(t *testing.T) {
	s := projectPane(t, 160, boardCard("p"))
	if _, known := s.Model.LocalRunOf("R1"); known {
		t.Fatal("fixture: the fresh Pane already knows the run")
	}
	if got := step(t, s, cardAct("resume-run", "R1")).Cmds; len(got) != 1 || got[0] != (model.ResumeLocalRun{UID: "R1", Toast: true}) {
		t.Errorf("resume-run on a fresh Pane: cmds %#v", got)
	}
	if got := step(t, s, cardAct("abandon-run", "R1")).Cmds; len(got) != 1 || got[0] != (model.AbandonLocalRun{UID: "R1", Toast: true}) {
		t.Errorf("abandon-run on a fresh Pane: cmds %#v", got)
	}
}

func TestTheWorkersAnswerToACardActIsAToast(t *testing.T) {
	s := projectPane(t, 160, boardCard("p"))
	cases := []struct {
		name string
		msg  model.LocalRunMoved
		want string
	}{
		{"resumed", model.LocalRunMoved{UID: "R1", Resumed: true, State: "resuming", Toast: true}, "Resuming the run…"},
		{"abandoned", model.LocalRunMoved{UID: "R1", State: "cancelled", Toast: true}, "Abandoned the run."},
		{"refused", model.LocalRunMoved{UID: "R1", Resumed: true, Toast: true, Err: errors.New("run R1 cannot be resumed: its Project's lease is held elsewhere")}, "lease is held elsewhere"},
	}
	for _, c := range cases {
		out := step(t, s, c.msg)
		if got := toastText(t, out); !strings.Contains(got, c.want) {
			t.Errorf("%s: toast %q, want %q", c.name, got, c.want)
		}
	}
	// The same answer to the Runs Page's own keys stays a Notice.
	if out := step(t, s, model.LocalRunMoved{UID: "R1", State: "cancelled"}); toastText(t, out) != "" {
		t.Errorf("an abandon from the keyboard raised toast %q", toastText(t, out))
	}
}

func TestShowJobsSwitchesToTheJobsPage(t *testing.T) {
	s := projectPane(t, 160, boardCard("p"))
	out := step(t, s, cardAct("show-jobs", ""))
	if out.State.Model.Page != model.PageJobs {
		t.Fatalf("Page = %v after show-jobs, want the Jobs Page", out.State.Model.Page)
	}
	again := step(t, out.State, cardAct("show-jobs", ""))
	if again.State.Model.Toast != nil || len(again.Cmds) != 0 {
		t.Errorf("show-jobs on the Jobs Page: toast %+v, cmds %v; want nothing", again.State.Model.Toast, again.Cmds)
	}
}

func TestShowJobsKeepsAnOpenCardAndSaysWhy(t *testing.T) {
	s := typed(t, step(t, browsing(t, 160), key("n")).State, "phone")
	out := step(t, s, cardAct("show-jobs", ""))
	m := out.State.Model
	if m.Page != s.Model.Page || m.TopCard() != model.CardCreate || m.Create.Title != "phone" {
		t.Errorf("show-jobs under the create card: Page %v, card %v, title %q; want nothing changed", m.Page, m.TopCard(), m.Create.Title)
	}
	if got := toastText(t, out); got != "Close what is open to show the Jobs Page." {
		t.Errorf("toast %q, want the close-it toast for the Jobs Page", got)
	}
}

func TestShowJobsDoesNothingOnTheErrorScreen(t *testing.T) {
	s := feed(t, browsing(t, 160), model.Failed{Err: errors.New("kata server not responding")}).State
	out := step(t, s, cardAct("show-jobs", ""))
	if out.State.Model.Page != s.Model.Page || out.State.Model.Toast != nil || len(out.Cmds) != 0 {
		t.Errorf("show-jobs on the error screen: Page %v, toast %+v, cmds %v; want nothing", out.State.Model.Page, out.State.Model.Toast, out.Cmds)
	}
}
