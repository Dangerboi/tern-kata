package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dangerboi/tern-kata/internal/model"
)

var teamNow = time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)

func TestTeamTakesOneRef(t *testing.T) {
	for _, ref := range []string{"demo#aa11", "demo/aa11", "aa11"} {
		plan, err := PlanLaunch([]string{"team", ref}, peerEnv(nil), "test")
		if err != nil || plan.Subcommand != "team" || plan.TargetRef != ref {
			t.Errorf("team %s: plan %+v, %v", ref, plan, err)
		}
	}
	for _, args := range [][]string{{"team"}, {"team", "a", "b"}, {"team", "a", "--as", "bob"}, {"team", "--issue", "a"}} {
		if _, err := PlanLaunch(args, peerEnv(nil), "test"); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if plan, err := PlanLaunch([]string{"team", "--help"}, peerEnv(nil), "test"); err != nil || !plan.Help {
		t.Errorf("--help: %+v, %v", plan, err)
	}
}

// teamFixture is a team on demo#aa11 with a child in each state.
func teamFixture() (model.Team, []model.AgentEntry, []model.AgentState, []model.TeamKid) {
	team := model.Team{ParentUID: "uid-aa11", ParentRef: "demo#aa11", ProjectID: 3, Project: "demo", CoordinatorBlock: "1",
		CoordinatorAddress: "dana/omp-1", Limit: 2, State: model.TeamRunning,
		Children: []model.TeamChild{
			{UID: "uid-c1", Ref: "demo#c1c1", Block: "11", StartedAt: teamNow.Add(-time.Hour)},
			{UID: "uid-c2", Ref: "demo#c2c2", Block: "12", StartedAt: teamNow.Add(-time.Hour)},
			{UID: "uid-c3", Ref: "demo#c3c3", Block: "13", StartedAt: teamNow.Add(-time.Hour)},
			{UID: "uid-c4", Ref: "demo#c4c4", Block: "", StartedAt: teamNow.Add(-time.Second)},
			{UID: "uid-gone", Ref: "demo#gone", Block: "", StartedAt: teamNow.Add(-time.Hour)},
		}}
	entries := []model.AgentEntry{
		{IssueUID: "uid-c1", IssueRef: "demo#c1c1", Block: "11", Address: "dana/omp-11", Branch: "omp/c1c1-fix-login"},
		{IssueUID: "uid-c2", IssueRef: "demo#c2c2", Block: "12", Address: "dana/omp-12"},
		{IssueUID: "uid-c3", IssueRef: "demo#c3c3", Block: "13", Address: "dana/omp-13"},
		{IssueUID: "uid-c7", IssueRef: "demo#c7c7", Block: "17", Address: "dana/omp-17"},
	}
	states := []model.AgentState{{Block: "11", State: model.AgentWorking}, {Block: "12", State: model.AgentExited}, {Block: "13", State: model.AgentExited}}
	kids := []model.TeamKid{
		{UID: "uid-c1", Ref: "demo#c1c1", ProjectID: 3},
		{UID: "uid-c2", Ref: "demo#c2c2", ProjectID: 3, Closed: true},
		{UID: "uid-c3", Ref: "demo#c3c3", ProjectID: 3},
		{UID: "uid-c4", Ref: "demo#c4c4", ProjectID: 3},
		{UID: "uid-c5", Ref: "demo#c5c5", ProjectID: 3, Ready: true},
		{UID: "uid-c6", Ref: "demo#c6c6", ProjectID: 3},
		{UID: "uid-c7", Ref: "demo#c7c7", ProjectID: 3, Ready: true},
		{UID: "uid-c8", Ref: "other#c8c8", ProjectID: 4, Ready: true},
		{UID: "uid-c9", Ref: "demo#c9c9", ProjectID: 3, Closed: true},
	}
	return team, entries, states, kids
}

func runTeamFixture(t *testing.T, ref string, teams []model.Team, kidsErr error) (string, error) {
	t.Helper()
	_, entries, states, kids := teamFixture()
	files := func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
		return teams, entries, states, nil
	}
	send := func(cmd model.Cmd) model.Msg {
		if _, ok := cmd.(model.LoadAgentTarget); ok {
			return model.AgentTarget{Issue: model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11", ProjectID: 3, ProjectName: "demo"}, DaemonUID: "d1"}
		}
		load := cmd.(model.LoadTeamKids)
		if load.ProjectID != 3 || load.ParentUID != "uid-aa11" {
			t.Errorf("read the children of %+v", load)
		}
		return model.TeamKidsLoaded{Kids: kids, Err: kidsErr}
	}
	var out bytes.Buffer
	err := runTeam(LaunchPlan{Subcommand: "team", TargetRef: ref}, boundWorkspace(t, "demo"), files, teamNow, send, &out)
	return out.String(), err
}

func TestTeamPrintsTheTeamAndARowForEachChildState(t *testing.T) {
	team, _, _, _ := teamFixture()
	for _, ref := range []string{"demo#aa11", "demo/aa11", "aa11"} {
		out, err := runTeamFixture(t, ref, []model.Team{{ParentUID: "uid-other"}, team}, nil)
		if err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if !strings.HasPrefix(out, "Team on demo#aa11: running, limit 2, coordinator dana/omp-1\n") {
			t.Errorf("%s: header of\n%s", ref, out)
		}
	}
	out, _ := runTeamFixture(t, "aa11", []model.Team{team}, nil)
	for _, want := range []string{
		"demo#c1c1  agent working                         dana/omp-11 omp/c1c1-fix-login",
		"demo#c2c2  ran: closed                     - -",
		"demo#c3c3  ran: exited with the Issue open  - -",
		"demo#c4c4  starting                        - -",
		"demo#c5c5  queued                          - -",
		"demo#c6c6  not ready                       - -",
		"demo#c7c7  agent                         dana/omp-17 -",
		"other#c8c8  skipped: other Project          - -",
	} {
		if !hasRow(out, want) {
			t.Errorf("no row %q in\n%s", want, out)
		}
	}
	if !hasRow(out, "CHILD STATE ADDRESS BRANCH") {
		t.Errorf("header of\n%s", out)
	}
	for _, absent := range []string{"gone", "c9c9"} {
		if strings.Contains(out, absent) {
			t.Errorf("%s is listed:\n%s", absent, out)
		}
	}
}

// hasRow compares a line of out with want ignoring the width of the gaps.
func hasRow(out, want string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.Join(strings.Fields(line), " ") == strings.Join(strings.Fields(want), " ") {
			return true
		}
	}
	return false
}

