package driver_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/driver"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

var issueWorktree = model.IssueWorktree{Found: true, Backend: "git", Path: "/repo-worktrees/omp-ab12-a", Branch: "omp/ab12-a", Upstream: "main", Ahead: 3, Uncommitted: true}

// worktreeCard opens the card with w on the list pane and answers the status read with w.
func worktreeCard(t *testing.T, s driver.State, w model.IssueWorktree) driver.State {
	t.Helper()
	opened := step(t, s, key("w"))
	for _, c := range opened.Cmds {
		if ask, ok := c.(model.ReadIssueWorktree); ok {
			return step(t, opened.State, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "t1", Worktree: w}).State
		}
	}
	t.Fatalf("w asked no status: %#v", opened.Cmds)
	return s
}

func TestTheCardAsksForTheIssueWorktreeWithTheIssuesBranchAndShowsItsLine(t *testing.T) {
	issue := agentIssue("t1")
	issue.Metadata = map[string]any{model.WorkBranchKey: "omp/ab12-a"}
	s := agentPanes(t, issue)["list"]
	opened := step(t, s, key("w"))
	var ask model.ReadIssueWorktree
	for _, c := range opened.Cmds {
		if r, ok := c.(model.ReadIssueWorktree); ok {
			ask = r
		}
	}
	if ask.WorkBranch != "omp/ab12-a" || ask.IssueUID != "t1" {
		t.Fatalf("ask %+v, want the Issue's work.branch", ask)
	}
	if strings.Contains(wireTextOf(t, opened.State), "worktree omp") {
		t.Error("the card shows a worktree line before the answer")
	}
	answered := step(t, opened.State, model.IssueWorktreeRead{Request: ask.Request, IssueUID: "t1", Worktree: issueWorktree}).State
	if text := wireTextOf(t, answered); !strings.Contains(text, "worktree omp/ab12-a · git · 3 ahead · uncommitted changes") {
		t.Errorf("the card does not show the worktree line: %q", text)
	}
}

func TestTheSelectedAgentsFactsShowItsWorktreeRow(t *testing.T) {
	s := withAgentRows(agentPanes(t, agentIssue("t1"))["list"])
	s.Model.AgentMapping[0].Worktree, s.Model.AgentMapping[0].Backend = "/repo-worktrees/omp-ab12-a", "git"
	text := wireTextOf(t, worktreeCard(t, s, issueWorktree))
	if !strings.Contains(text, "Worktree") || !strings.Contains(text, "git · /repo-worktrees/omp-ab12-a") {
		t.Errorf("the facts show no Worktree row: %q", text)
	}
}

func TestShiftWAsksThenRemovesAndNOrEscKeeps(t *testing.T) {
	s := worktreeCard(t, agentPanes(t, agentIssue("t1"))["list"], issueWorktree)
	asking := step(t, s, key("shift+w"))
	if asking.State.Model.CurrentMode() != model.ModeAgentCardWorktreeRemove || len(asking.Cmds) != 0 {
		t.Fatalf("mode %s, cmds %#v; want the question", asking.State.Model.CurrentMode(), asking.Cmds)
	}
	if text := wireTextOf(t, asking.State); !strings.Contains(text, "Remove worktree omp/ab12-a?") {
		t.Errorf("the question reads %q", text)
	}
	for _, chord := range []string{"n", "escape"} {
		if kept := step(t, asking.State, key(chord)); kept.State.Model.CurrentMode() != model.ModeAgentCard || len(kept.Cmds) != 0 {
			t.Errorf("%s: mode %s, cmds %#v; want the list back", chord, kept.State.Model.CurrentMode(), kept.Cmds)
		}
	}
	yes := step(t, asking.State, key("y"))
	want := model.RemoveIssueWorktree{IssueUID: "t1", IssueRef: "work#t1", Path: issueWorktree.Path, WorktreeSite: model.WorktreeSite{ProjectName: "work", Workspace: "/repo", WorkBranch: "omp/ab12-a"}}
	if len(yes.Cmds) != 1 || !reflect.DeepEqual(yes.Cmds[0], want) {
		t.Errorf("y sent %#v, want %#v", yes.Cmds, want)
	}
}

