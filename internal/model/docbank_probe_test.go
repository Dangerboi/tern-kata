package model

import (
	"errors"
	"slices"
	"testing"
)

func TestConfigPageAsksTheDocbankProbeApartFromTheRowsAndShowsItsAnswerOnTheDocbankRow(t *testing.T) {
	m, cmds := enterConfig(Model{})
	var load LoadConfigFiles
	var probe LoadDocbankProbe
	for _, c := range cmds {
		switch c := c.(type) {
		case LoadConfigFiles:
			load = c
		case LoadDocbankProbe:
			probe = c
		}
	}
	rows := []ConfigFile{{Key: ConfigLanes}, {Key: ConfigDocbank, Summary: "On this machine"}}
	m, _, _ = updateConfig(m, ConfigFilesLoaded{Request: load.Request, Files: rows})
	if m.ConfigPage.Loading || m.ConfigPage.Files[1].Probe != "" {
		t.Fatalf("rows %+v: the Page must list before the probe answers, with no probe line", m.ConfigPage.Files)
	}
	m, _, _ = updateConfig(m, DocbankProbeLoaded{Request: probe.Request, Line: "Docbank is not reachable"})
	if got := m.ConfigPage.Files[1]; got.Probe != "Docbank is not reachable" || got.Summary != "On this machine" {
		t.Errorf("docbank row %+v, want the probe line beside the unchanged summary", got)
	}
	m, _, _ = updateConfig(m, ConfigFilesLoaded{Request: load.Request + 1, Files: rows})
	m, _, _ = updateConfig(m, DocbankProbeLoaded{Request: probe.Request - 1, Line: "stale"})
	if m.ConfigPage.probe != "Docbank is not reachable" {
		t.Errorf("probe %q, want the stale answer dropped", m.ConfigPage.probe)
	}
}

// askedConfig enters the Page and returns it with the numbers of its two reads.
func askedConfig(t *testing.T) (Model, int64, int64) {
	t.Helper()
	m, cmds := enterConfig(Model{})
	var load LoadConfigFiles
	var probe LoadDocbankProbe
	for _, c := range cmds {
		switch c := c.(type) {
		case LoadConfigFiles:
			load = c
		case LoadDocbankProbe:
			probe = c
		}
	}
	return m, load.Request, probe.Request
}

func TestDocbankProbeAnsweringBeforeTheRowsMakesNoRowAndLandsOnTheDocbankRowWhenTheyCome(t *testing.T) {
	m, load, probe := askedConfig(t)
	m, _, _ = updateConfig(m, DocbankProbeLoaded{Request: probe, Line: "Docbank is not reachable"})
	if len(m.ConfigPage.Files) != 0 {
		t.Fatalf("rows %+v: a probe answer alone must not list anything", m.ConfigPage.Files)
	}
	m.Embeddings.Read = true
	m, _, _ = updateConfig(m, ConfigFilesLoaded{Request: load, Files: []ConfigFile{{Key: ConfigLanes}, {Key: ConfigDocbank}}})
	if m.ConfigPage.Cursor != 0 || m.SelectedConfigFile().Key != ConfigLanes {
		t.Errorf("cursor %d on %+v, want the first row", m.ConfigPage.Cursor, m.SelectedConfigFile())
	}
	var docbank *ConfigFile
	for i := range m.ConfigPage.Files {
		if m.ConfigPage.Files[i].Key == ConfigDocbank {
			docbank = &m.ConfigPage.Files[i]
		}
	}
	if docbank == nil || docbank.Probe != "Docbank is not reachable" {
		t.Errorf("rows %+v, want the Docbank row to carry the early answer", m.ConfigPage.Files)
	}
}

func TestDocbankProbeAnsweringAfterAFailedRowReadLeavesNoRow(t *testing.T) {
	m, load, probe := askedConfig(t)
	m.Embeddings.Read = true
	m, _, _ = updateConfig(m, ConfigFilesLoaded{Request: load, Err: errors.New("cannot read")})
	m, _, _ = updateConfig(m, DocbankProbeLoaded{Request: probe, Line: "Docbank is not reachable"})
	if len(m.ConfigPage.Files) != 0 || m.SelectedConfigFile() != nil {
		t.Errorf("rows %+v, selected %+v, want none after a failed read", m.ConfigPage.Files, m.SelectedConfigFile())
	}
}

func TestDocbankSwitchClearsTheProbeLineAndAsksAgainOnlyOnTheConfigPage(t *testing.T) {
	m, load, probe := askedConfig(t)
	m, _, _ = updateConfig(m, ConfigFilesLoaded{Request: load, Files: []ConfigFile{{Key: ConfigDocbank}}})
	m, _, _ = updateConfig(m, DocbankProbeLoaded{Request: probe, Line: "Docbank is not reachable"})
	m.Page, m.ConfigPage.Switching = PageConfig, true
	m, cmds, _ := updateConfig(m, DocbankSwitched{})
	if m.ConfigPage.Files[0].Probe != "" || m.ConfigPage.probe != "" {
		t.Errorf("probe line %q kept after a successful switch", m.ConfigPage.Files[0].Probe)
	}
	if !slices.ContainsFunc(cmds, func(c Cmd) bool { _, ok := c.(LoadDocbankProbe); return ok }) {
		t.Errorf("commands %+v: the Config Page must ask the probe again", cmds)
	}

	m, _, _ = updateConfig(m, DocbankProbeLoaded{Request: probe + 1, Line: "x"})
	m.Page, m.ConfigPage.Switching = PageIssues, true
	_, cmds, _ = updateConfig(m, DocbankSwitched{})
	if slices.ContainsFunc(cmds, func(c Cmd) bool { _, ok := c.(LoadDocbankProbe); return ok }) {
		t.Errorf("commands %+v: no probe is asked while the Page is not shown", cmds)
	}
}
