package model

import "testing"

func TestDaemonOlderThanCountsABuildAfterATagAsThatTag(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"v0.25.0-3-gabc", false},
		{"v0.25.0-dirty", false},
		{"v0.25.0", false},
		{"v0.24.2-5-gabc", true},
		{"", false},
		{"dev", false},
	} {
		if got := DaemonOlderThan(c.version, "v0.25.0"); got != c.want {
			t.Errorf("DaemonOlderThan(%q, v0.25.0) = %t, want %t", c.version, got, c.want)
		}
	}
}

func TestTernTooOldBelowTheMinimum(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"0.9.55", true},
		{"v0.9.66", true},
		{"1.0.1", true},
		{"1.0.2-rc.1", true},
		{"1.0.2", false},
		{"v1.0.3", false},
		{"1.1.0", false},
		{"dev", false},
		{"", false},
	} {
		if got := TernTooOld(c.version); got != c.want {
			t.Errorf("TernTooOld(%q) = %t, want %t", c.version, got, c.want)
		}
	}
}