func TestTeamWithNoTeamOnTheIssueSaysSoAndFails(t *testing.T) {
	out, err := runTeamFixture(t, "demo#zz99", nil, nil)
	var failed subcommandError
	if !errors.As(err, &failed) || !strings.Contains(err.Error(), "no team on demo#zz99") || out != "" {
		t.Errorf("err %v, output %q", err, out)
	}
}

func TestTeamNeedsTheChildrenFromKata(t *testing.T) {
	team, _, _, _ := teamFixture()
	if _, err := runTeamFixture(t, "aa11", []model.Team{team}, errors.New("daemon down")); err == nil || !strings.Contains(err.Error(), "daemon down") {
		t.Errorf("err %v", err)
	}
}

func TestTeamAcceptsALoneDoubleDashBeforeTheRef(t *testing.T) {
	for _, args := range [][]string{{"team", "--", "demo#aa11"}, {"team", "demo#aa11", "--"}} {
		plan, err := PlanLaunch(args, peerEnv(nil), "test")
		if err != nil || plan.Subcommand != "team" || plan.TargetRef != "demo#aa11" {
			t.Errorf("%v: plan %+v, %v", args, plan, err)
		}
	}
	if plan, err := PlanLaunch([]string{"team", "--", "--odd"}, peerEnv(nil), "test"); err != nil || plan.TargetRef != "--odd" {
		t.Errorf("a ref after --: %+v, %v", plan, err)
	}
}

func TestTeamRefusesATeamOfAnotherDaemon(t *testing.T) {
	team, _, _, _ := teamFixture()
	team.DaemonUID, team.DaemonName = "uid-home", "home"
	files := func() ([]model.Team, []model.AgentEntry, []model.AgentState, error) {
		return []model.Team{team}, nil, nil, nil
	}
	send := func(cmd model.Cmd) model.Msg {
		if _, read := cmd.(model.LoadAgentTarget); read {
			return model.AgentTarget{Issue: model.Issue{UID: "uid-away-aa11", QualifiedID: "demo#aa11"}, DaemonUID: "uid-away"}
		}
		t.Errorf("sent %T for a team of another daemon", cmd)
		return nil
	}
	var out bytes.Buffer
	err := runTeam(LaunchPlan{Subcommand: "team", TargetRef: "aa11"}, "/w", files, teamNow, send, &out)
	if err == nil || !strings.Contains(err.Error(), "it runs on daemon home; use --daemon home") || out.Len() != 0 {
		t.Fatalf("err %v, output %q, want the refusal", err, out.String())
	}
	// A tagged team while the daemon's uid is unknown is held too, and an untagged one is reached.
	team.DaemonUID = ""
	if _, err := runTeamFixture(t, "aa11", []model.Team{team}, nil); err != nil {
		t.Fatalf("an untagged team: %v", err)
	}
}

// `team <short id>` is the workspace's Issue when the short id is on two Projects: another Project's team on it does not answer; with
// one Project's team on it, that team is the one.
func TestTeamByShortIdChoosesTheBoundProjectsTeamAmongSeveral(t *testing.T) {
	team, _, _, _ := teamFixture()
	other := team
	other.ParentUID, other.ParentRef, other.ProjectID, other.Project = "uid-other-aa11", "other#aa11", 4, "other"
	if out, err := runTeamFixture(t, "aa11", []model.Team{other, team}, nil); err != nil || !strings.Contains(out, "demo#aa11") {
		t.Fatalf("out %q, err %v, want the workspace Project's team", out, err)
	}
}

// A team of another daemon with the workspace Issue's short id does not shadow this daemon's team of that short id.
func TestTeamByShortIdIsMatchedPerDaemon(t *testing.T) {
	// the daemon the read reached answers with the Issue's uid, which is the uid of this daemon's team only
	up := func(cmd model.Cmd) model.Msg {
		return model.AgentTarget{Issue: model.Issue{UID: "uid-aa11", QualifiedID: "demo#aa11"}, DaemonUID: "uid-here"}
	}
	team, _, _, _ := teamFixture()
	away := team
	away.ParentUID, away.ParentRef, away.DaemonUID = "uid-away-aa11", "demo#aa11", "uid-away"
	team.DaemonUID = "uid-here"
	for _, teams := range [][]model.Team{{away, team}, {team, away}} {
		got, _, found, err := teamOnRef(teams, "aa11", reaches("uid-here"), boundWorkspace(t, "demo"), up)
		if err != nil || !found || got.ParentUID != "uid-aa11" {
			t.Errorf("order %s first: %+v, %v, %v, want this daemon's team", teams[0].ParentUID, got.ParentUID, found, err)
		}
	}
}
