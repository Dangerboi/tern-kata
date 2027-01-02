package view_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/view"
)

func TestTheCrunchPageWithoutARunListsOtherAndEarlierRuns(t *testing.T) {
	m := selectedFirst()
	m.Page = model.PageCrunch
	m.Snapshot.Catalog = []model.CatalogProject{{Project: model.Project{ID: 7, UID: "p", Name: "work"}}}
	m.Collection, m.Bound = model.ProjectCollection("p", "work"), false
	drawn := func(m model.Model) string {
		var all []string
		for id, n := range pickerNodes(t, m) {
			if strings.HasPrefix(id, "main.columns.list") {
				all = append(all, fmt.Sprint(text(n), n.P["detail"]))
			}
		}
		return strings.Join(all, "\n")
	}
	want := func(name, got string, words ...string) {
		t.Helper()
		for _, w := range words {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in %s", name, w, got)
			}
		}
	}
	want("reading", drawn(m), "No Crunch run is on in work.", "New run…", "Reading earlier runs")
	m.CrunchPage.EarlierOf = 7
	want("none", drawn(m), "None yet.")
	m.CrunchPage.EarlierErr = errors.New("down")
	want("failed", drawn(m), "They could not be read: down")
	m.CrunchPage.EarlierErr = nil
	m.CrunchPage.Earlier = []model.CrunchEarlier{{UID: "e1", Ref: "work#e1", Flags: model.CrunchFlags{Label: "bug"}, Issues: map[model.CrunchStage]int{model.CrunchClosed: 3, model.CrunchHanded: 1}}, {UID: "e2", Ref: "work#e2"}}
	m.CrunchRuns = []model.CrunchRun{{IssueUID: "r8", ProjectID: 8, Project: "play", State: model.CrunchRunning, Questions: []model.CrunchQuestion{{ID: "Q1", State: model.CrunchWaiting}}}}
	want("rows", drawn(m), "label bug", "3 closed, 1 handed over", "nothing was worked", "Runs in other Projects", "play", "1 question for you.")
	if got := pickerNodes(t, m)[view.CrunchPageListID].P["selected"]; got != view.CrunchPageListID+".r8" {
		t.Errorf("selected %v", got)
	}
}
