package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func daemonModel(current string) model.Model {
	m := model.Model{
		AgentMapping: []model.AgentEntry{{IssueUID: "u1", Block: "11", StartedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), DaemonUID: "uidA", DaemonName: "home"}},
		Teams:        []model.Team{{ParentUID: "u1", ParentRef: "demo#aa11", Limit: 2, State: model.TeamRunning, DaemonUID: "uidA", DaemonName: "home"}},
		Daemon:       model.Daemon{Name: "away", UID: current},
	}
	m.AgentCard = model.AgentCardState{Open: true, IssueUID: "u1", IssueRef: "demo#aa11"}
	return m
}

// An agent or team started on another daemon (or one the Pane cannot tell from its own, while its daemon is unknown) says so on the agent card (its row and the team line) and in the Issue's Agent line; one
// of the daemon the Pane is on, or when the Pane's daemon is unknown, does not.
func TestAnotherDaemonsAgentAndTeamNameTheirDaemon(t *testing.T) {
	for _, c := range []struct {
		current string
		marked  bool
	}{{"uidB", true}, {"uidA", false}, {"", true}} {
		m := daemonModel(c.current)
		agent := m.IssueAgents("u1")[0]
		row := AgentRowText(m, agent)
		badge, ok := agentBadge(m, "u1", "v")
		if !ok {
			t.Fatal("no Agent badge")
		}
		team := fmt.Sprintf("%+v", teamSection(m))
		for what, text := range map[string]string{"card row": row, "Agent line": fmt.Sprintf("%+v", badge)} {
			if got := strings.Contains(text, "on daemon home"); got != c.marked {
				t.Errorf("current %q, %s %q: marked %v, want %v", c.current, what, text, got, c.marked)
			}
		}
		if got := strings.Contains(team, "waits for daemon home"); got != c.marked {
			t.Errorf("current %q, team section %s: waiting line %v, want %v", c.current, team, got, c.marked)
		}
	}
}
