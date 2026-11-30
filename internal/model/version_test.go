package model

import "testing"

func TestDaemonOlderThanCountsABuildAfterATagAsThatTag(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"v0.24.0-3-gabc", false},
		{"v0.24.0-dirty", false},
		{"v0.24.0", false},
		{"v0.23.2-5-gabc", true},
		{"", false},
		{"dev", false},
	} {
		if got := DaemonOlderThan(c.version, "v0.24.0"); got != c.want {
			t.Errorf("DaemonOlderThan(%q, v0.24.0) = %t, want %t", c.version, got, c.want)
		}
	}
}
