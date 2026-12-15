# `tern-kata start <ref>` from a shell starts a background agent with no Pane involved: a block in the hidden session "kata agents"
# with its tab named project#id, an agents.json entry marked background and not open, and a Pane launched afterwards lists it on
# the Agent card and shows the Agent badge on the Issue's row. A refused start (a closed Issue) writes nothing, prints one
# line and exits 1; `--split` with no TERN_PANE is refused the same way.
# The Pane-less Team drive is in smoke/team-drive.sh, the script that links the plugin's host half (no step has it linked).
# The stand-in command and the daemon of the step's own are as in the Background agent step (77); its header says why.
ca_dir="$tmp/workspace"
ca_config="$tmp/ca-config"
ca_state="$tmp/ca-state"
ca_sock="$tmp/ca-daemon.sock"
ca_standin="$tmp/ca-omp"
mkdir -p "$ca_config/tern-kata" "$ca_state"
printf 'command = ["%s"]\n[projects.smoke]\ncheckout = "%s"\n' "$ca_standin" "$ca_dir" >"$ca_config/tern-kata/agent.toml"
printf '#!/bin/sh\ntrap "kill \\$!" TERM\nsleep 600 &\nwait\n' >"$ca_standin"
chmod +x "$ca_standin"
ca_tern() { TERN_DAEMON_SOCKET="$ca_sock" tern "$@"; }
# The shell the CLI runs from: no Pane (no TERN_PANE), the step's own daemon, config and state.
ca_cli() {
  env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP -u TERN_PANE TERN_DAEMON_SOCKET="$ca_sock" \
    XDG_CONFIG_HOME="$ca_config" XDG_STATE_HOME="$ca_state" KATA_HOME="$KATA_HOME" "$tmp/tern-kata" "$@"
}
ca_daemon_pid=
ca_stop() {
  [[ -z "$ca_daemon_pid" ]] || { kill "$ca_daemon_pid" 2>/dev/null || true; wait "$ca_daemon_pid" 2>/dev/null || true; }
  ca_daemon_pid=
  pkill -f -- "$ca_standin" 2>/dev/null || true
}
trap 'ca_status=$?; ca_stop; set +e; (exit $ca_status); cleanup' EXIT
tern daemon --socket "$ca_sock" >"$tmp/ca-daemon.log" 2>&1 &
ca_daemon_pid=$!
wait_for socket_ready "$ca_daemon_pid" "$ca_sock"
# The daemon exits once idle: the block the Pane stands in keeps it up.
ca_pane=$(ca_tern new session ca-pane --json -- sleep 600 | jq -r '.block')

kata --workspace "$ca_dir" create "Smoke shell start" --body "Begun from a shell" --json >"$tmp/ca-issue.json"
ca_uid=$(jq -r '.issue.uid' "$tmp/ca-issue.json")
ca_short=$(jq -r '.issue.short_id' "$tmp/ca-issue.json")
ca_row="[data-id='main.columns.list.issues.$ca_uid']"

ca_out=$(cd "$ca_dir" && ca_cli start "smoke#$ca_short")
grep -q 'Started an agent on' <<<"$ca_out" && grep -q 'background' <<<"$ca_out" || { echo "start said: $ca_out" >&2; exit 1; }
ca_tabs() { ca_tern ls --json | jq -c '[.sessions[] | select(.name == "kata agents") | .tabs[] | {name, blocks: [.blocks[].id]}]'; }
ca_tab_there() { ca_tabs | jq -e --arg n "smoke#$ca_short" '[.[] | select(.name == $n)] | length == 1' >/dev/null 2>&1; }
wait_for ca_tab_there || { printf 'no tab smoke#%s: %s\n' "$ca_short" "$(ca_tabs)" >&2; exit 1; }
ca_block=$(ca_tabs | jq -r --arg n "smoke#$ca_short" '.[] | select(.name == $n) | .blocks[0]')
jq -e --arg block "$ca_block" --arg uid "$ca_uid" '.agents | length == 1 and .[0].block == $block and .[0].issue_uid == $uid and .[0].background == true and .[0].open == false' \
  "$ca_state/tern-kata/agents.json" >/dev/null

# A closed Issue is refused with one line on stderr, exit 1, and nothing more starts.
kata --workspace "$ca_dir" create "Smoke shell refusal" --json >"$tmp/ca-closed.json"
ca_closed=$(jq -r '.issue.short_id' "$tmp/ca-closed.json")
kata --workspace "$ca_dir" close "smoke#$ca_closed" --done --message "closed for the smoke of the CLI agent start" --evidence "external:smoke" >/dev/null
if ca_err=$(cd "$ca_dir" && ca_cli start "smoke#$ca_closed" 2>&1 >/dev/null); then echo "start on a closed Issue succeeded" >&2; exit 1; fi
[[ $(wc -l <<<"$ca_err") -eq 1 ]]
jq -e '.agents | length == 1' "$ca_state/tern-kata/agents.json" >/dev/null
# --split names the caller's block (TERN_PANE): with none it is refused before anything starts.
if ca_err=$(cd "$ca_dir" && ca_cli start "smoke#$ca_short" --split 2>&1 >/dev/null); then echo "start --split with no TERN_PANE succeeded" >&2; exit 1; fi
grep -q 'TERN_PANE' <<<"$ca_err"
jq -e '.agents | length == 1' "$ca_state/tern-kata/agents.json" >/dev/null

# A Pane launched now lists the agent.
quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP TERN_DAEMON_SOCKET=%s TERN_PANE=%s XDG_CONFIG_HOME=%s XDG_STATE_HOME=%s KATA_HOME=%s %s/tern-kata)"\n' "$ca_dir" "$ca_sock" "$ca_pane" "$ca_config" "$ca_state" "$KATA_HOME" "$tmp" >"$tmp/ca-launch.ctl"
ctl --file "$tmp/ca-launch.ctl"
expect_tree "$ca_row" '.ok and .count == 1'
expect_tree "$ca_row" '.ok and (.nodes[0].text | contains("agent"))'
ctl click "$ca_row"
ctl key w
expect_tree "[data-id^='layer.agent']" '.ok and .count >= 1'
expect_tree "[data-id^='layer.agent.list']" '.ok and (.nodes | map(.text) | join(" ") | contains("background"))'
ctl key Escape
expect_tree "[data-id^='layer.agent']" '.ok and .count == 0'
quit_app
ca_stop
trap cleanup EXIT
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
