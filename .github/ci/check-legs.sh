#!/bin/sh
# Fails unless the groups of test-groups.json, the test- legs of legs.json and the test matrix of ci.yml name the same set,
# and likewise the static- legs, the static matrix and the parts of scripts/check.sh: a group or part that one list lacks
# would otherwise stop running without a failure. Both `test rest` and `static rest` run it, so neither can be dropped with it.
set -eu
cd "$(dirname "$0")/../.."
ci=.github/workflows/ci.yml

same() { # same <what> <names> <names>
	a=$(printf '%s\n' "$2" | sort)
	b=$(printf '%s\n' "$3" | sort)
	[ "$a" = "$b" ] || { printf 'check-legs.sh: %s differ:\n%s\n--- against\n%s\n' "$1" "$a" "$b" >&2; exit 1; }
}
groups=$(jq -er '.groups[].name' .github/ci/test-groups.json)
legs=$(jq -er '.[]' .github/ci/legs.json)
static=$(printf '%s\n' "$legs" | sed -n 's/^static-//p')
same "the groups of test-groups.json and the test- legs of legs.json" "$groups" "$(printf '%s\n' "$legs" | sed -n 's/^test-//p')"
same "the groups of test-groups.json and the test matrix of ci.yml" "$groups" "$(sed -n 's/^ *- {group: \([^,]*\),.*/\1/p' "$ci")"
same "the static- legs of legs.json and the static matrix of ci.yml" "$static" \
	"$(sed -n 's/^ *part: \[\(.*\)\]$/\1/p' "$ci" | tr -d ' ' | tr ',' '\n')"
same "the static- legs of legs.json and the parts scripts/check.sh accepts" "$static" \
	"$(sed -n 's/^ *case \${2:-all} in all|\([^)]*\)).*/\1/p' scripts/check.sh | tr '|' '\n')"
same "the static- legs of legs.json and the parts scripts/check.sh runs checks for" "$static" \
	"$(sed -n 's/.*\$part == all || \$part == \([a-z-]*\) .*/\1/p' scripts/check.sh)"
