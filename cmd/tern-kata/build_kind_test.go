package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestBuildKind(t *testing.T) {
	for _, tc := range []struct {
		name, release, build, kind string
		selfUpdate                 bool
	}{
		{"release", "v0.9.0", "v0.9.0", buildRelease, true},
		{"go install", "", "v0.9.0", buildGoInstall, false},
		{"go install at a dirty tag", "", "v0.9.0+dirty", buildGoInstall, false},
		{"plain go build", "", "dev", buildDevelopment, false},
		{"dev-install stamp", "v0.9.0-4-g1a2b3c4-dev", "v0.9.0-4-g1a2b3c4-dev", buildDevelopment, true},
		{"stamp that is not semver", "abc1234-dev", "abc1234-dev", buildDevelopment, false},
	} {
		kind, selfUpdate := buildKind(tc.release, tc.build)
		if kind != tc.kind || selfUpdate != tc.selfUpdate {
			t.Errorf("%s: buildKind(%q, %q) = %q, %v; want %q, %v", tc.name, tc.release, tc.build, kind, selfUpdate, tc.kind, tc.selfUpdate)
		}
	}
}

func TestPrintInfoVersionJSON(t *testing.T) {
	defer func(old string) { version = old }(version)
	version = "v0.9.0"
	var plain, js bytes.Buffer
	if _, err := printInfo(LaunchPlan{Version: "v0.9.0"}, &plain); err != nil || plain.String() != "tern-kata v0.9.0\n" {
		t.Errorf("plain = %q, %v", plain.String(), err)
	}
	if _, err := printInfo(LaunchPlan{Version: "v0.9.0", VersionJSON: true}, &js); err != nil {
		t.Fatal(err)
	}
	want := `{"name":"tern-kata","version":"v0.9.0","build":"release","self_update":true}` + "\n"
	if js.String() != want {
		t.Errorf("json = %q, want %q", js.String(), want)
	}
}

func TestPrintInfoVersionJSONOfAGoInstall(t *testing.T) {
	defer func(old string) { version = old }(version)
	version = "" // no linker version: the module's own version is all plan.Version holds
	var js bytes.Buffer
	if _, err := printInfo(LaunchPlan{Version: "v0.23.0", VersionJSON: true}, &js); err != nil {
		t.Fatal(err)
	}
	want := `{"name":"tern-kata","version":"v0.23.0","build":"go-install","self_update":false}` + "\n"
	if js.String() != want {
		t.Errorf("json = %q, want %q", js.String(), want)
	}
}

func TestPlanLaunchVersionJSONOnlyBesideTopLevelVersion(t *testing.T) {
	for args, want := range map[string]bool{
		"--version --json":        true,
		"--json --version":        true,
		"--version":               false,
		"update --version --json": false,
		"update --json":           false,
	} {
		plan, err := PlanLaunch(strings.Fields(args), lookupFrom(nil), "1.2.3")
		if err != nil {
			continue
		}
		if plan.VersionJSON != want {
			t.Errorf("PlanLaunch(%q).VersionJSON = %v, want %v", args, plan.VersionJSON, want)
		}
	}
	if _, err := PlanLaunch([]string{"update", "--json"}, lookupFrom(nil), "1.2.3"); err == nil {
		t.Error("update --json must stay refused")
	}
}