func TestShiftWIsRefusedWhileAnAgentOfThisHostRunsInTheWorktree(t *testing.T) {
	s := withAgentRows(agentPanes(t, agentIssue("t1"))["list"])
	s.Model.AgentMapping[0].Worktree, s.Model.AgentMapping[0].Backend = issueWorktree.Path, "git"
	got := step(t, worktreeCard(t, s, issueWorktree), key("shift+w"))
	if len(got.Cmds) != 0 || got.State.Model.Notice != model.Refused("remove", "the worktree", model.Clause(model.WorktreeRunningReason)) {
		t.Errorf("cmds %#v, notice %q; want the refusal", got.Cmds, got.State.Model.Notice)
	}
}

func TestTheFootersRemoveButtonIsDrawnOnlyWithAWorktreeAndSendsShiftW(t *testing.T) {
	s := agentPanes(t, agentIssue("t1"))["list"]
	const button = "layer.agent.foot.worktree.buttons.worktree-remove"
	if drawnIDs(t, view.Render(worktreeCard(t, s, model.IssueWorktree{}).Model, now))[button] {
		t.Error("the footer offers the removal with no worktree")
	}
	with := worktreeCard(t, s, issueWorktree)
	if !drawnIDs(t, view.Render(with.Model, now))[button] {
		t.Fatal("the footer does not offer the removal while the Issue has a worktree")
	}
	pressed := step(t, with, click(button, view.ButtonClick("shift+w")))
	if pressed.State.Model.CurrentMode() != model.ModeAgentCardWorktreeRemove {
		t.Errorf("the button left mode %s, want the question", pressed.State.Model.CurrentMode())
	}
	if answered := step(t, pressed.State, click("layer.agent.foot.worktree-yes", view.ButtonClick("y"))); len(answered.Cmds) != 1 {
		t.Errorf("the confirm button sent %#v", answered.Cmds)
	}
}

func TestAStatusAnswerForAnOlderAskIsDropped(t *testing.T) {
	s := agentPanes(t, agentIssue("t1"))["list"]
	first := step(t, s, key("w"))
	var older model.ReadIssueWorktree
	for _, c := range first.Cmds {
		if r, ok := c.(model.ReadIssueWorktree); ok {
			older = r
		}
	}
	second := step(t, step(t, first.State, key("escape")).State, key("w"))
	late := step(t, second.State, model.IssueWorktreeRead{Request: older.Request, IssueUID: "t1", Worktree: issueWorktree})
	if strings.Contains(wireTextOf(t, late.State), "worktree omp/ab12-a") {
		t.Error("the answer of the older ask was shown")
	}
}

func TestWOnAClosedIssueWithAWorktreeOpensTheCardWithoutTheStartKeys(t *testing.T) {
	closed := closedAt("t1", 10, 1)
	closed.ProjectID, closed.QualifiedID = 7, "work#t1"
	got := wOnClosed(t, agentPanes(t, closed)["list"], issueWorktree)
	if got.State.Model.TopCard() != model.CardAgent || got.State.Model.AgentCardUnavailable(model.AgentCardWorktreeRemove) != "" {
		t.Fatalf("card %v; want the Agent card with the removal on offer", got.State.Model.TopCard())
	}
	for _, chord := range []string{"s", "shift+t", "g", "c"} {
		if off := step(t, got.State, key(chord)); len(off.Cmds) != 0 || off.State.Model.Notice == "" {
			t.Errorf("%s on a closed Issue's card: cmds %#v, notice %q; want a refusal", chord, off.Cmds, off.State.Model.Notice)
		}
	}
}
