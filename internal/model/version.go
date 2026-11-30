package model

import (
	"golang.org/x/mod/semver"

	"github.com/Dangerboi/tern-kata/internal/kataversion"
)

// TernAtLeast reports whether a Tern of this version is at least floor, a semver with a leading v. A pre-release is older than its
// release, and a version that cannot be read is not at least anything.
func TernAtLeast(version, floor string) bool {
	v := kataversion.Semver(version)
	return v != "" && semver.Compare(v, floor) >= 0
}

// DaemonOlderThan reports whether a kata daemon of this version is known to be older than floor, a semver with a leading v. It is
// a "not at least" test that reads an unknown version as new: a daemon that has not answered yet is not refused for its age. The
// version counts by its kataversion.Base, so a build after floor's tag (v0.24.0-3-gabc) is not older than floor.
// The data layer's atLeast and daemonAtLeast read an unknown version the other way, as old, since they switch a feature on only
// when the daemon has said it has it.
func DaemonOlderThan(version, floor string) bool {
	return kataversion.Semver(version) != "" && !kataversion.AtLeast(version, floor)
}
