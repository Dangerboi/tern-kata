#!/usr/bin/env bash
# Checks that run.sh runs in a process list of its own and what it leaves behind (not run in the suite; about two minutes;
# Linux with bwrap). It signals only processes it started: the sweep it tries runs with `kill` replaced by a list of its targets.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
fail() { echo "own-list-check: $*" >&2; exit 1; }
# Without a working bwrap run.sh sweeps the user's process list, which this check must not cause.
bwrap --unshare-user --unshare-pid --die-with-parent --dev-bind / / --proc /proc true || fail "bwrap cannot start here"
# No tmp.* in the path: a sweep takes the first such folder of a daemon's home for the run's.
work=$(mktemp -d "${TMPDIR:-/tmp}/own-list.XXXXXX")
started=()
run=
cleanup() {
  [[ -z $run ]] || { kill "$run" 2>/dev/null || true; wait "$run" 2>/dev/null || true; }
  for pid in ${started[@]+"${started[@]}"}; do kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT
mkdir "$work/steps" "$work/tmp"
mkfifo "$work/never"
export TMPDIR="$work/tmp" MARK="$work/mark"
unset SMOKE_SHARD SMOKE_OWN_LIST
run_dirs() { find "$TMPDIR" -mindepth 1 -maxdepth 1 -name 'tmp.*'; }
none_left() { [[ -z $(run_dirs) ]] || fail "$1 left $(run_dirs)"; }
old() { touch -d '2 days ago' "$1"; }
# A process a sweep takes for a kata daemon: <program> <KATA_HOME>. Sets $daemon.
fake_daemon() {
  cp "$BASH" "$1"
  KATA_HOME=$2 "$1" -c 'exec 5<>"$0"; read -rt 900 -u 5' "$work/never" daemon x &
  daemon=$!
  started+=("$daemon")
  for _ in {1..50}; do [[ $(<"/proc/$daemon/comm") == kata ]] && return 0; sleep 0.1; done
  fail "the stand-in is no kata process"
}
# The pids `daemons.sh sweep` would stop now.
sweep_targets() {
  (
    kill() { printf '%s\n' "${@: -1}" >>"$work/targets"; }
    export -f kill
    export work
    : >"$work/targets"
    "$repo/smoke/daemons.sh" sweep
  )
  cat "$work/targets"
}
# The kata daemons of the live run, by the KATA_HOME in their environment.
run_daemons() {
  local pid
  for pid in $(pgrep -x kata || true); do
    if tr '\0' '\n' 2>/dev/null <"/proc/$pid/environ" | grep -q "^KATA_HOME=$TMPDIR/tmp\."; then echo "$pid"; fi
  done
}

mkdir "$work/bin"
fake_daemon "$work/bin/kata" "/tmp/tmp.gone-$$/kata"
bystander=$daemon

echo 'readlink /proc/self/ns/pid >"$MARK"' >"$work/steps/pass.sh"
"$repo/smoke/run.sh" "$work/steps/pass.sh" >"$work/out" 2>&1 || { tail -5 "$work/out"; fail "a passing step failed the run"; }
[[ $(<"$MARK") != "$(readlink /proc/self/ns/pid)" ]] || fail "the run shares this process list"
kill -0 "$bystander" 2>/dev/null || fail "the run stopped a process it did not start"
none_left "a passed run"
SMOKE_OWN_LIST=1 "$repo/smoke/run.sh" "$work/steps/pass.sh" </dev/null >"$work/out" 2>&1 && [[ $(<"$MARK") == pid:* ]] || fail "a stray SMOKE_OWN_LIST failed the run"

# A folder a script leaves is a failure's: it stays, also when the run passes in the end (a FLAKY job).
echo 'echo kept >"$(mktemp -d)/kept"' >"$work/steps/flaky.sh"
"$repo/smoke/run.sh" "$work/steps/flaky.sh" >"$work/out" 2>&1 || fail "the step that leaves a folder failed the run"
grep -qr kept "$TMPDIR" || fail "a run that passed removed the artifacts of a job's first failure"
rm -rf "$TMPDIR"/tmp.*
echo 'read -r line; echo "$line" >"$tmp/kept"; false' >"$work/steps/fail.sh"
if echo typed | "$repo/smoke/run.sh" "$work/steps/fail.sh" >"$work/out" 2>&1; then fail "a failing step passed the run"; fi
artifacts=$(sed -n 's/^Smoke failed at fail.sh; artifacts: \([^;]*\).*/\1/p' "$work/out")
[[ -n $artifacts && $(<"$artifacts/kept") == typed ]] || fail "the failed run's artifacts (or its input) are not at the path it names: $artifacts"
rm -rf "$TMPDIR"/tmp.*

# A lock on a file outside shows, from outside, when the last process of the run is gone. Its loop writes until then.
echo 'exec 7>"$MARK.lock"; flock 7; setsid bash -c '"'"'while :; do mktemp -d >/dev/null; done'"'"' & echo up >"$MARK"; sleep 300' >"$work/steps/hang.sh"
for sig in TERM INT HUP KILL; do
  rm -f "$MARK"
  set -m # else a background job ignores INT
  "$repo/smoke/run.sh" "$work/steps/hang.sh" >"$work/out" 2>&1 &
  run=$!
  set +m
  for _ in {1..1200}; do [[ -s $MARK ]] && break; sleep 0.1; done
  [[ -s $MARK ]] || fail "the step did not start"
  if [[ $sig == TERM ]]; then
    mine=$(run_daemons)
    targets=$(sweep_targets)
    [[ -n $mine ]] || fail "found no daemon of the live run"
    grep -qx "$bystander" <<<"$targets" || fail "the sweep does not see a dead run's daemon, so it shows nothing"
    ! grep -qxF "$mine" <<<"$targets" || fail "a sweep beside the run would stop its daemon"
    old "$(run_dirs)"
    "$repo/smoke/daemons.sh" sweep-folders spare
    [[ -n $(run_dirs) ]] || fail "a sweep removed the folder of a live run"
  fi
  kill -"$sig" "$run"
  if [[ $sig == TERM ]]; then sleep 0.01; kill -TERM "$run" 2>/dev/null || true; fi # the gate and timeout send two
  status=0
  wait "$run" 2>/dev/null || status=$?
  run=
  flock -w 10 "$MARK.lock" true || fail "SIG$sig left processes of the run"
  (( status == 128 + $(kill -l "$sig") )) || fail "SIG$sig ended the run with $status"
  [[ $sig == KILL ]] || none_left "SIG$sig"
done

# The killed run's folder goes a day later, unless a process still uses it.
killed=$(run_dirs)
[[ -n $killed ]] || fail "SIGKILL left no folder, so this shows nothing"
fake_daemon "$killed/kata" "$killed/home"
old "$killed"
"$repo/smoke/daemons.sh" sweep-folders spare 2>"$work/out"
[[ -d $killed ]] && kill -0 "$daemon" 2>/dev/null || fail "a sparing sweep stopped a process or removed its folder"
grep -q "still used by $daemon;" "$work/out" || fail "a sparing sweep does not name the process: $(<"$work/out")"
kill "$daemon"
wait "$daemon" 2>/dev/null || true
old "$killed"
"$repo/smoke/daemons.sh" sweep-folders spare
none_left "a sweep a day later"
echo "own-list-check ok"
