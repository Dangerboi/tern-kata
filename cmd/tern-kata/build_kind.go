package main

import (
	"strings"

	"golang.org/x/mod/semver"
)

// Build kinds `tern-kata --version --json` reports.
const (
	buildRelease     = "release"
	buildGoInstall   = "go-install"
	buildDevelopment = "development"
)

// buildKind classifies this binary from the version the linker stamped (release, empty when none) and buildVersion's answer
// (build). selfUpdate says whether `tern-kata update` would try to replace it: a release build and a dev-install build (a "-dev"
// stamp, which update replaces with a release on purpose) yes; a go install build and an unstamped or non-semver build no.
func buildKind(release, build string) (kind string, selfUpdate bool) {
	if release == "" {
		if build != "dev" {
			return buildGoInstall, false
		}
		return buildDevelopment, false
	}
	if !semver.IsValid(release) {
		return buildDevelopment, false
	}
	if strings.HasSuffix(release, "-dev") {
		return buildDevelopment, true
	}
	return buildRelease, true
}
