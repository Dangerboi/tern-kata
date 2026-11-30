package main

import (
	"testing"

	"github.com/stencil-hq/tern-sdk/go/tern"
)

// A renderer that is not Tern opens each gate by listing its feature; Tern still opens them by version, and a client that
// does neither gets the fallbacks.
func TestClientGatesFromVersionOrFeatures(t *testing.T) {
	tests := map[string]struct {
		caps tern.Caps
		want gates
	}{
		"old Tern":                   {tern.Caps{Ver: "v0.9.20"}, gates{}},
		"current Tern":               {tern.Caps{Ver: "v0.9.40"}, gates{inPlaceBody: true, hidesMenuItems: true, sendsOutside: true}},
		"Herdr mod without features": {tern.Caps{Term: "herdr"}, gates{}},
		"Herdr mod with two features": {
			tern.Caps{Term: "herdr", Features: []string{featureHidesMenuItems, featureSendsOutside}},
			gates{hidesMenuItems: true, sendsOutside: true},
		},
		"Herdr mod drawing docs": {tern.Caps{Term: "herdr", Features: []string{featureInPlaceBody}}, gates{inPlaceBody: true}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := clientGates(tt.caps); got != tt.want {
				t.Fatalf("clientGates = %+v, want %+v", got, tt.want)
			}
		})
	}
}
