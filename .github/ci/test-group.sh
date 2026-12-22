#!/bin/sh
# Runs one group of test-groups.json, or only lists its tests when the second argument is `list`.
#
#   test-group.sh <group> [list]
#
# A group with a package and prefixes runs the top-level tests of that package named Test<prefix>...; a group with a package
# alone runs the package. The group without a package (rest) runs every package no group names, then in each package that groups
# split by prefix every test no group lists (go test -skip), and bun test of the omp extension. It first fails unless the
# groups of test-groups.json, the test- legs of legs.json and the test matrix of ci.yml name the same set, and likewise the
# static- legs and the static matrix: a group or part that one list lacks would otherwise stop running without a failure.
set -eu
cd "$(dirname "$0")/../.."
file=.github/ci/test-groups.json
group=${1:?usage: test-group.sh <group> [list]}
mode=${2:-run}
export CGO_ENABLED=0

gt() {
	if [ "$mode" = list ]; then go test -list . "$@"; else go test "$@"; fi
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

same() { # same <what> <names> <names>
	a=$(printf '%s\n' "$2" | sort)
	b=$(printf '%s\n' "$3" | sort)
	[ "$a" = "$b" ] || { printf 'test-group.sh: %s differ:\n%s\n--- against\n%s\n' "$1" "$a" "$b" >&2; exit 1; }
}
groups=$(jq -er '.groups[].name' "$file")
legs=$(jq -er '.[]' .github/ci/legs.json)
ci=.github/workflows/ci.yml
same "the groups of test-groups.json and the test- legs of legs.json" "$groups" "$(printf '%s\n' "$legs" | sed -n 's/^test-//p')"
same "the groups of test-groups.json and the test matrix of ci.yml" "$groups" "$(sed -n 's/^ *- {group: \([^,]*\),.*/\1/p' "$ci")"
same "the static- legs of legs.json and the static matrix of ci.yml" "$(printf '%s\n' "$legs" | sed -n 's/^static-//p')" \
	"$(sed -n 's/^ *part: \[\(.*\)\]$/\1/p' "$ci" | tr -d ' ' | tr ',' '\n')"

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
	bun test internal/data/ompext || status=1
fi
exit "$status"
