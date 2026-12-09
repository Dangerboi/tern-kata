package model

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/cronjob"
)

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

func TestCostWordsWritesMicrosExactlyWithTwoDecimalsAtLeast(t *testing.T) {
	micros := func(n int64) *int64 { return &n }
	for _, tc := range []struct {
		u    *cronjob.RunUsage
		want string
	}{
		{&cronjob.RunUsage{CostMicros: micros(41250), Currency: "USD"}, "0.04125 USD"},
		{&cronjob.RunUsage{CostMicros: micros(1000000), Currency: "USD"}, "1.00 USD"},
		{&cronjob.RunUsage{CostMicros: micros(0), Currency: "USD"}, "0.00 USD"},
		{&cronjob.RunUsage{CostMicros: micros(1), Currency: "EUR"}, "0.000001 EUR"},
		{&cronjob.RunUsage{CostMicros: micros(2500000)}, "2.50"},
		{&cronjob.RunUsage{Model: "m"}, ""},
	} {
		if got := costWords(tc.u); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.u, got, tc.want)
		}
	}
}
