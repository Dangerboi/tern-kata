package view_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

// The window says an agent is set aside in its shell; without it an idle one there would read as finished.
func TestARelaySaysWhichAgentIsSetAside(t *testing.T) {
	msg, _ := view.DecodeAction("x", "agent-states", `[{"pane":"5","state":"idle","aside":true}]`).(model.AgentStatesMsg)
	if len(msg.States) != 1 || !msg.States[0].Aside {
		t.Errorf("decoded %+v", msg.States)
	}
}
