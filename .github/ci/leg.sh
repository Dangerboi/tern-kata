#!/bin/sh
# One CI leg per hosted job. A leg that passed for a tree under a CI definition is recorded as the remote ref
#   refs/ci/ok/<definition>/<tree>/<leg>
# and the same leg on the same tree and definition then ends green without running, unless the job was re-run by hand
# (the workflows then skip the lookup). The ref points at an empty commit dated
# when the pass was recorded, not at the tested commit: prune ages a pass from then, and GitHub can refuse a GITHUB_TOKEN
# push of a commit whose workflow files match no branch tip (an old release tag).
#
#   leg.sh hit <leg>          writes hit=true|false to $GITHUB_OUTPUT (stdout when unset); always exits 0
#   leg.sh all                writes all=true|false: whether every leg of legs.json has a recorded pass, from one ls-remote; always exits 0
#   leg.sh mark <leg>         records a pass
#                             (a push that keeps failing only warns: a missing pass costs a re-run)
#   leg.sh require            exits 1, naming the legs without a recorded pass, unless every leg of legs.json has one
#   leg.sh prune              deletes the pass refs recorded over 30 days ago
#
# definition = sha256 of `git ls-files -s .github`; tree = the tree actually checked out (a pull request's merge commit).
set -eu

here=$(cd "$(dirname "$0")" && pwd)
cmd=${1:-}
leg=${2:-}

tree=$(git rev-parse 'HEAD^{tree}')
short=$(printf %s "$tree" | cut -c1-10)
definition=$(git ls-files -s .github | sha256sum | cut -d' ' -f1)
prefix=refs/ci/ok/$definition/$tree

# Reads need no credentials on a public repository; a token, when the job has one, makes a private one work too.
auth() {
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		printf 'AUTHORIZATION: basic %s' "$(printf 'x-access-token:%s' "$GITHUB_TOKEN" | base64 | tr -d '\n')"
	fi
}
# Every call that reaches the remote runs under a wall-clock bound: git's own limits do not cover a connection or a TLS
# handshake that never completes, and the job would hang.
gitr() {
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		timeout 60 git -c "http.extraheader=$(auth)" "$@"
	else
		timeout 60 git "$@"
	fi
}
# Sets found to the pass refs of this tree. Fails when the lookup does, which is not the same as finding none.
lookup() {
	listed=$(gitr ls-remote origin "$prefix/*") || return 1
	found=$(printf '%s\n' "$listed" | cut -f2)
}
has() {
	printf '%s\n' "$found" | grep -qxF "$prefix/$1"
}
# Sets names to the legs of legs.json. Fails on a file that cannot be read or names none: no leg would read as all passed.
legs() {
	names=$(jq -er '.[] | if type == "string" and . != "" then . else error("not a leg name") end' "$here/legs.json") &&
		[ -n "$names" ]
}
# Points $ref at a new commit of the empty tree.
record() {
	empty=$(git mktree </dev/null) &&
		pass=$(GIT_AUTHOR_NAME='github-actions[bot]' GIT_AUTHOR_EMAIL='41898282+github-actions[bot]@users.noreply.github.com' \
			GIT_COMMITTER_NAME='github-actions[bot]' GIT_COMMITTER_EMAIL='41898282+github-actions[bot]@users.noreply.github.com' \
			git commit-tree -m 'CI pass' "$empty") &&
		gitr push --quiet --force "${GITHUB_SERVER_URL:-https://github.com}/$GITHUB_REPOSITORY.git" "$pass:$ref"
}

case "$cmd" in
hit)
	hit=false
	if lookup && has "$leg"; then
		echo "CI pass found for tree $short, leg $leg: nothing to run."
		hit=true
	fi
	echo "hit=$hit" >>"${GITHUB_OUTPUT:-/dev/stdout}"
	;;
all)
	all=false
	if legs && lookup; then
		all=true
		for l in $names; do
			has "$l" || all=false
		done
	fi
	if [ "$all" = true ]; then echo "CI pass found for tree $short, every leg: nothing to run."; fi
	echo "all=$all" >>"${GITHUB_OUTPUT:-/dev/stdout}"
	;;
