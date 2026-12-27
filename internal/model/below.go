package model

import (
	"cmp"
	"slices"

	"github.com/Dangerboi/tern-kata/internal/kataversion"
)

// descendantsFloor is the first kata whose snapshot takes include_descendants.
const descendantsFloor = "v0.28.0"

// nestsDescendants says the Issues Page draws, below the Collection's Issues, the Issues under them that the Collection does not
// list. The Board and a search by meaning do not, nor a daemon that has not said it can send them.
func (m Model) nestsDescendants() bool {
	return !m.OnBoard() && !m.Search.Meaning && !m.rankedShown() && kataversion.AtLeast(m.Daemon.Version, descendantsFloor)
}

// listStatus is the status the Issues below the Collection's own follow: the status filter, else the one status the Collection
// holds; "" is any.
func (m Model) listStatus() string {
	if m.Filters.Status != "" {
		return m.Filters.Status
	}
	switch m.Collection.Def().Key {
	case "logbook":
		return "closed"
	case projectDef.Key, resultsDef.Key, "":
		return ""
	}
	return "open"
}

// issuesBelow are the snapshot's Issues that m.Issues does not list and that hang under one of them by parent Links, marked
// Below, most recently updated first. One of another status than the list's is kept only while a shown Issue is under it.
func (m Model) issuesBelow(snapshot Snapshot) []Issue {
	listed := make(map[string]bool, len(m.Issues))
	for _, issue := range m.Issues {
		listed[issue.UID] = true
	}
	pool := map[string]*Issue{}
	for _, issues := range [][]Issue{snapshot.Issues, snapshot.Below} {
		for i := range issues {
			if !listed[issues[i].UID] {
				pool[issues[i].UID] = &issues[i]
			}
		}
	}
	if len(pool) == 0 {
		return nil
	}
	kids := map[string][]string{}
	for _, link := range snapshot.Links {
		if link.Type == "parent" {
			kids[link.ToIssueUID] = append(kids[link.ToIssueUID], link.FromIssueUID)
		}
	}
	status := m.listStatus()
	var below []Issue
	answered := make(map[string]bool, len(pool))
	// shows reports whether the subtree of uid draws anything, collecting the Issues of it that the list does not have.
	var shows func(uid string) bool
	shows = func(uid string) bool {
		issue := pool[uid]
		if issue == nil {
			return listed[uid]
		}
		if shown, ok := answered[uid]; ok {
			return shown
		}
		answered[uid] = false // ends a parent cycle
		shown := status == "" || issue.Status == status
		for _, kid := range kids[uid] {
			shown = shows(kid) || shown
		}
		if shown {
			kept := *issue
			kept.Below = true
			below = append(below, kept)
		}
		answered[uid] = shown
		return shown
	}
	for _, issue := range m.Issues {
		for _, kid := range kids[issue.UID] {
			shows(kid)
		}
	}
	slices.SortFunc(below, byUpdated)
	return below
}

// byUpdated is the list's own order: most recently updated first, then by UID.
func byUpdated(a, b Issue) int {
	return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.UID, b.UID))
}
