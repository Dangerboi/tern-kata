#!/usr/bin/env bash
# Checks how a full run starts, bounds and ends its release build (not run in the suite; under a minute; Linux with bwrap). The
# build, the jobs, go and tern are stand-ins, and everything runs in a process list of its own, so it signals only what it started.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
fail() { echo "release-build-check: $*" >&2; exit 1; }
own_list=(bwrap --unshare-user --unshare-pid --die-with-parent --dev-bind / / --proc /proc)
if [[ ${1:-} != --in-own-list ]]; then
  "${own_list[@]}" true || fail "bwrap cannot start here"
  # No tmp.* in the path: a sweep takes the first such folder of a daemon's home for the run's.
  work=$(mktemp -d "${TMPDIR:-/tmp}/release-build.XXXXXX")
  trap 'rm -rf "$work"' EXIT
  "${own_list[@]}" "$repo/smoke/release-build-check.sh" --in-own-list "$work"
  exit 0
fi
work=$2

# A copy of run.sh whose shards only report that their Pane is up, beside stand-ins for everything its jobs and build run.
copy=$work/repo
mkdir -p "$copy/smoke/steps" "$copy/scripts" "$work/bin" "$work/tmp"
cp "$repo/smoke/ctl.sh" "$repo/smoke/daemons.sh" "$copy/smoke/"
cp "$repo/scripts/plugin-info.sh" "$copy/scripts/"
cp "$repo/plugin.toml" "$copy/"
grep -q '^# The arguments are step files' "$repo/smoke/run.sh" || fail "run.sh no longer has the line its shard part is cut at"
{
  sed '/^# The arguments are step files/,$d' "$repo/smoke/run.sh"
  echo '[[ -z ${SMOKE_RELEASES:-} ]] || : >"$SMOKE_RELEASES/shard-up.$$"'
} >"$copy/smoke/run.sh"
for step in 01-a 22-b 32-c 58-d 62-job-card 81-install-from-release 82-update-from-release; do : >"$copy/smoke/steps/$step.sh"; done
for script in pane-links sidebar-create worker-card install-update parked-agent plugin-scenarios team-drive release-check; do
  printf '#!/bin/sh\nexit 0\n' >"$copy/smoke/$script.sh"
done
# One job waits for the build, as the steps and scripts that serve a release do.
cat >"$copy/smoke/supervision.sh" <<'EOS'
#!/usr/bin/env bash
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/ctl.sh"
run_releases
EOS
# Under MODE=hang-beside-job one job stays up until the build's compilers are gone, so the limit has to end them beside a running job.
cat >"$copy/smoke/pane-links.sh" <<'EOS'
#!/usr/bin/env bash
[[ ${MODE:-} == hang-beside-job ]] || exit 0
alive() { local pid stat; while read -r pid; do stat=$(sed 's/.*) //' "/proc/$pid/stat" 2>/dev/null) && [[ ${stat:0:1} != Z ]] && return 0; done <"$WORK/pids"; return 1; }
for _ in {1..150}; do
  if [[ -s $WORK/pids ]] && ! alive; then : >"$WORK/ended-beside-job"; exit 0; fi
  sleep 0.1
done
EOS
# The release build: three compilers side by side under an sh, as scripts/release.sh has them.
printf '#!/bin/sh\nmkdir -p "$2"\nfor i in 1 2 3; do compiler-stand-in & done\necho building >&2\nwait\n' >"$copy/scripts/release.sh"
printf '#!/bin/sh\necho $$ >>"$WORK/pids"\n[ -z "${MODE:-}" ] || exec sleep 300\nexec sleep 1\n' >"$work/bin/compiler-stand-in"
printf '#!/bin/sh\nwhile [ $# -gt 0 ]; do [ "$1" = -o ] && : >"$2"; shift; done\n' >"$work/bin/go"
printf '#!/bin/sh\necho "tern 99.0.0"\n' >"$work/bin/tern"
chmod +x "$copy"/smoke/*.sh "$copy/scripts/release.sh" "$work"/bin/*
export WORK=$work PATH="$work/bin:$PATH" TMPDIR=$work/tmp
unset SMOKE_SHARD SMOKE_RELEASE_LIMIT MODE

# --in-own-list: run.sh as it runs without bwrap, so that its own traps have to end the build.
run=("$copy/smoke/run.sh" --in-own-list)
alive() {
  local pid stat count=0
  while read -r pid; do
    stat=$(sed 's/.*) //' "/proc/$pid/stat" 2>/dev/null) && [[ ${stat:0:1} != Z ]] && count=$((count + 1))
  done <"$work/pids"
  echo "$count"
}
none_alive() {
  for _ in {1..20}; do (( $(alive) == 0 )) && return 0; sleep 0.1; done
  fail "$1 left $(alive) compilers of the release build running"
}
three_started() { (( $(wc -l <"$work/pids") == 3 )); }

for sig in TERM HUP; do
  : >"$work/pids"
  MODE=hang "${run[@]}" >"$work/out" 2>&1 &
  pid=$!
  for _ in {1..300}; do three_started && break; sleep 0.1; done
  three_started || { tail -5 "$work/out"; fail "the release build did not start"; }
  kill -"$sig" "$pid"
  status=0
  wait "$pid" 2>/dev/null || status=$?
  (( status == 128 + $(kill -l "$sig") )) || fail "SIG$sig ended the run with $status"
  none_alive "SIG$sig"
done

for mode in hang hang-beside-job; do
  : >"$work/pids"
  status=0
  MODE=$mode SMOKE_RELEASE_LIMIT=3 timeout 40 "${run[@]}" >"$work/out" 2>&1 || status=$?
  (( status == 1 )) || { tail -5 "$work/out"; fail "a build that never ends ($mode) ended the run with $status"; }
  three_started || fail "the release build did not start ($mode)"
  tail -n1 "$work/out" | grep -q '^Smoke failed at the release build .*: it did not finish within 3 s;' || { tail -5 "$work/out"; fail "the run does not name the hung release build ($mode)"; }
  none_alive "a build that never ends ($mode)"
done
[[ -e $work/ended-beside-job ]] || fail "the limit did not end the build while a job was still running"

# A pass, on a terminal that stops a background group that writes to it.
: >"$work/pids"
timeout 40 script -qec "stty tostop; $(printf '%q ' "${run[@]}")" /dev/null </dev/null >"$work/out" 2>&1 || { tail -5 "$work/out"; fail "a passing run failed on a tostop terminal"; }
grep -q '^Smoke passed' "$work/out" || { tail -5 "$work/out"; fail "a passing run does not say so"; }
three_started || fail "the release build did not start in a passing run"

# scripts/release.sh itself: one of its six builds failing at once, it ends only after the other five have.
printf '#!/bin/sh\n[ "$GOOS/$GOARCH" != linux/amd64 ] || { echo "stand-in: linux/amd64 fails" >&2; exit 3; }\nsleep 1\n: >"$WORK/built-$GOOS-$GOARCH"\n' >"$work/bin/go"
source "$repo/scripts/plugin-info.sh"
status=0
"$repo/scripts/release.sh" "v$(plugin_version "$repo/plugin.toml")" "$work/dist" >"$work/out" 2>&1 || status=$?
(( status == 3 )) || { tail -5 "$work/out"; fail "release.sh with a failing build ended with $status"; }
built=("$work"/built-*)
(( ${#built[@]} == 5 )) || fail "release.sh ended while builds were still running"
grep -q 'linux/amd64 fails' "$work/out" || fail "release.sh does not show the failed build's error"
echo "release-build-check ok"
