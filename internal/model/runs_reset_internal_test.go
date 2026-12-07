package model

import "testing"

func TestResettingTheRunsForAnotherProjectDiscardsALateStatsAnswer(t *testing.T) {
	m := Model{}
	late := m.Runs.stats.Ask()
	m = resetRuns(m, "B")
	next, _, _ := updateRuns(m, RunStatsLoaded{Request: late, ConsecutiveFailures: 3})
	if next.Runs.Stats != nil {
		t.Fatal("a stats answer for the old Project landed on the new one")
	}
	if !m.Runs.statsStale {
		t.Error("the new Project does not ask for its statistics")
	}
}
