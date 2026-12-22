#!/bin/sh
# One CI leg per hosted job. A leg that passed for a tree under a CI definition is recorded as the remote ref
#   refs/ci/ok/<definition>/<tree>/<leg>
# and the same leg on the same tree and definition then ends green without running.
#
#   leg.sh id                 prints <definition>/<tree> of the checked-out commit
#   leg.sh hit <leg>          writes hit=true|false to $GITHUB_OUTPUT (stdout when unset); always exits 0
#   leg.sh all                writes all=true|false: whether every leg of legs.json has a recorded pass, from one ls-remote; always exits 0
#   leg.sh mark <leg> [mode]  records a pass (pushes the ref at HEAD); mode is full or affected, with CI_MODES only
#   leg.sh require            exits 1, naming the legs without a recorded pass, unless every leg of legs.json has one
#   leg.sh prune              deletes the pass refs whose commit is older than 30 days
#   leg.sh run <leg>          runs the leg's argv from legs.json
#
# definition = sha256 of `git ls-files -s .github`; tree = the tree actually checked out (a pull request's merge commit).
# A leg that does not run every test on a pull request (CI_MODES set) is recorded as <leg>.full or <leg>.affected-<base>;
# a push to a branch hits only <leg>.full, and a pull request also hits <leg>.affected-<its base> (CI_BASE_SHA).
set -eu

here=$(cd "$(dirname "$0")" && pwd)
cmd=${1:-}
leg=$(printf %s "${2:-}" | sed 's,/,of,g')

tree=$(git rev-parse 'HEAD^{tree}')
definition=$(git ls-files -s .github | sha256sum | cut -d' ' -f1)
prefix=refs/ci/ok/$definition/$tree

# Reads need no credentials on a public repository; a token, when the job has one, makes a private one work too.
auth() {
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		printf 'AUTHORIZATION: basic %s' "$(printf 'x-access-token:%s' "$GITHUB_TOKEN" | base64 | tr -d '\n')"
	fi
}
gitr() {
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		git -c "http.extraheader=$(auth)" "$@"
	else
		git "$@"
	fi
}
has() {
	[ -n "$(gitr ls-remote origin "$prefix/$1")" ]
}
# The refs a leg's pass can be read from in this event.
accepted() {
	if [ -z "${CI_MODES:-}" ]; then
		printf '%s\n' "$1"
	elif [ "${GITHUB_EVENT_NAME:-}" = pull_request ] && [ -n "${CI_BASE_SHA:-}" ]; then
		printf '%s\n' "$1.full" "$1.affected-$(printf %s "$CI_BASE_SHA" | cut -c1-10)"
	else
		printf '%s\n' "$1.full"
	fi
}
passed() {
	for ref in $(accepted "$1"); do
		if has "$ref"; then return 0; fi
	done
	return 1
}
names() {
	sed -n 's/.*"name": *"\([^"]*\)".*/\1/p' "$here/legs.json"
}

case "$cmd" in
id)
	printf '%s/%s\n' "$definition" "$tree"
	;;
hit)
	if passed "$leg"; then
		echo "CI pass found for tree $(printf %s "$tree" | cut -c1-10), leg $leg: nothing to run."
		echo hit=true >>"${GITHUB_OUTPUT:-/dev/stdout}"
	else
		echo hit=false >>"${GITHUB_OUTPUT:-/dev/stdout}"
	fi
	;;
all)
	found=$(gitr ls-remote origin "$prefix/*" 2>/dev/null | cut -f2 || true)
	for l in $(names); do
		ok=
		for ref in $(accepted "$l"); do
			if printf '%s\n' "$found" | grep -qxF "$prefix/$ref"; then ok=1; fi
		done
		if [ -z "$ok" ]; then
			echo all=false >>"${GITHUB_OUTPUT:-/dev/stdout}"
			exit 0
		fi
	done
	echo "CI pass found for tree $(printf %s "$tree" | cut -c1-10), every leg: nothing to run."
	echo all=true >>"${GITHUB_OUTPUT:-/dev/stdout}"
	;;
mark)
	ref=$prefix/$leg
	if [ -n "${CI_MODES:-}" ]; then
		mode=${3:-full}
		if [ "$mode" = affected ]; then mode=affected-$(printf %s "${CI_BASE_SHA:?}" | cut -c1-10); fi
		ref=$ref.$mode
	fi
	: "${GITHUB_REPOSITORY:?}"
	gitr push --force "${GITHUB_SERVER_URL:-https://github.com}/$GITHUB_REPOSITORY.git" "HEAD:$ref"
	echo "Recorded $ref"
	;;
require)
	missing=
	found=$(gitr ls-remote origin "$prefix/*" | cut -f2)
	for l in $(names); do
		if ! printf '%s\n' "$found" | grep -qxF "$prefix/$l"; then missing="${missing:+$missing, }$l"; fi
	done
	if [ -n "$missing" ]; then
		cat >&2 <<-EOF
			tree $(printf %s "$tree" | cut -c1-10) has no CI pass for: $missing
			Passes are deleted once their commit is 30 days old. To record them again, run CI on this ref:
			  gh workflow run ${CI_WORKFLOW:-<CI workflow>} --ref ${GITHUB_REF_NAME:-<tag>}
			and when it is green re-run this job, before the next daily prune.
		EOF
		exit 1
	fi
	echo "tree $(printf %s "$tree" | cut -c1-10) has a CI pass for every leg."
	;;
prune)
	# Only refs/ci/ok/ is fetched (commits without their trees), so no other ref can be listed for deletion.
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.extraheader GIT_CONFIG_VALUE_0=$(auth)
		export GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0
	fi
	# git fetch fails when a wildcard matches nothing.
	listed=$(git ls-remote origin 'refs/ci/ok/*')
	if [ -z "$listed" ]; then
		echo "No pass refs."
		exit 0
	fi
	git fetch --quiet --prune --no-tags --depth=1 --filter=tree:0 origin '+refs/ci/ok/*:refs/ci/ok/*'
	refs=$(git for-each-ref --format='%(committerdate:unix) %(refname)' refs/ci/ok/)
	old=$(printf '%s\n' "$refs" | awk -v cutoff=$(($(date +%s) - 30 * 86400)) 'NF == 2 && $1 < cutoff { print ":" $2 }')
	if [ -n "$old" ]; then printf '%s\n' "$old" | xargs -n 200 git push --quiet origin; fi
	echo "Deleted $(printf '%s' "$old" | grep -c . || true) of $(printf '%s' "$refs" | grep -c . || true) pass refs."
	;;
run)
	script=$(jq -r --arg leg "$2" '.[] | select(.name == $leg) | ((.env // {}) | to_entries[] | "export \(.key)=\(.value | @sh)"), "set -- \(.argv | map(@sh) | join(" "))"' "$here/legs.json")
	[ -n "$script" ] || { echo "leg.sh: no leg named $2 in legs.json" >&2; exit 2; }
	eval "$script"
	exec "$@"
	;;
*)
	echo "usage: leg.sh id | hit <leg> | all | mark <leg> [mode] | require | prune | run <leg>" >&2
	exit 2
	;;
esac
