package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestStartRefusalIsTheClosedIssueRuleAndAnIssueNotLoaded(t *testing.T) {
	open, closed := model.Issue{Status: "open"}, model.Issue{Status: "closed"}
	if got := model.StartRefusal(&open, model.AgentCardSplit); got != "" {
		t.Errorf("open Issue: %q", got)
	}
	if got := model.StartRefusal(&closed, model.AgentCardNewBackground); got != model.ClosedIssueRefusal {
		t.Errorf("closed Issue: %q", got)
	}
	if got := model.StartRefusal(nil, model.AgentCardTab); got != model.IssueNotLoadedReason {
		t.Errorf("no Issue: %q", got)
	}
}

func TestTeamStartRefusalOrdersTheRules(t *testing.T) {
	issue := model.Issue{UID: "p1", Status: "open"}
	on := []model.Team{{ParentUID: "other"}, {ParentUID: "p1", State: model.TeamStopping}}
	for name, tc := range map[string]struct {
		issue    model.Issue
		teams    []model.Team
		children int
		want     string
	}{
		"closed first":           {model.Issue{UID: "p1", Status: "closed"}, on, 0, model.ClosedIssueRefusal},
		"a stopping team counts": {issue, on, 0, model.TeamExistsReason},
		"no open child":          {issue, nil, 0, model.TeamNoChildReason},
		"another Issue's team":   {issue, on[:1], 2, ""},
		"open children, no team": {issue, nil, 1, ""},
	} {
		if got := model.TeamStartRefusal(tc.issue, tc.teams, tc.children); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestTeamPauseRefusalNamesAMissingStoppingOrEndingTeam(t *testing.T) {
	teams := []model.Team{{ParentUID: "run", State: model.TeamRunning}, {ParentUID: "paused", State: model.TeamPaused}, {ParentUID: "stop", State: model.TeamStopping}, {ParentUID: "end", State: model.TeamEnding}}
	for uid, want := range map[string]string{"run": "", "paused": "", "none": model.TeamNoneReason, "stop": model.TeamStoppingReason, "end": model.TeamEndingReason} {
		if got := model.TeamPauseRefusal(teams, uid); got != want {
			t.Errorf("%s: %q, want %q", uid, got, want)
		}
	}
}

func TestWorktreeRemoveRefusalChecksTheReadBeforeTheAgents(t *testing.T) {
	found := model.IssueWorktree{Found: true, Path: "/w/aa11"}
	exited := model.IssueAgent{AgentEntry: model.AgentEntry{Worktree: "/w/aa11"}, State: model.AgentExited}
	running := model.IssueAgent{AgentEntry: model.AgentEntry{Worktree: "/w/aa11"}, State: model.AgentWorking}
	elsewhere := model.IssueAgent{AgentEntry: model.AgentEntry{Worktree: "/w/other"}, State: model.AgentWorking}
	for name, tc := range map[string]struct {
		loaded bool
		w      model.IssueWorktree
		agents []model.IssueAgent
		want   string
	}{
		"not loaded":           {false, found, nil, model.IssueNotLoadedReason},
		"busy beats not found": {true, model.IssueWorktree{Busy: true}, nil, model.WorktreeBusyReason},
		"none":                 {true, model.IssueWorktree{}, nil, model.NoWorktreeReason},
		"an agent runs in it":  {true, found, []model.IssueAgent{elsewhere, running}, model.WorktreeRunningReason},
		"only exited ones":     {true, found, []model.IssueAgent{exited, elsewhere}, ""},
	} {
		if got := model.WorktreeRemoveRefusal(tc.loaded, tc.w, tc.agents); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestNewStartAgentCarriesTheBranchesTheIssueHolds(t *testing.T) {
	issue := model.Issue{UID: "u", QualifiedID: "demo#aa11", Title: "T", ProjectID: 3, ProjectName: "demo",
		Metadata: map[string]any{model.WorkBranchKey: "omp/aa11"}}
	got := model.NewStartAgent(issue, model.AgentStartAsk{Connection: 2, Placement: model.AgentTab, Worktree: true, PaneBlock: "9", Actor: "dana", HostID: "00aa"})
	want := model.StartAgent{Connection: 2, Placement: model.AgentTab, IssueUID: "u", IssueRef: "demo#aa11", IssueTitle: "T", ProjectID: 3, ProjectName: "demo",
		PaneBlock: "9", Actor: "dana", Worktree: true, WorkBranch: "omp/aa11"}
	if got.Connection != want.Connection || got.Placement != want.Placement || got.IssueUID != want.IssueUID || got.IssueRef != want.IssueRef ||
		got.IssueTitle != want.IssueTitle || got.ProjectID != want.ProjectID || got.ProjectName != want.ProjectName || got.PaneBlock != want.PaneBlock ||
		got.Actor != want.Actor || !got.Worktree || got.WorkBranch != want.WorkBranch || got.Workspace != "" {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