mark)
	ref=$prefix/$leg
	: "${GITHUB_REPOSITORY:?}"
	tries=1
	until record; do
		if [ "$tries" -ge 3 ]; then
			echo "::warning::Could not record $ref. The leg passed; without the record it runs again next time."
			exit 0
		fi
		sleep $((tries * 5))
		tries=$((tries + 1))
	done
	echo "Recorded $ref"
	;;
require)
	legs || { echo "leg.sh: cannot read the leg names from $here/legs.json" >&2; exit 1; }
	lookup || { echo "leg.sh: could not list the pass refs on origin; re-run this job." >&2; exit 1; }
	missing=
	for l in $names; do
		has "$l" || missing="${missing:+$missing, }$l"
	done
	if [ -n "$missing" ]; then
		cat >&2 <<-EOF
			tree $short has no CI pass for: $missing
			Passes are deleted 30 days after they were recorded. A docs-only or fork pull request records none: main then runs the jobs for its merge, and a tag
			pushed before that run ends is refused. A pass is also missing when its recording failed (see the warnings of that
			CI run). To record them, run CI on this ref:
			  gh workflow run ${CI_WORKFLOW:-<CI workflow>} --ref ${GITHUB_REF_NAME:-<tag>}
			and when it is green re-run this job.
		EOF
		exit 1
	fi
	echo "tree $short has a CI pass for every leg."
	;;
prune)
	# Only refs/ci/ok/ is fetched (commits without their trees), so no other ref can be listed for deletion.
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.extraheader GIT_CONFIG_VALUE_0=$(auth)
		export GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0
	fi
	# git fetch fails when a wildcard matches nothing.
	listed=$(timeout 60 git ls-remote origin 'refs/ci/ok/*')
	if [ -z "$listed" ]; then
		echo "No pass refs."
		exit 0
	fi
	timeout 300 git fetch --quiet --prune --no-tags --depth=1 --filter=tree:0 origin '+refs/ci/ok/*:refs/ci/ok/*'
	refs=$(git for-each-ref --format='%(committerdate:unix) %(objectname) %(refname)' refs/ci/ok/)
	# "<oid><tab><ref>", as ls-remote prints them, per pass recorded over 30 days ago.
	old=$(printf '%s\n' "$refs" | awk -v cutoff=$(($(date +%s) - 30 * 86400)) 'NF == 3 && $1 < cutoff { print $2 "\t" $3 }')
	deleted=0
	if [ -n "$old" ]; then
		# The lease deletes a ref only while it holds the pass read above, so one recorded again meanwhile stays. Each ref is
		# one argument, so xargs cannot part a lease from its deletion.
		printf '%s\n' "$old" | awk '{ print $2 ":" $1 }' | xargs -n 200 sh -c '
			for pass; do
				shift
				set -- "$@" "--force-with-lease=$pass" ":${pass%:*}"
			done
			timeout 300 git push --quiet origin "$@"' prune || true
		# A push fails for a ref that moved too: what fails the job is an old pass still there unchanged.
		left=$(timeout 60 git ls-remote origin 'refs/ci/ok/*')
		counts=$({ printf '%s\n' "$old"; echo; printf '%s\n' "$left"; } | awk '
			!NF { second = 1; next }
			!second { was[$2] = $1; gone++; next }
			$2 in was { gone--; if (was[$2] == $1) stuck++ }
			END { print gone + 0, stuck + 0 }')
		deleted=${counts% *}
		if [ "${counts#* }" != 0 ]; then
			echo "leg.sh: could not delete ${counts#* } old pass refs." >&2
			exit 1
		fi
	fi
	echo "Deleted $deleted of $(printf '%s' "$refs" | grep -c . || true) pass refs."
	;;
*)
	echo "usage: leg.sh hit <leg> | all | mark <leg> | require | prune" >&2
	exit 2
	;;
esac
