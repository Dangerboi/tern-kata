package view_test

import (
	"slices"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

const whenUnblocked = view.DetailContentID + ".properties.facts.right.when-unblocked.v"

func unblockDetail(issue model.Issue, links []model.Link, version string) model.Model {
	issue.UID, issue.ShortID, issue.Title, issue.ProjectName = "alpha", "aaaa", "Alpha", "work"
	if issue.Status == "" {
		issue.Status = "open"
	}
	return apply(model.Model{},
		model.Start{Workspace: "/repo"},
		model.ResizeMsg{Cols: 160},
		model.ProjectLoaded{Project: model.Project{UID: "p", Name: "work"}, Daemon: model.Daemon{Kind: model.DaemonLocal, Version: version}},
		snap{model.SnapshotLoaded{Snapshot: model.Snapshot{Issues: []model.Issue{issue, beta}, Links: links}}},
		model.DetailLoaded{UID: "alpha", Selected: &model.IssueDetailData{Issue: &issue, Links: links}})
}

var blockedBy = []model.Link{{ID: 1, Type: "blocks", FromIssueUID: "blocker", FromQualifiedID: "work#bbbb", FromStatus: "open", ToIssueUID: "alpha", ToQualifiedID: "work#aaaa"}}

func TestWhenUnblockedFactFollowsTheLinkAndTheFlag(t *testing.T) {
	owner := "dana"
	on := map[string]any{model.NotifyOnUnblockKey: true}
	for _, tc := range []struct {
		name  string
		issue model.Issue
		links []model.Link
		want  string // "" is no fact
	}{
		{"no link and no flag", model.Issue{}, nil, ""},
		{"a blocker, flag off", model.Issue{}, blockedBy, "Off"},
		{"on, owned", model.Issue{Owner: &owner, Author: "ann", Metadata: on}, blockedBy, "Tell dana"},
		{"on, unowned falls back to the author", model.Issue{Author: "ann", Metadata: on}, blockedBy, "Tell ann"},
		{"on without a blocker yet", model.Issue{Owner: &owner, Metadata: on}, nil, "Tell dana · no blockers yet"},
		{"closed", model.Issue{Status: "closed", Owner: &owner, Metadata: on}, blockedBy, ""},
	} {
		nodes := render(t, unblockDetail(tc.issue, tc.links, "v0.27.0"))
		node, ok := nodes[whenUnblocked]
		if tc.want == "" {
			if ok {
				t.Errorf("%s: fact shown: %q", tc.name, text(node))
			}
			continue
		}
		if !ok || text(node) != tc.want {
			t.Errorf("%s: %q (shown %v), want %q", tc.name, text(node), ok, tc.want)
		}
	}
}

func TestWhenUnblockedValueTogglesOnAClick(t *testing.T) {
	node := render(t, unblockDetail(model.Issue{}, blockedBy, "v0.27.0"))[whenUnblocked]
	actions, _ := node.P["actions"].(map[string]any)
	if actions["click"] != view.ContextMenuPickClick("alpha", model.ModeDetail, "", "shift+b") {
		t.Errorf("click %v", actions["click"])
	}
}

func TestContextMenuRowFollowsTheFlagAndIsDisabledOnAClosedIssueAndAnOldDaemon(t *testing.T) {
	row := func(issue model.Issue, version string) menuRow {
		nodes := render(t, unblockDetail(issue, nil, version))
		for _, r := range menuOf(t, nodes, view.IssueID("alpha")) {
			if r.ID == view.ContextMenuPickClick("alpha", model.ModeList, "", "shift+b") {
				return r
			}
		}
		return menuRow{}
	}
	if r := row(model.Issue{}, "v0.27.0"); r.Label != "Tell when unblocked" || r.Disabled != "" || !slices.Equal(r.Keys, []string{"Shift+B"}) {
		t.Errorf("off: %+v", r)
	}
	if r := row(model.Issue{Metadata: map[string]any{model.NotifyOnUnblockKey: true}}, "v0.27.0"); r.Label != "Stop unblock notice" || r.Disabled != "" {
		t.Errorf("on: %+v", r)
	}
	if r := row(model.Issue{Status: "closed"}, "v0.27.0"); r.Label != "Tell when unblocked" || r.Disabled != model.ClosedIssueRefusal {
		t.Errorf("closed: %+v", r)
	}
	if r := row(model.Issue{}, "v0.26.0"); r.Disabled != "Unblock notices need kata v0.27 or newer, and this daemon is v0.26.0." {
		t.Errorf("old daemon: %+v", r)
	}
	if r := row(model.Issue{Metadata: map[string]any{model.NotifyOnUnblockKey: true}}, "v0.26.0"); r.Label != "Stop unblock notice" || r.Disabled != "" {
		t.Errorf("old daemon, notice on: %+v", r)
	}
	if r := row(model.Issue{}, ""); r.Disabled != "" {
		t.Errorf("unknown daemon version: %+v", r)
	}
}

func TestWhenUnblockedNeedsV027OnAnOlderDaemon(t *testing.T) {
	issue := model.Issue{Author: "bob", Metadata: map[string]any{model.NotifyOnUnblockKey: true}}
	if got := text(render(t, unblockDetail(issue, blockedBy, "v0.26.0"))[whenUnblocked]); got != "Needs kata v0.27" {
		t.Errorf("v0.26: %q", got)
	}
	if got := text(render(t, unblockDetail(issue, blockedBy, ""))[whenUnblocked]); got != "Tell bob" {
		t.Errorf("unknown version: %q", got)
	}
}
