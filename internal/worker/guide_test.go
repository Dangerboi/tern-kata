package worker

import "testing"

func TestGuideDaemonCountsABuildAfterTheFloorTag(t *testing.T) {
	for version, want := range map[string]bool{
		"v0.24.0-3-gabc": true, "v0.24.0-dirty": true, "v0.24.0": true, "v0.23.2-5-gabc": false, "": false,
	} {
		if got := guideDaemon(version); got != want {
			t.Errorf("guideDaemon(%q) = %t, want %t", version, got, want)
		}
	}
}
