// Package kataversion reads the versions tern-kata meets and holds the one rule every kata feature gate follows: a pre-release or
// a build after a tag counts as that release. A kata built from source names itself by `git describe` (v0.24.0-3-gabc,
// v0.24.0-dirty), so it has what v0.24.0 has, and v0.24.0-rc.1 counts as v0.24.0. Every gate on a kata daemon or CLI version
// compares Base, never the full version. It imports nothing of tern-kata, so the model, data, worker and ompext packages share it.
package kataversion

import (
	"strings"

	"golang.org/x/mod/semver"
)

// Semver is version as semver, with the leading v, "" when it is no version. It only normalises the string and keeps any pre-release
// and build; it is not the kata rule (Base is the rule; AtLeast and Newer apply it). It reads every version tern-kata meets, Tern's included (whose
// comparison keeps the pre-release: model.TernAtLeast), the kata CLI, a kata release and the daemon ("0.9.26" and "v0.9.26-dev"
// both name one).
func Semver(version string) string {
	if v := "v" + strings.TrimPrefix(strings.TrimSpace(version), "v"); semver.IsValid(v) {
		return v
	}
	return ""
}

// Base is version reduced to its release, vMAJOR.MINOR.PATCH, with pre-release and build parts dropped, "" when it is no
// version. Compare it, not the full version, against a kata feature floor.
func Base(version string) string {
	v := Semver(version)
	if v == "" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSuffix(v, semver.Build(v)), semver.Prerelease(v))
}

// Newer reports whether kata version a is a later release than b, by Base: a build after a tag is neither newer nor older than the
// tag. It is false when either cannot be read.
func Newer(a, b string) bool {
	ba, bb := Base(a), Base(b)
	return ba != "" && bb != "" && semver.Compare(ba, bb) > 0
}

// AtLeast reports whether a kata version counts as floor or later, floor a semver with a leading v: it compares Base, so a build
// after floor's tag (v0.24.0-3-gabc) is at least floor. A version that cannot be read is not at least anything.
func AtLeast(version, floor string) bool {
	base := Base(version)
	return base != "" && semver.Compare(base, floor) >= 0
}
