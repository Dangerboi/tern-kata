package model

import "testing"

func TestBaseVersionDropsPreReleaseAndBuild(t *testing.T) {
	for in, want := range map[string]string{
		"0.24.0":               "v0.24.0",
		"v0.24.0-3-gabc-dirty": "v0.24.0",
		"v0.24.0-dirty":        "v0.24.0",
		"v0.24.0-rc.1+build.5": "v0.24.0",
		"v0.23.2-5-gabc":       "v0.23.2",
		"dev":                  "",
		"":                     "",
	} {
		if got := BaseVersion(in); got != want {
			t.Errorf("BaseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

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
