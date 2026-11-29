package model

import (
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
