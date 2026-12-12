#!/usr/bin/env bash
# Runs ./smoke/run.sh (with the arguments given) holding a machine-wide lock, so two full runs never share the machine: the
# steps wait on daemon clocks and fail under the load of a second run. Waits TERN_KATA_SMOKE_LOCK_WAIT seconds (default 900)
# for the lock; on timeout names the processes holding it and exits 1.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
lock=${TERN_KATA_SMOKE_LOCK:-/tmp/tern-kata-smoke.lock}
wait_seconds=${TERN_KATA_SMOKE_LOCK_WAIT:-900}

# On timeout: the record the holder wrote into the lock file, and every process with the file open (a child that inherited the
# lock's descriptor keeps it after the holder is gone, and /proc/locks names only the short-lived flock child's pid, so the
# lock's own pid says little).
report() {
  exec 9>&- # this script's own descriptor is not a holder
  printf 'smoke: the lock %s was not free after %s s\n' "$lock" "$wait_seconds" >&2
  printf '  holder (its record in the lock file): %s\n' "$(cat -- "$lock" 2>/dev/null)" >&2
  local fd pid seen=" "
  if command -v lsof >/dev/null 2>&1; then
    for pid in $(lsof -t -- "$lock" 2>/dev/null); do
      [[ $seen == *" $pid "* ]] && continue
      seen+="$pid "
      printf '  has it open: %s %s\n' "$pid" "$(tr '\0' ' ' 2>/dev/null </proc/"$pid"/cmdline || echo '?')" >&2
    done
  else
    for fd in /proc/[0-9]*/fd/*; do
      [[ $(readlink "$fd" 2>/dev/null) == "$lock" ]] || continue
      pid=${fd#/proc/}; pid=${pid%%/*}
      [[ $seen == *" $pid "* ]] && continue
      seen+="$pid "
      printf '  has it open: %s %s\n' "$pid" "$(tr '\0' ' ' 2>/dev/null </proc/"$pid"/cmdline || echo '?')" >&2
    done
  fi
}

exec 9>>"$lock"
if ! flock -w "$wait_seconds" 9; then
  report
  exit 1
fi
# Holding it: record who, for the next run that times out. (The record is written through fd 9, truncating the last holder's.)
{ printf '%s %s\n' "$$" "$0 $*"; } >"/proc/$$/fd/9"
# run.sh closes the descriptors it inherits, so only this script keeps the lock, and it ends with the run.
"$repo/smoke/run.sh" "$@"
