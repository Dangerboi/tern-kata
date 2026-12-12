#!/usr/bin/env bash
# Runs ./smoke/run.sh (with the arguments given) holding a machine-wide lock, so two full runs never share the machine: the
# steps wait on daemon clocks and fail under the load of a second run. Waits TERN_KATA_SMOKE_LOCK_WAIT seconds (default 900)
# for the lock; on timeout names the processes holding it and exits 1.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
lock=${TERN_KATA_SMOKE_LOCK:-/tmp/tern-kata-smoke.lock}
wait_seconds=${TERN_KATA_SMOKE_LOCK_WAIT:-900}

# holders: "<pid> <cmdline>" of every process with the lock file open.
holders() {
  if command -v lsof >/dev/null 2>&1; then
    local pid
    for pid in $(lsof -t -- "$lock" 2>/dev/null | sort -u); do
      printf '%s %s\n' "$pid" "$(tr '\0' ' ' 2>/dev/null </proc/"$pid"/cmdline || echo '?')"
    done
    return 0
  fi
  local fd target
  for fd in /proc/[0-9]*/fd/*; do
    target=$(readlink "$fd" 2>/dev/null) || continue
    [[ $target == "$lock" ]] || continue
    fd=${fd#/proc/}
    printf '%s %s\n' "${fd%%/*}" "$(tr '\0' ' ' 2>/dev/null </proc/"${fd%%/*}"/cmdline || echo '?')"
  done | sort -u
}

exec 9>>"$lock"
if ! flock -w "$wait_seconds" 9; then
  exec 9>&- # not a holder: this script's own descriptor (and its pipeline's copies) would be listed
  printf 'smoke: the lock %s was not free after %s s; held by:\n' "$lock" "$wait_seconds" >&2
  holders | sed 's/^/  /' >&2
  exit 1
fi
# run.sh closes the descriptors it inherits, so only this script keeps the lock, and it ends with the run.
"$repo/smoke/run.sh" "$@"
