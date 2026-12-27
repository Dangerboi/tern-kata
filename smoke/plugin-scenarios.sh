#!/usr/bin/env bash
# The window half through `tern plugin test`: it loads with no error, and every palette command is there and draws what it
# draws with no Project and no worker (smoke/scenarios). The run takes seconds, so it can run alone after a Luau edit.
# Never run the bare `tern plugin test .`: the host half starts too, finds the user's tern-kata and starts the worker
# against their worker.toml and kata daemon. Here both halves get an empty environment and folders in the run's own.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
part=$(basename "$0")
echo "$part" >"$tmp/smoke-running"
http_pids=()
source "$repo/smoke/ctl.sh"
cleanup() {
  status=$?
  trap - EXIT
  for http_pid in ${http_pids[@]+"${http_pids[@]}"}; do kill "$http_pid" 2>/dev/null || true; done
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -eq 0 ]]; then
    rm -rf "$tmp"
  else
    note_failure "$part" "$tmp"
    printf '%s artifacts: %s\n' "$part" "$tmp" >&2
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trace_failures

mkdir -p "$tmp"/{plugin,bin,pane-bin,home,work,run,config,kata,docbank}
copy_plugin "$tmp/plugin"
tern_bin=$(command -v tern)
ln -s "$tern_bin" "$tmp/bin/tern"
# The host half's tern-kata, first on its PATH: it records that it was asked and answers nothing.
printf '#!/bin/sh\necho "$@" >>%q\nexit 1\n' "$tmp/host-calls" >"$tmp/bin/tern-kata"
# The Panes' tern-kata, which ends on a line.
printf '#!/bin/sh\necho "kata stand-in $*"\nread -r _\n' >"$tmp/pane-bin/tern-kata"
# Nothing here may download: an install script would put a release over the user's own tern-kata.
printf '#!/bin/sh\necho "curl: smoke stand-in refuses" >&2\nexit 1\n' >"$tmp/bin/curl"
chmod +x "$tmp/bin/tern-kata" "$tmp/bin/curl" "$tmp/pane-bin/tern-kata"
# Update tern-kata reads version.txt from here.
mkdir "$tmp/dist"
printf '9.9.9\n' >"$tmp/dist/version.txt"
serve_dir "$tmp/dist" "$tmp/http.log"
# Tern starts a Pane's shell with a PATH of its own, and bash's startup files may reset it.
printf 'export PATH=%q:/usr/bin:/bin\nPS1="$ "\n' "$tmp/pane-bin" >"$tmp/home/.bashrc"
printf '. %q\n' "$tmp/home/.bashrc" >"$tmp/home/.bash_profile"
SHELL=$(command -v bash) HOME="$tmp/home" BASH_ENV="$tmp/home/.bashrc" PATH="$tmp/pane-bin:/usr/bin:/bin" pass_env_to_shells

status=0
(cd "$tmp/work" && env -i LANG=C.UTF-8 PATH="$tmp/bin:/usr/bin:/bin" HOME="$tmp/home" SHELL="$smoke_shell" TMPDIR="$tmp/run" \
  XDG_CONFIG_HOME="$tmp/home/config" XDG_STATE_HOME="$tmp/home/state" XDG_CACHE_HOME="$tmp/home/cache" XDG_DATA_HOME="$tmp/home/data" \
  XDG_RUNTIME_DIR="$tmp/run" KATA_HOME="$tmp/kata" TERN_CONFIG_DIR="$tmp/config" TERN_DAEMON_SOCKET="$tmp/daemon.sock" \
  TERN_KATA_INSTALL_DIR="$tmp/bin" TERN_KATA_NO_UPDATE_CHECK=1 TERN_KATA_BASE_URL="$serve_url" DOCBANK_HOME="$tmp/docbank" DOCBANK_TELEMETRY_ENABLED=0 \
  STENCIL_LOG_DIR="$tmp/logs" STENCIL_LOG=warn \
  "$tern_bin" plugin test "$tmp/plugin" "$repo/smoke/scenarios" --out "$tmp/shots") >"$tmp/test.log" 2>&1 || status=$?
cat "$tmp/test.log"
(( status == 0 )) || die "tern plugin test failed"
# `tern plugin test` passes a scenario whose plugin failed to load or whose handler raised: Tern only logs those.
if grep -E 'plugin (window entry )?failed to load|plugin handler failed|plugin hook exceeded its budget|plugin bind left out|plugin style sheet has errors|plugin window mount (update )?failed|plugin UI failed' "$tmp/test.log" >&2; then
  die "Tern reported a plugin failure"
fi
[[ -s $tmp/host-calls ]] || die "the host half did not ask the stand-in tern-kata"
printf '%s passed: %s\n' "$part" "both halves load with no error, and every palette command answers with no Project and no worker"
