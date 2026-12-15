package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestTeamByShortIdWithTheDaemonUpActsOnTheBoundIssuesTeamOnly(t *testing.T) {
	team, _, _, _ := teamFixture()
	other := team
	other.ParentUID, other.ParentRef, other.ProjectID, other.Project = "uid-other-aa11", "other#aa11", 4, "other"
	up := func(cmd model.Cmd) model.Msg {
		if _, ok := cmd.(model.LoadAgentTarget); ok {
			return model.AgentTarget{Issue: model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11"}}
		}
		panic("unexpected command")
	}
	plan := LaunchPlan{Subcommand: "team", TeamVerb: "pause", TargetRef: "aa11"}
	files := func(teams ...model.Team) func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
		return func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) { return teams, nil, nil, nil }
	}
	// only another Project's team: refused as no team, whatever the Binding says
	for _, ws := range []string{boundWorkspace(t, "demo"), boundWorkspace(t, "other")} {
		err := runTeamPause(plan, ws, files(other), teamNow, up, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "no team") {
			t.Errorf("only other#aa11's team in %s: %v, want no team", ws, err)
		}
	}
	// both: the bound Issue's team is found whatever the Binding's name
	if got, _, found, err := teamOnRef([]model.Team{other, team}, "aa11", reaches("d1"), boundWorkspace(t, "renamed"), up); err != nil || !found || got.ParentUID != "uid-aa11" {
		t.Errorf("both teams, renamed Binding: %+v, %v, %v", got.ParentUID, found, err)
	}
}

// A qualified ref or a uid never reads the Issue nor the Binding; the read is never made for them.
func TestQualifiedRefsAndUidsSkipTheIssueRead(t *testing.T) {
	read := false
	send := func(cmd model.Cmd) model.Msg {
		read = true
		return model.AgentTarget{Err: errors.New("down")}
	}
	entries := []model.AgentEntry{{IssueUID: "01HZZZZZZZZZZZZZZZZZZZZZZZ", IssueRef: "other#aa11"}}
	for _, ref := range []string{"other#aa11", "other/aa11", "01HZZZZZZZZZZZZZZZZZZZZZZZ"} {
		match, err := issueMatcher(brokenWorkspace(t), ref, reaches("d1"), entries, send)
		if err != nil || !match.names(entries[0]) {
			t.Errorf("%s: %v", ref, err)
		}
	}
	if read {
		t.Error("a qualified ref or a uid read the Issue")
	}
}
