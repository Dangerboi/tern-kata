package model

import (
	"testing"
	"time"
)

func TestTheSpokeDetailListsTheHubsErrorsWithTheirHintsRightBeforeLastError(t *testing.T) {
	spoke := FederationSpoke{ProjectName: "acme", HasLastError: true, LastError: "sync failed", HubErrors: []FederationHubError{
		{Code: "forbidden", Message: "token lacks push", Hint: "widen the token's scope"},
		{Code: "rate_limited", Message: "slow down"},
	}}
	rows := spoke.DetailRows(PaneCalendar{}, time.Time{})
	n := len(rows)
	want := []FactRow{
		{Value: "Hub forbidden: token lacks push", Tone: FactError},
		{Value: "widen the token's scope", Tone: FactMuted},
		{Value: "Hub rate_limited: slow down", Tone: FactError},
	}
	for i, w := range want {
		if rows[n-4+i] != w {
			t.Errorf("row %d from the end is %+v, want %+v", 4-i, rows[n-4+i], w)
		}
	}
	if rows[n-1].Key != "Last error" {
		t.Errorf("last row %+v, want Last error", rows[n-1])
	}
	for _, r := range (FederationSpoke{ProjectName: "acme"}).DetailRows(PaneCalendar{}, time.Time{}) {
		if r.Tone == FactError || r.Tone == FactMuted {
			t.Errorf("a spoke without hub errors has the row %+v", r)
		}
	}
}
