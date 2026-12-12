#!/usr/bin/env bash
# Runs ./smoke/run.sh (with the arguments given) holding a machine-wide lock, so two full runs never share the machine: the
# steps wait on daemon clocks and fail under the load of a second run. Waits TERN_KATA_SMOKE_LOCK_WAIT seconds (default 900)
# for the lock; on timeout names the processes holding it and exits 1.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
lock=${TERN_KATA_SMOKE_LOCK:-/tmp/tern-kata-smoke.lock}
wait_seconds=${TERN_KATA_SMOKE_LOCK_WAIT:-900}

# holders: "<pid> <cmdline>" of the process holding the lock, from /proc/locks (matched by the lock file's inode). Waiters are
# listed there too, marked "->", and processes that merely have the file open (children that inherited the descriptor) are not
# holders; neither is named.
holders() {
  local inode pid
  inode=$(stat -c %i -- "$lock") || return 0
  while read -r pid; do
    printf '%s %s\n' "$pid" "$(tr '\0' ' ' 2>/dev/null </proc/"$pid"/cmdline || echo '?')"
  done < <(awk -v inode="$inode" '$2 != "->" && $2 == "FLOCK" { n = split($6, p, ":"); if (p[n] == inode) print $5 }' /proc/locks | sort -u)
}

exec 9>>"$lock"
if ! flock -w "$wait_seconds" 9; then
  printf 'smoke: the lock %s was not free after %s s; held by:\n' "$lock" "$wait_seconds" >&2
  holders | sed 's/^/  /' >&2
  exit 1
fi
# run.sh closes the descriptors it inherits, so only this script keeps the lock, and it ends with the run.
"$repo/smoke/run.sh" "$@"
