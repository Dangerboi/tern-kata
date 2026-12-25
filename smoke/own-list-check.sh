#!/usr/bin/env bash
# Checks that run.sh runs in a process list of its own (not run in the suite; about 40 s; Linux with bwrap). It only ever signals
# processes it started: the bystander below stands for a daemon of the user's that a sweep takes for a dead run's.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$work"
bystander=
run=
cleanup() {
  [[ -z $bystander ]] || kill "$bystander" 2>/dev/null || true
  [[ -z $run ]] || kill "$run" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT
fail() { echo "own-list-check: $*" >&2; exit 1; }
mkdir "$work/steps" "$work/tmp" "$work/bin"
export TMPDIR="$work/tmp" MARK="$work/mark"
folders() { find "$work/tmp" -mindepth 1 -maxdepth 1 -name 'tmp.*' | wc -l; }
wait_mark() { for _ in {1..300}; do [[ -s $MARK ]] && return 0; sleep 0.1; done; fail "the step did not start"; }

# A process a sweep takes for a dead run's daemon: named kata, "daemon" among its arguments, its home in a folder that is gone.
cp "$BASH" "$work/bin/kata"
mkfifo "$work/never"
KATA_HOME=/tmp/tmp.gone-$$/kata "$work/bin/kata" -c 'exec 5<>"$0"; read -rt 600 -u 5' "$work/never" daemon x &
bystander=$!
sleep 0.5
[[ $(<"/proc/$bystander/comm") == kata ]] || fail "the bystander is no kata process"

echo 'ls -d /proc/[0-9]* | wc -l >"$MARK"' >"$work/steps/pass.sh"
"$repo/smoke/run.sh" "$work/steps/pass.sh" >"$work/out" 2>&1 || { tail -5 "$work/out"; fail "a passing step failed the run"; }
kill -0 "$bystander" 2>/dev/null || fail "the run stopped a process it did not start"
(( $(<"$MARK") < 60 )) || fail "the run sees the host's processes ($(<"$MARK"))"
(( $(folders) == 0 )) || fail "a passed run left its folder"

echo 'echo kept >"$tmp/kept"; false' >"$work/steps/fail.sh"
if "$repo/smoke/run.sh" "$work/steps/fail.sh" >"$work/out" 2>&1; then fail "a failing step passed the run"; fi
artifacts=$(sed -n 's/^Smoke failed at fail.sh; artifacts: \([^;]*\).*/\1/p' "$work/out")
[[ -n $artifacts && $(<"$artifacts/kept") == kept ]] || fail "the failed run's artifacts are not at the path it names: $artifacts"
owner=${artifacts%/*}/smoke-owner
[[ -s $owner ]] || fail "the run's folder has no owner"
rm -rf "$work"/tmp/tmp.*

# A lock on a file outside shows, from outside, when the last process of the run is gone.
echo 'exec 7>"$MARK.lock"; flock 7; setsid sleep 300 & echo up >"$MARK"; sleep 300' >"$work/steps/hang.sh"
for sig in TERM KILL; do
  rm -f "$MARK"
  "$repo/smoke/run.sh" "$work/steps/hang.sh" >"$work/out" 2>&1 &
  run=$!
  wait_mark
  "$repo/smoke/daemons.sh" sweep
  sleep 1
  ! flock -n "$MARK.lock" true || fail "a sweep beside the run stopped it"
  kill -"$sig" "$run"
  status=0
  wait "$run" 2>/dev/null || status=$?
  run=
  flock -w 10 "$MARK.lock" true || fail "SIG$sig left processes of the run"
  if [[ $sig == TERM ]]; then
    (( status == 143 )) || fail "SIGTERM ended the run with $status"
    (( $(folders) == 0 )) || fail "a stopped run left its folder"
  fi
done
echo "own-list-check ok"
