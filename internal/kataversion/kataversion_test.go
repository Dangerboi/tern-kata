package kataversion

import "testing"

func TestBaseDropsPreReleaseAndBuild(t *testing.T) {
	for in, want := range map[string]string{
		"0.24.0":               "v0.24.0",
		"v0.24.0-3-gabc-dirty": "v0.24.0",
		"v0.24.0-dirty":        "v0.24.0",
		"v0.24.0-rc.1+build.5": "v0.24.0",
		"v0.23.2-5-gabc":       "v0.23.2",
		"dev":                  "",
		"":                     "",
	} {
		if got := Base(in); got != want {
			t.Errorf("Base(%q) = %q, want %q", in, got, want)
		}
	}
}
