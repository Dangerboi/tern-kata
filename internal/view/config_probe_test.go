package view_test

import (
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// configRows is the Config Page with its rows read and, when probe is not "", the Docbank probe answered.
func configRows(t *testing.T, probe string) shown {
	t.Helper()
	m := browsing()
	m, cmds := model.Update(m, model.KeyMsg{Chord: "shift+k"})
	if m.Page != model.PageConfig {
		t.Fatalf("page %v, want the Config Page", m.Page)
	}
	var load model.LoadConfigFiles
	var ask model.LoadDocbankProbe
	for _, c := range cmds {
		switch c := c.(type) {
		case model.LoadConfigFiles:
			load = c
		case model.LoadDocbankProbe:
			ask = c
		}
	}
	m = apply(m, model.ConfigFilesLoaded{Request: load.Request, Folder: "/cfg", Files: []model.ConfigFile{
		{Key: model.ConfigFilters, Title: "Filters", Summary: "Filter settings"},
		{Key: model.ConfigDocbank, Title: "Docbank", Summary: "On this machine"},
	}})
	if probe != "" {
		m = apply(m, model.DocbankProbeLoaded{Request: ask.Request, Line: probe})
	}
	return render(t, m)
}

func probeNodes(nodes shown) []string {
	var found []string
	for id := range nodes {
		if strings.HasSuffix(id, ".probe") {
			found = append(found, id)
		}
	}
	return found
}

func TestConfigPageShowsTheDocbankProbeUnderItsRow(t *testing.T) {
	nodes := configRows(t, "Docbank is not reachable")
	found := probeNodes(nodes)
	if len(found) != 1 || !strings.Contains(found[0], "docbank") || text(nodes[found[0]]) != "Docbank is not reachable" {
		t.Fatalf("probe nodes %v, want the one probe line on the Docbank row", found)
	}
}

func TestConfigPageDrawsNoProbeLineWithoutAProbe(t *testing.T) {
	if found := probeNodes(configRows(t, "")); len(found) != 0 {
		t.Fatalf("probe nodes %v, want none", found)
	}
}
