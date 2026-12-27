# Closing a Pane that runs tern-kata with confirm_quit on: Tern asks, and once the user confirms no tern-kata
# process is left, also with the live stream open or the daemon unreachable. With confirm_quit off Tern closes the Pane without asking.
# Each tern-kata runs in a tab of its own, so the Pane the next steps use is untouched. Own Issue; it cleans up.
pc_now() { date +%s%N; }
pc_pids() { pgrep -f "^$tmp/tern-kata" | sort | paste -sd' ' - || true; }
# Types $1 in the shell of a new tab.
pc_run() {
  ctl 'tab new' >/dev/null
  ctl ready >/dev/null
  printf 'run %s\n' "$(jq -rn --arg command "$1" '$command | @json')" >"$tmp/pc-run.ctl"
  ctl --file "$tmp/pc-run.ctl" >/dev/null
}
# Starts tern-kata in a new tab with the extra environment $1 and sets pc_pid to its process.
pc_start() {
  local before=" $(pc_pids) " pid
  pc_run "(cd $tmp/workspace && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP $1 KATA_HOME=$KATA_HOME $tmp/tern-kata)"
  pc_pid=
  pc_started() {
    for pid in $(pc_pids); do [[ $before == *" $pid "* ]] || pc_pid=$pid; done
    [[ -n $pc_pid ]]
  }
  wait_for pc_started && return 0
  printf 'tern-kata did not start in the new tab\n' >&2
  return 1
}
# Tern's close prompt: since Tern 0.9.12 its own dialog in the window, no longer a native one in `ctl system`. Tern 0.9.55's
# dialog no longer matches [role='dialog'], so the class alone finds it.
pc_dialog=".mdl-alert"
# Prints the milliseconds since $2 until process $1 is gone; it fails after wait_limit seconds. Callers that bound the time
# (pc_confirm: under 2 s) check the printed value; the others only report it.
pc_gone_ms() {
  while [[ " $(pc_pids) " == *" $1 "* ]]; do
    if (( $(pc_now) - $2 > wait_limit * 1000000000 )); then printf 'tern-kata %s still running %s s after the close\n' "$1" "$wait_limit" >&2; return 1; fi
    sleep 0.005
  done
  echo $(( ($(pc_now) - $2) / 1000000 ))
}
# Confirms the open prompt and requires the tab to be gone, tern-kata $1 to end within 2 s and no other to remain.
pc_confirm() {
  local start gone
  start=$(pc_now)
  ctl click "$pc_dialog .mdl-go" >/dev/null
  gone=$(pc_gone_ms "$1" "$start")
  (( gone < 2000 )) || { printf 'tern-kata took %s ms to end after confirming\n' "$gone" >&2; return 1; }
  [[ $(pc_pids) == "$pc_main_pids" ]] || { printf 'tern-kata processes left: %s, want %s\n' "$(pc_pids)" "$pc_main_pids" >&2; return 1; }
  expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
  [[ $(ctl state | jq '.tabs | length') == "$pc_tabs" ]]
  printf 'tern-kata gone %s ms after confirming\n' "$gone"
}

pc_tabs=$(ctl state | jq '.tabs | length')
pc_main_pids=$(pc_pids)
[[ -n $pc_main_pids ]]
ctl confirm-close running >/dev/null

# The headless Linux runner sends meta for the close chord's ctrl.
pc_chord=meta+shift+w

# kata's [tui] confirm_quit is on while Panes start, so Tern asks before closing them; the smoke home's off is put back below.
printf '[tui]\nconfirm_quit = true\n' >"$KATA_HOME/config.toml"

# tern-kata with its live stream open: an Issue made outside shows in the list, so the stream is up.
pc_start ""
expect_tree "[data-id^='main.columns.list.issues.']" '.ok and .count > 0'
kata --workspace "$tmp/workspace" create "Smoke close live Issue" --json >"$tmp/pc-live.json"
pc_live=$(jq -r '.issue.uid' "$tmp/pc-live.json")
expect_tree "[data-id\$='.$pc_live']" '.ok and .count == 1'
ctl key "$pc_chord" >/dev/null
expect_tree "$pc_dialog" '.ok and .count == 1'

# Confirming ends it at once and leaves no tern-kata behind.
pc_confirm "$pc_pid"
kata --workspace "$tmp/workspace" delete "$pc_live" --force --confirm "DELETE smoke#$(jq -r '.issue.short_id' "$tmp/pc-live.json")" --json >/dev/null

# tern-kata waiting on an unreachable daemon is asked about too, and ends as fast.
pc_start "KATA_SERVER=http://127.0.0.1:1"
expect_tree "[data-id='main.error']" '.ok and .count == 1'
ctl key "$pc_chord" >/dev/null
expect_tree "$pc_dialog" '.ok and .count == 1'
pc_confirm "$pc_pid"

# With confirm_quit off at the Pane's start Tern closes the Pane without asking and no tern-kata is left.
printf '[tui]\nconfirm_quit = false\n' >"$KATA_HOME/config.toml"
pc_start ""
expect_tree "[data-id^='main.columns.list.issues.']" '.ok and .count > 0'
pc_closed_start=$(pc_now)
ctl key "$pc_chord" >/dev/null
printf 'tern-kata gone %s ms after the close chord\n' "$(pc_gone_ms "$pc_pid" "$pc_closed_start")"
expect_tree "$pc_dialog" '.ok and .count == 0'
[[ $(pc_pids) == "$pc_main_pids" ]]
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
[[ $(ctl state | jq '.tabs | length') == "$pc_tabs" ]]

ctl confirm-close never >/dev/null
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
[[ $(ctl state | jq '.tabs | length') == "$pc_tabs" ]]
