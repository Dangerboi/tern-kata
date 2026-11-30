package model

import (
	"strings"

	"golang.org/x/mod/semver"
)

// Semver is version as semver, with the leading v, "" when it is no version. It reads every version tern-kata meets: Tern, the kata CLI, a kata release and the daemon ("0.9.26" and "v0.9.26-dev" both name one).
func Semver(version string) string {
	if v := "v" + strings.TrimPrefix(strings.TrimSpace(version), "v"); semver.IsValid(v) {
		return v
	}
	return ""
}

// BaseVersion is version reduced to its release, vMAJOR.MINOR.PATCH, with pre-release and build parts dropped, "" when it is no
// version. A kata built from source after a tag names itself by `git describe` (v0.24.0-3-gabc, v0.24.0-dirty); every kata
// feature gate counts such a build as the tag it grew from, so v0.24.0-3-gabc has what v0.24.0 has. Its twin for the kata CLI is
// ompext's compareToAutoFloor, which this package's import of ompext rules out sharing.
func BaseVersion(version string) string {
	v := Semver(version)
	if v == "" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSuffix(v, semver.Build(v)), semver.Prerelease(v))
}

// TernAtLeast reports whether a Tern of this version is at least floor, a semver with a leading v. A pre-release is older than its
// release, and a version that cannot be read is not at least anything.
func TernAtLeast(version, floor string) bool {
	v := Semver(version)
	return v != "" && semver.Compare(v, floor) >= 0
}

// DaemonOlderThan reports whether a kata daemon of this version is known to be older than floor, a semver with a leading v. It is
// a "not at least" test that reads an unknown version as new: a daemon that has not answered yet is not refused for its age. The
// version counts by its BaseVersion, so a build after floor's tag (v0.24.0-3-gabc) is not older than floor.
// The data layer's atLeast and daemonAtLeast read an unknown version the other way, as old, since they switch a feature on only
// when the daemon has said it has it.
func DaemonOlderThan(version, floor string) bool {
	v := BaseVersion(version)
	return v != "" && semver.Compare(v, floor) < 0
}
