package driver_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// The worker widget's card sends resume-run, abandon-run and show-jobs; the Pane runs the worker's verb and answers with a toast.

func cardAct(name, value string) model.Msg { return view.DecodeAction("", name, value) }

func movesRun(cmds []model.Cmd) bool {
	for _, cmd := range cmds {
		switch cmd.(type) {
		case model.AbandonLocalRun, model.RequestRunCancel:
			return true
		}
	}
	return false
}

func runningRun(uid string) model.LocalRun {
	r := heldRun(uid)
	r.Held, r.State, r.Hold, r.Resumable = false, "running", "", false
	return r
}

// abandonAfterRead sends abandon-run to s and answers the worker read it asks for with status (nil: no worker); it returns every
// command the act and the answer produced.
func abandonAfterRead(t *testing.T, s driver.State, status *model.WorkerStatus) (cmds []model.Cmd, last driver.Output) {
	t.Helper()
	out := step(t, s, cardAct("abandon-run", "R1"))
	cmds = append(cmds, out.Cmds...)
	if _, asked := askedWorker(out.Cmds); !asked {
		t.Fatalf("abandon-run asked the worker for no status first: %#v", out.Cmds)
	}
	last = answerWorker(t, out, status)
	return append(cmds, last.Cmds...), last
}

func TestResumeRunAsksTheWorkerForAHeldRun(t *testing.T) {
	s := localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1")).State
	if got := step(t, s, cardAct("resume-run", "R1")).Cmds; len(got) != 1 || got[0] != (model.ResumeLocalRun{UID: "R1", Toast: true}) {
		t.Errorf("resume-run: cmds %#v, want the worker's resume with its answer as a toast", got)
	}
}

// The card is up to a poll old, and the worker's abandon cancels a run that is running. abandon-run reads the worker first and
// abandons only what that read shows held: a run that resumed since is refused, whatever this Pane knew before.
func TestAbandonRunNeverCancelsARunThatIsRunning(t *testing.T) {
	cases := map[string]driver.State{
		"fresh Pane":                     projectPane(t, 160, boardCard("p")),
		"Pane that last read it as held": localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1")).State,
		"Pane that read it as running":   localRunsPane(t, servingWorker(runningRun("R1")), heldKataRun("R1")).State,
	}
	// The detail read earlier says held, the run was resumed (elsewhere) since: only the fresh status answers.
	withDetail := localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1"))
	cases["Pane whose run detail says held"] = step(t, withDetail.State, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", heldRun("R1"))}).State
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			cmds, last := abandonAfterRead(t, s, servingWorker(runningRun("R1")))
			if movesRun(cmds) {
				t.Fatalf("a running run was sent an abandon or cancel: %#v", cmds)
			}
			if got := toastText(t, last); got != "Cannot abandon the run: it is no longer held." {
				t.Errorf("toast %q, want the refusal that it is no longer held", got)
			}
		})
	}
}

func TestAbandonRunAbandonsARunTheWorkerReportsHeld(t *testing.T) {
	for name, s := range map[string]driver.State{
		"fresh Pane":                projectPane(t, 160, boardCard("p")),
		"Pane that read it as held": localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1")).State,
	} {
		t.Run(name, func(t *testing.T) {
			_, last := abandonAfterRead(t, s, servingWorker(heldRun("R1")))
			if !slices.Contains(last.Cmds, model.Cmd(model.AbandonLocalRun{UID: "R1", Toast: true})) {
				t.Errorf("cmds %#v, want the worker's abandon with its answer as a toast", last.Cmds)
			}
		})
	}
}

func TestAbandonRunRefusesARunTheWorkerDoesNotListAndAMissingWorker(t *testing.T) {
	s := projectPane(t, 160, boardCard("p"))
	for name, status := range map[string]*model.WorkerStatus{"unlisted run": servingWorker(), "no worker": nil} {
		cmds, last := abandonAfterRead(t, s, status)
		if movesRun(cmds) {
			t.Errorf("%s: sent %#v", name, cmds)
		}
		wantText(t, name+" toast", toastText(t, last), "Cannot abandon the run")
	}
}

// The fresh status decides alone: a run it does not list is refused though an older detail the Pane read says it was held.
func TestAbandonRunRefusesARunTheFreshStatusOmitsWhateverAnOlderDetailSays(t *testing.T) {
	withDetail := localRunsPane(t, servingWorker(heldRun("R1")), heldKataRun("R1"))
	s := step(t, withDetail.State, model.LocalRunLoaded{UID: "R1", Detail: localDetail("R1", heldRun("R1"))}).State
	cmds, last := abandonAfterRead(t, s, servingWorker())
	if movesRun(cmds) {
		t.Fatalf("an abandon was sent for a run the fresh status does not list: %#v", cmds)
	}
	if got := toastText(t, last); got != "Cannot abandon the run: it is no longer held." {
		t.Errorf("toast %q, want the refusal that it is no longer held", got)
	}
}

func TestResumeRunRefusesARunThePaneKnowsIsNotHeld(t *testing.T) {
	s := localRunsPane(t, servingWorker(runningRun("R1")), heldKataRun("R1")).State
	out := step(t, s, cardAct("resume-run", "R1"))
	if got := toastText(t, out); got != "Cannot resume the run: it is no longer held." {
		t.Errorf("toast %q", got)
	}
	for _, cmd := range out.Cmds {
		if _, wait := cmd.(model.WaitToast); !wait {
			t.Errorf("resume of a run that is running asked %#v", cmd)
		}
	}
}

// A Pane the plugin has just started knows no run: resume goes to the worker, which refuses a run that is not held.
func TestResumeRunOnAFreshPaneAsksTheWorker(t *testing.T) {
	s := projectPane(t, 160, boardCard("p"))
	if got := step(t, s, cardAct("resume-run", "R1")).Cmds; len(got) != 1 || got[0] != (model.ResumeLocalRun{UID: "R1", Toast: true}) {
		t.Errorf("resume-run on a fresh Pane: cmds %#v", got)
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
