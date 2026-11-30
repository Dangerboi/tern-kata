package data

import "testing"

func TestAtLeastCountsABuildAfterATagAsThatTag(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"v0.24.0", true},
		{"v0.24.0-3-gabc", true},
		{"v0.24.0-3-gabc-dirty", true},
		{"v0.24.0-dirty", true},
		{"v0.24.0-rc.1", true},
		{"v0.24.1", true},
		{"v0.23.2-5-gabc", false},
		{"v0.23.0", false},
		{"", false},
		{"dev", false},
	} {
		client := &Client{version: c.version}
		if got := client.atLeast("v0.24.0"); got != c.want {
			t.Errorf("atLeast(v0.24.0) of %q = %t, want %t", c.version, got, c.want)
		}
	}
}
