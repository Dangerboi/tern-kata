#!/bin/sh
# Runs one group of test-groups.json, or only lists its tests when the second argument is `list`.
#
#   test-group.sh <group> [list]
#
# A group with a package and prefixes runs the top-level tests of that package named Test<prefix>...; a group with a package
# alone runs the package. The group without a package (rest) runs every package no group names, then in each package that groups
# split by prefix every test no group lists (go test -skip), and bun test of the omp extension. It first runs check-legs.sh.
set -eu
cd "$(dirname "$0")/../.."
file=.github/ci/test-groups.json
group=${1:?usage: test-group.sh <group> [list]}
mode=${2:-run}
export CGO_ENABLED=0

# A re-run asks whether the tests pass now, so it takes no result from the restored build cache.
fresh=
if [ "${GITHUB_RUN_ATTEMPT:-1}" -gt 1 ]; then fresh=-count=1; fi

gt() {
	if [ "$mode" = list ]; then go test -list . "$@"; else go test $fresh "$@"; fi
}

spec=$(jq -c --arg g "$group" '.groups[] | select(.name == $g)' "$file")
[ -n "$spec" ] || { echo "test-group.sh: no group named $group in test-groups.json" >&2; exit 2; }
pkg=$(printf '%s' "$spec" | jq -r '.pkg // empty')

if [ -n "$pkg" ]; then
	prefixes=$(printf '%s' "$spec" | jq -r '(.prefixes // []) | join("|")')
	if [ -n "$prefixes" ]; then
		gt "$pkg" -run "^Test(?:$prefixes)"
	else
		gt "$pkg"
	fi
	exit
fi

sh .github/ci/check-legs.sh

status=0
named=$(mktemp)
trap 'rm -f "$named"' EXIT
go list $(jq -r '[.groups[] | select(.pkg) | .pkg] | unique[]' "$file") >"$named"
# Two commands, so a failing go list fails the job instead of leaving nothing to test.
all=$(go list ./...)
rest=$(printf '%s\n' "$all" | grep -vxFf "$named" || true)
if [ -n "$rest" ]; then
	# shellcheck disable=SC2086
	gt $rest || status=1
fi
for p in $(jq -r '[.groups[] | select(.prefixes) | .pkg] | unique[]' "$file"); do
	all=$(jq -r --arg p "$p" '[.groups[] | select(.pkg == $p) | .prefixes[]?] | join("|")' "$file")
	gt "$p" -skip "^Test(?:$all)" || status=1
done
if [ "$mode" != list ]; then
	bun test internal/data/ompext internal/data/piext internal/data/claudeplugin || status=1
fi
exit "$status"
