package model

import (
	"strings"
	"testing"
)

// TestAgentRefusalNoticesStartWithCannot walks the refusal constructors: every Notice an agent action's refusal can raise starts
// with "Cannot ".
func TestAgentRefusalNoticesStartWithCannot(t *testing.T) {
	notices := map[string]string{
		"sweep with no agent":     NoAgentsToSweepRefusal,
		"broadcast with no agent": NoAgentsToBroadcastRefusal,
		"message on no request":   Refused("message", "the agent", Clause(NoAgentRaisedRefusal)),
		"close on a closed Issue": Refused("close", "#1", Clause(ClosedAlreadyRefusal)),
		"start on a closed Issue": Refused("start", "an agent on #1", Clause(ClosedIssueRefusal)),
		"remote agent":            Refused("stop", "the agent", Clause(RemoteAgentRefusal("desk"))),
	}
	for _, action := range []Action{AgentCardGo, AgentCardBackground, AgentCardInterrupt, AgentCardStop, AgentCardForget, AgentCardMessage,
		AgentCardQuickReply, AgentCardSplit, AgentCardTab, AgentCardNewBackground, AgentCardWorktreeSplit, AgentCardWorktreeTab, AgentCardWorktreeBackground, AgentCardTeam, AgentCardPause} {
		notices["card "+string(action)] = Model{}.agentCardNotice(action, noAgentReason)
	}
	for name, notice := range notices {
		if !strings.HasPrefix(notice, "Cannot ") || !strings.HasSuffix(notice, ".") {
			t.Errorf("%s: notice %q does not read \"Cannot <verb> <thing>: <reason>.\"", name, notice)
		}
	}
	if got := Refused("start", "an agent on #12", Clause(ClosedIssueRefusal)); got != "Cannot start an agent on #12: the Issue is closed." {
		t.Errorf("closed Issue notice %q", got)
	}
}
