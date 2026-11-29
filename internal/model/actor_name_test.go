package model

import (
	"strings"
	"testing"
	"time"
)

const federatedID = "0123abcd-0123-4abc-8abc-0123456789ab"

func TestActorName(t *testing.T) {
	for _, c := range []struct{ stored, want string }{
		{"alice", "alice"},
		{"alice [member:" + federatedID + "; enrollment:" + federatedID + "]", "alice"},
		{"ci [service-account:" + federatedID + "; token:" + federatedID + "]", "ci"},
		{"alice [member:short; enrollment:short]", "alice [member:short; enrollment:short]"},
		{"alice [member:" + federatedID + "; enrollment:" + federatedID + "] x", "alice [member:" + federatedID + "; enrollment:" + federatedID + "] x"},
		{"", ""},
	} {
		if got := ActorName(c.stored); got != c.want {
			t.Errorf("ActorName(%q) = %q, want %q", c.stored, got, c.want)
		}
	}
}

func TestOwnerTextShowsActorName(t *testing.T) {
	owner := "alice [member:" + federatedID + "; enrollment:" + federatedID + "]"
	if got := (Model{}).OwnerText(&owner, nil, time.Time{}).Name; got != "alice" {
		t.Errorf("owner name = %q, want alice", got)
	}
}

func TestHistoryLinesShowActorNames(t *testing.T) {
	stored := "alice [member:" + federatedID + "; enrollment:" + federatedID + "]"
	for _, tt := range []struct{ event, payload, want string }{
		{"issue.assigned", `{"owner":"` + stored + `"}`, "to alice"},
		{"issue.assignment_renewed", `{"owner":"` + stored + `","assignment_expires_on":"2026-12-01"}`, "renewed assignment for alice until 2026-12-01"},
		{"issue.assignment_expired", `{"previous_owner":"` + stored + `","assignment_expires_on":"2026-12-01"}`, "assignment for alice expired at 2026-12-01"},
	} {
		row := HistoryRowOf(Model{}, Event{UID: "e", Type: tt.event, Actor: stored, Payload: tt.payload})
		if row.Author != "alice" || !strings.Contains(row.History.Verb+" "+row.History.Object, tt.want) || strings.Contains(row.History.Verb+row.History.Object, "member:") {
			t.Errorf("%s: author %q sentence %+v, want %q without the suffix", tt.event, row.Author, row.History, tt.want)
		}
	}
}

func TestSpokeDetailShowsTheActorName(t *testing.T) {
	spoke := FederationSpoke{BoundActor: "alice [member:" + federatedID + "; enrollment:" + federatedID + "]"}
	for _, row := range spoke.DetailRows(PaneCalendar{}, time.Time{}) {
		if row.Key == "Actor" {
			if row.Value != "alice" {
				t.Errorf("Actor row = %q, want alice", row.Value)
			}
			return
		}
	}
	t.Error("the spoke detail has no Actor row")
}
