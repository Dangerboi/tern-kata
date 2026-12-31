#!/usr/bin/env bash
# Checks how a full run starts, bounds and ends its release build (not run in the suite; under a minute; Linux with bwrap). The
# build, the jobs, go and tern are stand-ins. The runs without bwrap go in a process list made for them, and the check signals
# only what it started.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
fail() { echo "release-build-check: $*" >&2; exit 1; }
own_list=(bwrap --unshare-user --unshare-pid --die-with-parent --dev-bind / / --proc /proc)
# The second start, --in-own-list <work>, is the part that runs inside that process list.
inner=
pid=
if [[ ${1:-} == --in-own-list ]]; then
  inner=1 work=$2
else
  "${own_list[@]}" true || fail "bwrap cannot start here"
  # No tmp.* in the path: a sweep takes the first such folder of a daemon's home for the run's.
  work=$(mktemp -d "${TMPDIR:-/tmp}/release-build.XXXXXX")
  trap '[[ -z $pid ]] || kill -KILL "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
fi
copy=$work/repo

# A copy of run.sh whose shards only report that their Pane is up, beside stand-ins for everything its jobs and build run.
set_up() {
  local step script
  mkdir -p "$copy/smoke/steps" "$copy/scripts" "$work/bin" "$work/tmp"
  cp "$repo/smoke/ctl.sh" "$repo/smoke/daemons.sh" "$repo/smoke/locked.sh" "$copy/smoke/"
  cp "$repo/scripts/plugin-info.sh" "$copy/scripts/"
  cp "$repo/plugin.toml" "$copy/"
  grep -q '^# The arguments are step files' "$repo/smoke/run.sh" || fail "run.sh no longer has the line its shard part is cut at"
  {
    sed '/^# The arguments are step files/,$d' "$repo/smoke/run.sh"
    echo '[[ -z ${SMOKE_RELEASES:-} ]] || : >"$SMOKE_RELEASES/shard-up.$$"'
  } >"$copy/smoke/run.sh"
  for step in 01-a 22-b 32-c 58-d 62-job-card 81-install-from-release 82-update-from-release; do : >"$copy/smoke/steps/$step.sh"; done
  for script in pane-links sidebar-create worker-card install-update parked-agent plugin-scenarios team-drive crunch-run release-check; do
    printf '#!/bin/sh\nexit 0\n' >"$copy/smoke/$script.sh"
  done
  # One job waits for the build, as the steps and scripts that serve a release do.
  cat >"$copy/smoke/supervision.sh" <<'EOS'
#!/usr/bin/env bash
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/ctl.sh"
# Under MODE=hang-beside-job it asks only after the build has ended, so what it says comes from the recorded status.
[[ ${MODE:-} != hang-beside-job ]] || for _ in {1..300}; do [[ -s $SMOKE_RELEASES/status ]] && break; sleep 0.1; done
run_releases
EOS
  # Under MODE=hang-beside-job one job stays up until the build's compilers are gone, so the limit has to end them beside a
  # running job.
  cat >"$copy/smoke/pane-links.sh" <<'EOS'
#!/usr/bin/env bash
[[ ${MODE:-} == hang-beside-job ]] || exit 0
for _ in {1..300}; do
  if [[ -s $WORK/pids ]] && flock -n "$WORK/lock" true; then : >"$WORK/ended-beside-job"; exit 0; fi
  sleep 0.1
done
EOS
  # The release build: three compilers side by side under an sh, as scripts/release.sh has them; under MODE=fail it fails at
  # once. Each compiler holds a shared lock while it lives, which shows from outside its process list too.
  printf '#!/bin/sh\n[ "${MODE:-}" != fail ] || exit 3\nmkdir -p "$2"\nfor i in 1 2 3; do compiler-stand-in & done\necho building >&2\nwait\n' >"$copy/scripts/release.sh"
  printf '#!/bin/sh\nexec 7>>"$WORK/lock"\nflock -s 7\necho $$ >>"$WORK/pids"\n[ -z "${MODE:-}" ] || exec sleep 300\nexec sleep 1\n' >"$work/bin/compiler-stand-in"
  printf '#!/bin/sh\nwhile [ $# -gt 0 ]; do [ "$1" = -o ] && : >"$2"; shift; done\n' >"$work/bin/go"
  printf '#!/bin/sh\necho "tern 99.0.0"\n' >"$work/bin/tern"
  chmod +x "$copy"/smoke/*.sh "$copy/scripts/release.sh" "$work"/bin/*
}
[[ -n $inner ]] || set_up
export WORK=$work PATH="$work/bin:$PATH" TMPDIR=$work/tmp
unset SMOKE_SHARD SMOKE_RELEASE_LIMIT MODE

none_alive() { flock -w 2 "$work/lock" true || fail "$1 left compilers of the release build running"; }
three_started() { (( $(wc -l <"$work/pids") == 3 )); }

# signalled <name> <signal> <command...>: the run ends with the signal's status, or that of $ends_as when set, and leaves no
# compiler. It is a background job of its own group, else it would start with QUIT ignored; QUIT goes to the group, as Ctrl+\
# does.
ends_as=
signalled() {
  local sig=$2 status=0 target
  : >"$work/pids"
  set -m
  MODE=hang "${@:3}" >"$work/out" 2>&1 &
  pid=$!
  set +m
  for _ in {1..300}; do three_started && break; sleep 0.1; done
  three_started || { tail -5 "$work/out"; fail "the release build did not start"; }
  target=$pid
  [[ $sig != QUIT ]] || target=-$pid
  kill -"$sig" -- "$target"
  for _ in {1..100}; do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
  ! kill -0 "$pid" 2>/dev/null || fail "$1 did not end the run"
  wait "$pid" 2>/dev/null || status=$?
  pid=
  (( status == 128 + $(kill -l "${ends_as:-$sig}") )) || fail "$1 ended the run with $status"
  none_alive "$1"
}

if [[ -z $inner ]]; then
  "${own_list[@]}" "$repo/smoke/release-build-check.sh" --in-own-list "$work"
  # With bwrap the outer run.sh ends the whole namespace of its run. It starts here, as bwrap does not start inside another.
  signalled "SIGQUIT to a run with bwrap" QUIT "$copy/smoke/run.sh"
  ! grep -q 'bwrap cannot start here' "$work/out" || fail "the run with bwrap ran without it"
  echo "release-build-check ok"
  exit 0
fi

# --in-own-list: run.sh as it runs without bwrap, so that its own traps have to end the build.
run=("$copy/smoke/run.sh" --in-own-list)
for sig in TERM HUP QUIT; do signalled "SIG$sig" "$sig" "${run[@]}"; done
# locked.sh passes QUIT on as TERM.
export TERN_KATA_SMOKE_LOCK=$work/run-lock
ends_as=TERM
signalled "SIGQUIT to locked.sh" QUIT "$copy/smoke/locked.sh" --in-own-list
ends_as=

# release_line <mode> <limit>: the run fails, and its last line, left in $last, is the release build's.
release_line() {
  local status=0
  : >"$work/pids"
  MODE=$1 SMOKE_RELEASE_LIMIT=$2 timeout 40 "${run[@]}" >"$work/out" 2>&1 || status=$?
  (( status == 1 )) || { tail -5 "$work/out"; fail "a release build in mode $1 ended the run with $status"; }
  last=$(tail -n1 "$work/out")
  [[ $last == 'Smoke failed at the release build '* ]] || { tail -5 "$work/out"; fail "the run does not name the release build ($1)"; }
}
release_line fail 600
[[ $last != *'did not finish'* ]] || fail "a failed build is reported as a hung one"
grep -q "^this run's release build failed" "$work/out" || fail "a waiting job does not say that the build failed"
for mode in hang hang-beside-job; do
  release_line "$mode" 8
  three_started || fail "the release build did not start ($mode)"
  [[ $last == *': it did not finish within 8 s;'* ]] || fail "the run does not say that the build hung ($mode): $last"
  grep -q "^this run's release build did not finish within 8 s" "$work/out" || fail "a waiting job does not say that the build hung ($mode)"
  ! grep -q "^this run's release build failed" "$work/out" || fail "a waiting job reports a hung build as a failed one ($mode)"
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
