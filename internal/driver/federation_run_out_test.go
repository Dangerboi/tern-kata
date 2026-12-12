package driver_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// A daemon switch waits for a federation run that is still out, even after esc left its preview and the Page was left: the run's
// answer, and with it what the run found, would be dropped by the switch, and the run could still be dialing the old daemon.
func TestADaemonSwitchWaitsForAFederationRunThatEscLeftOut(t *testing.T) {
	ran := step(t, leavePreviewed(t, leavingPane(t)), key("enter"))
	leave, ok := askedLeave(ran.Cmds)
	if !ok {
		t.Fatalf("Enter asked %#v, want a leave", ran.Cmds)
	}
	s := step(t, ran.State, key("escape")).State
	opened := step(t, s, key("shift+d"))
	var load model.LoadDaemons
	read := false
	for _, c := range opened.Cmds {
		if l, ok := c.(model.LoadDaemons); ok {
			load, read = l, true
		}
	}
	if !read {
		t.Fatalf("shift+d asked %#v, want the Daemons read", opened.Cmds)
	}
	s = step(t, opened.State, model.DaemonsLoaded{Request: load.Request, Entries: []model.DaemonEntry{{Name: "other"}}}).State
	asked := func(cmds []model.Cmd) bool {
		for _, c := range cmds {
			if _, ok := c.(model.SwitchDaemon); ok {
				return true
			}
		}
		return false
	}
	refused := step(t, s, key("enter"))
	if asked(refused.Cmds) || refused.State.Model.Daemons.Switching != "" {
		t.Fatalf("Enter asked %#v with the leave still out, want the switch refused", refused.Cmds)
	}
	if n := refused.State.Model.Notice; !strings.Contains(n, "Wait for the federation run to finish") {
		t.Errorf("notice %q, want the refusal", n)
	}
	answered := step(t, refused.State, model.FederationLeft{Attempt: leave.Attempt, Connection: leave.Connection}).State
	if switched := step(t, answered, key("enter")); !asked(switched.Cmds) {
		t.Errorf("Enter after the answer asked %#v, want the switch", switched.Cmds)
	}
}
