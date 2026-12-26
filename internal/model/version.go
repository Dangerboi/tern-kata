package model

import (
	"golang.org/x/mod/semver"

	"github.com/Dangerboi/tern-kata/internal/kataversion"
)

// DaemonOlderThan reports whether a kata daemon of this version is known to be older than floor, a semver with a leading v. It is
// a "not at least" test that reads an unknown version as new: a daemon that has not answered yet is not refused for its age. The
// version counts by its kataversion.Base, so a build after floor's tag (v0.24.0-3-gabc) is not older than floor.
// The data layer's atLeast reads an unknown version the other way, as old, since it switches a feature on only
// when the daemon has said it has it.
func DaemonOlderThan(version, floor string) bool {
	return kataversion.Base(version) != "" && !kataversion.AtLeast(version, floor)
}

// MinTern is the oldest Tern the Pane runs in. An older one gets kata tui instead.
const MinTern = "v1.0.2"

// TernTooOld reports whether a Tern of this version (as the hello reply names it, "1.0.0") is older than MinTern. A version that
// cannot be read, a development build, is let through.
func TernTooOld(version string) bool {
	v := kataversion.Semver(version)
	return v != "" && semver.Compare(v, MinTern) < 0
}
