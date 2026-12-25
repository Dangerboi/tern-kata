#!/usr/bin/env bash
# The window half's release check, with a staged plugin/ folder, told it is installed, whose version is older than a
# locally served version.txt: one toast at window start, none after a restart, none with TERN_KATA_NO_UPDATE_CHECK, and a
# linked plugin never checks (the toggle command says so). A plugin reload, which runs the plugin again without a window
# start, checks again and reports a finished plugin update. Own temp state and headless Tern; no kata daemon is needed.
# Usage: smoke/release-check.sh
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo release-check.sh >"$tmp/smoke-running"
pid=
serve_pid=
export TERN_CONFIG_DIR="$tmp/config" TERN_DAEMON_SOCKET="$tmp/daemon.sock" STENCIL_LOG_DIR="$tmp/logs"
export XDG_CONFIG_HOME="$tmp/xdg-config" XDG_STATE_HOME="$tmp/xdg-state" KATA_HOME="$tmp/kata"
# Tern 0.9.61 renamed the crates the log filter names, so it lists both names.
export STENCIL_LOG=warn,stencil_plugins=debug,stencil_tern=debug,tern_plugins=debug,tern=debug
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP TERN_KATA_NO_UPDATE_CHECK
cleanup() {
  status=$?
  trap - EXIT
  if [[ $status -ne 0 ]] && declare -F note_failure >/dev/null; then note_failure release-check.sh "$tmp"; fi
  stop_tern
  [[ -z "$serve_pid" ]] || { kill "$serve_pid" 2>/dev/null || true; wait "$serve_pid" 2>/dev/null || true; }
  if [[ $status -eq 0 ]]; then rm -rf "$tmp"; else printf 'Release check smoke artifacts: %s\n' "$tmp" >&2; fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
source "$(dirname "$0")/ctl.sh"
ctl() { ctl_call "$@"; }
trace_failures

# A staged plugin/ folder as a release carries it, with a version older than any release.
mkdir -p "$tmp/plugin" "$tmp/dist" "$tmp/workspace"
fixture_plugins "$tmp"
copy_plugin "$tmp/plugin"
set_plugin_version "$tmp/plugin/plugin.toml" 0.0.1
printf '9.9.9\n' >"$tmp/dist/version.txt"

serve_dir "$tmp/dist" "$tmp/http.log"
export TERN_KATA_BASE_URL="$serve_url"
fetches() { grep -c 'GET /version.txt' "$tmp/http.log" || true; }
fetches_before=$(fetches)

# Headless Tern loads a plugin only from its fixtures folder, so the window half sees that folder as its own. What the
# plugin asks with `tern plugin dir` is answered by a stand-in on the window's PATH: the fixtures folder (the plugin is
# installed there) or the real plugins folder (it is linked to a checkout somewhere else). Anything else goes to tern.
real_tern=$(command -v tern)
mkdir -p "$tmp/stub-bin"
cat >"$tmp/stub-bin/tern" <<STUB
#!/bin/sh
if [ "\$1 \$2" = "plugin dir" ]; then echo asked >>"\$STUB_LOG"; printf '%s\n' "\$STUB_PLUGIN_DIR"; exit 0; fi
exec "$real_tern" "\$@"
STUB
chmod +x "$tmp/stub-bin/tern"
# Tern hands a plugin's child processes the environment of a login shell (`$SHELL -l -i -c env`), not its own PATH, so the
# stand-in is put first on PATH by a shell that only runs the command it is given.
cat >"$tmp/stub-bin/shell" <<'SHELL'
#!/bin/sh
while [ $# -gt 0 ]; do
  if [ "$1" = -c ]; then PATH="$(dirname "$0"):$PATH" exec /bin/sh -c "$2"; fi
  shift
done
exec /bin/sh
SHELL
chmod +x "$tmp/stub-bin/shell"
ln -sfn "$tmp/plugin" "$fixtures_dir/tern-kata"
installed_dir=$fixtures_dir

# Every load of the plugin asks `tern plugin dir` once, before it decides whether to check: the stand-in logs each ask, which
# is how a step that expects no toast knows the check has run, instead of waiting a fixed time for it.
asks_log="$tmp/plugin-dir-asks.log"
: >"$asks_log"
asks_before=0
mark_asks() { asks_before=$(wc -l <"$asks_log"); }
plugin_dir_asked() { [[ $(wc -l <"$asks_log") -gt $asks_before ]]; }
reload_plugin() { mark_asks; ctl plugins fixtures; }
start_tern() {
  mark_asks
  rm -f "$tmp/control.sock"
  PATH="$tmp/stub-bin:$PATH" SHELL="$tmp/stub-bin/shell" STUB_PLUGIN_DIR="$plugin_dir" STUB_LOG="$asks_log" tern serve --control "$tmp/control.sock" --out "$tmp/shots" --dir "$tmp/workspace" >"$tmp/tern.log" 2>&1 &
  pid=$!
  wait_for socket_ready "$pid" "$tmp/control.sock"
  ctl ready
  # Headless Tern loads plugins only from the fixtures folder: it holds a link to the plugin folder in use.
  ctl plugins fixtures
  # The start's own ask (before the first check decides) is logged: a reload's mark does not count it as its own.
  wait_for pump_until_asked
}
# Tern is let leave on its own after `quit` (it saves the plugins' stored state on the way out) before it is killed.
tern_gone() { ! kill -0 "$1" 2>/dev/null; }
stop_tern() {
  if [[ -n "$pid" ]]; then
    ctl quit >/dev/null 2>&1 || true
    wait_for -t 20 tern_gone "$pid" 2>/dev/null || true
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  pid=
  rm -f "$tmp/failure-reason" # a wait that gave up on a clean exit is tolerated
}
# Toasts are not terminal text, and timers and fetch callbacks run on frames: each poll pumps the Pane (a `run` line draws one).
printf 'run "true"\n' >"$tmp/pump.ctl"
pump() { ctl --file "$tmp/pump.ctl" >/dev/null; }
toast_after_pump() { tree_has "$1" || { pump; tree_has "$1"; }; }
expect_toast() { wait_for toast_after_pump "$1"; }
# No toast, once the check has run: the plugin has asked `tern plugin dir` since the last start or reload (it asks before it
# decides), and then 15 frames (each a pump and a 0.1 s sleep, so over 1.5 s) pass, which deliver the answer and run what it
# starts. A toast is looked for after every frame, since one can expire before the last. A fetch the check makes is
# counted by the caller.
pump_until_asked() { plugin_dir_asked || { pump; plugin_dir_asked; }; }
expect_no_toast() {
  local round
  wait_for pump_until_asked
  for round in {1..15}; do
    pump
    if tree_has "$1"; then printf 'unexpected toast: %s\n' "$1" >&2; printf 'unexpected toast: %s\n' "$1" >"$tmp/failure-reason"; return 1; fi
    sleep 0.1
  done
}
out_toast='tern-kata v9.9.9 is available (this window has v0.0.1)'
clear_kv() { find "$TERN_CONFIG_DIR" -name kv.json -delete; }
# The plugin's stored state: the file appears when the plugin first stores something, so a step that reads it waits for it.
kv_file() { kv=$(find "$TERN_CONFIG_DIR" -name kv.json | head -n1); [[ -n $kv ]]; }
# kv_has <key> <true|false>: the stored state has (or has not) the key; a read that catches the file mid-write tries again.
kv_has() { [[ $(jq --arg key "$1" 'has($key)' "$kv" 2>/dev/null) == "$2" ]]; }
kv_toasted_once() { jq -e '(.["release_check.toasted"] | type == "string") and .["release_check.toasted_times"] == 1' "$kv" >/dev/null 2>&1; }


# Installed (the plugin dir the plugin is told holds it), newer release: one toast at window start.
plugin_dir="$installed_dir"
start_tern
expect_toast "$out_toast"
[[ $(fetches) -eq $((fetches_before + 1)) ]]
stop_tern

# A restart within the day neither fetches nor toasts.
start_tern
expect_no_toast "$out_toast"
[[ $(fetches) -eq $((fetches_before + 1)) ]]
stop_tern

# A plugin reload runs the plugin again without a window start: with the stored state gone it checks again.
start_tern
clear_kv
reload_plugin
fetched_twice() { [[ $(fetches) -eq $((fetches_before + 2)) ]] || { pump; [[ $(fetches) -eq $((fetches_before + 2)) ]]; }; }
wait_for fetched_twice
stop_tern

# A pending key naming this plugin's own version, left behind by a plugin step that ended well (done), toasts after a
# reload and is cleared.
start_tern
wait_for kv_file
jq -n --argjson at "$(date +%s)" '{"update.pending": {version: "0.0.1", at: $at, done: true}, "release_check.last": $at}' >"$kv"
reload_plugin
expect_toast 'Updated the tern-kata plugin to v0.0.1.'
wait_for kv_has update.pending false
stop_tern

# A step that outlives the reload ends as an event, which reports it. A key not marked done means the step
# is still running: the reload alone says nothing and leaves the key for the event.
start_tern
wait_for kv_file
jq -n --argjson at "$(date +%s)" '{"update.pending": {version: "0.0.1", at: $at}, "release_check.last": $at}' >"$kv"
reload_plugin
expect_no_toast 'Updated the tern-kata plugin'
wait_for kv_has update.pending true
stop_tern

# The variable keeps checks off, though the stored state is gone.
clear_kv
TERN_KATA_NO_UPDATE_CHECK=1 start_tern
expect_no_toast "$out_toast"
[[ $(fetches) -eq $((fetches_before + 2)) ]]
stop_tern

# A linked plugin never checks, and the toggle command says why.
plugin_dir="$TERN_CONFIG_DIR/plugins"
clear_kv
start_tern
expect_no_toast "$out_toast"
[[ $(fetches) -eq $((fetches_before + 2)) ]]
printf 'palette "Toggle update checks"\nkey Enter\n' >"$tmp/palette.ctl"
ctl --file "$tmp/palette.ctl"
expect_toast 'A linked plugin never checks'
stop_tern

# A release toasts at two checks an hour apart, since Tern drops an info toast that arrives under an error toast, and never
# at a third. The checks an hour later are made by moving the stored last check back while Tern is stopped.
plugin_dir="$installed_dir"
clear_kv
fetches_now=$(fetches)
start_tern
expect_toast "$out_toast"
# The toasted version stays a bare string, which plugins from before the second toast read; the count has its own key.
wait_for kv_file
wait_for kv_toasted_once
stop_tern
an_hour_ago() {
  local kv
  kv=$(find "$TERN_CONFIG_DIR" -name kv.json)
  jq --argjson at "$(($(date +%s) - 3700))" '.["release_check.last"] = $at' "$kv" >"$kv.new" && mv "$kv.new" "$kv"
}
an_hour_ago
start_tern
expect_toast "$out_toast"
[[ $(fetches) -eq $((fetches_now + 2)) ]]
stop_tern
an_hour_ago
start_tern
fetched_third() { [[ $(fetches) -eq $((fetches_now + 3)) ]] || { pump; [[ $(fetches) -eq $((fetches_now + 3)) ]]; }; }
wait_for fetched_third
expect_no_toast "$out_toast"
stop_tern
printf '\nRelease check smoke passed\n'
