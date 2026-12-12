#!/usr/bin/env bash
# Runs ./smoke/run.sh (with the arguments given) holding a machine-wide lock, so two full runs never share the machine: the
# steps wait on daemon clocks and fail under the load of a second run. Waits TERN_KATA_SMOKE_LOCK_WAIT seconds (default 900)
# for the lock; on timeout lists the processes that have the lock file open and exits 1. The lock lives as long as this
# script (until a SIGKILL), which passes INT, TERM and HUP on to the run and ends with it.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
lock=${TERN_KATA_SMOKE_LOCK:-/tmp/tern-kata-smoke.lock}
[[ $lock == /* ]] || lock=$PWD/$lock # absolute, as /proc/*/fd links name it
wait_seconds=${TERN_KATA_SMOKE_LOCK_WAIT:-900}

# Every process with the lock file open (the holder, a child that inherited its descriptor, other waiters), with its parent,
# unlabelled: which one holds the lock is for the reader to tell from the command lines.
report() {
  exec 9>&- # this script's own descriptor is not listed
  printf 'smoke: the lock %s was not free after %s s\n' "$lock" "$wait_seconds" >&2
  printf 'processes with %s open (pid, parent pid, command line):\n' "$lock" >&2
  local fd pid seen=" "
  local pids=()
  if command -v lsof >/dev/null 2>&1; then
    mapfile -t pids < <(lsof -t -- "$lock" 2>/dev/null || true)
  else
    for fd in /proc/[0-9]*/fd/*; do
      [[ $(readlink "$fd" 2>/dev/null) == "$lock" ]] || continue
      pid=${fd#/proc/}
      pids+=("${pid%%/*}")
    done
  fi
  for pid in ${pids[@]+"${pids[@]}"}; do
    [[ $seen == *" $pid "* ]] && continue
    seen+="$pid "
    printf '  %s %s %s\n' "$pid" "$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d ' ' || echo '?')" \
      "$(tr '\0' ' ' 2>/dev/null </proc/"$pid"/cmdline || echo '?')" >&2
  done
}

exec 9>>"$lock"
s=0
flock -w "$wait_seconds" 9 || s=$?
if (( s == 1 )); then # flock's status for a timeout
  report
  exit 1
elif (( s != 0 )); then
  printf 'smoke: flock failed (status %s)\n' "$s" >&2
  exit "$s"
fi
# run.sh closes the descriptors it inherits, so only this script keeps the lock.
child=
forward() {
  [[ -z $child ]] || kill -s "$1" "$child" 2>/dev/null || true
}
# The run starts in the background, where a non-interactive bash ignores INT for good, so an INT is passed on as TERM.
trap 'forward TERM' INT
trap 'forward TERM' TERM
trap 'forward HUP' HUP
"$repo/smoke/run.sh" "$@" &
child=$!
# A forwarded signal interrupts `wait` (status above 128) before the run has ended: wait again until it has. Status 127 means
# bash has already reaped the run and wait has nothing left to report.
while :; do
  s=0
  wait "$child" 2>/dev/null || s=$?
  (( s == 127 )) && break
  status=$s
  if ! kill -0 "$child" 2>/dev/null; then
    # The run may have ended while a signal interrupted `wait`: its own status is still there to collect.
    s=0
    wait "$child" 2>/dev/null || s=$?
    (( s == 127 )) || status=$s
    break
  fi
done
exit "$status"
