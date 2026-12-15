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

func TestTernTooOldBelowTheMinimum(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"0.9.38", true},
		{"v0.9.54", true},
		{"0.9.45", true},
		{"0.9.55-rc.1", true},
		{"0.9.55", false},
		{"0.9.56", false},
		{"0.10.0", false},
		{"dev", false},
		{"", false},
	} {
		if got := TernTooOld(c.version); got != c.want {
			t.Errorf("TernTooOld(%q) = %t, want %t", c.version, got, c.want)
		}
	}
}
