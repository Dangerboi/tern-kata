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
		Daemon:       model.Daemon{Name: "away", Kind: model.DaemonRemote, UID: current},
	}
	m.AgentCard = model.AgentCardState{Open: true, IssueUID: "u1", IssueRef: "demo#aa11"}
	return m
}

// An agent or team started on another daemon says so on the agent card (its row and the team line) and in the Issue's Agent line; one
// of the daemon the Pane is on does not. While the Pane's daemon is not known the markers say so instead of naming a daemon.
func TestAnotherDaemonsAgentAndTeamNameTheirDaemon(t *testing.T) {
	for _, c := range []struct {
		current, marker, waits string
	}{{"uidB", "on daemon home", "waits for daemon home"}, {"uidA", "", ""}, {"", "daemon not known yet", "waits: daemon not known yet"}} {
		m := daemonModel(c.current)
		agent := m.IssueAgents("u1")[0]
		row := AgentRowText(m, agent)
		badge, ok := agentBadge(m, "u1", "v")
		if !ok {
			t.Fatal("no Agent badge")
		}
		team := fmt.Sprintf("%+v", teamSection(m))
		for what, text := range map[string]string{"card row": row, "Agent line": fmt.Sprintf("%+v", badge)} {
			if got := c.marker != "" && strings.Contains(text, c.marker); got != (c.marker != "") {
				t.Errorf("current %q, %s %q: want marker %q", c.current, what, text, c.marker)
			}
			if c.current == "" && strings.Contains(text, "on daemon home") {
				t.Errorf("current %q, %s %q names a daemon that is not known", c.current, what, text)
			}
		}
		if got := c.waits != "" && strings.Contains(team, c.waits); got != (c.waits != "") {
			t.Errorf("current %q, team section %s: want line %q", c.current, team, c.waits)
		}
	}
}
