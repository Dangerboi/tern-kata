package model

import "testing"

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
