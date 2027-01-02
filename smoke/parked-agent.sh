#!/usr/bin/env bash
# An agent parked in a window attached from another machine: the kata Pane runs on a session daemon this window reaches as a remote
# host, where Tern refuses `tern unpark`, so the Pane has the window's plugin bring the agent back (askWindowToUnpark, promptfile.unparkAsk).
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/plugin-window.sh"

# omp's stand-in reports a paused progress, by which Tern takes its block for an agent.
standin="$tmp/bin/stand-in-omp"
printf '#!/bin/sh\nprintf "\\033]9;4;4;50\\007"\nexec sleep 600\n' >"$standin"
chmod +x "$standin"
mkdir -p "$XDG_CONFIG_HOME/tern-kata"
printf 'command = ["%s"]\n' "$standin" >"$XDG_CONFIG_HOME/tern-kata/agent.toml"
agents="$XDG_STATE_HOME/tern-kata/agents.json"

agent_is() { [[ -s $agents ]] && jq -e ".agents | length == 1 and (.[0] | $1)" "$agents" >/dev/null; }
parked_are() { [[ $(ctl state | jq '.park.cards | length') == "$1" ]]; }
focused_is() { [[ $(focused_id) == "$1" ]]; }
tab_panes_are() { [[ $(ctl state | jq '[.tabs[] | select(.active)][0].panes') == "$1" ]]; }

remote_loopback loop
ctl ready
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
pane=$(focused_id)
(( pane >= 1 << 44 )) || die "remote Pane id $pane carries no host tag"
# The host is a session daemon inside the window's process, on a socket in a folder of its own.
# A try remote_loopback gave up on may have left an earlier one, so the last is taken.
host_sock=$(printf '%s\n' "${TMPDIR:-/tmp}/tern-loopback-$pid"-*/daemon.sock | sort -V | tail -n 1)
[[ -S $host_sock ]] || die "no socket of the loopback host: $host_sock"
host_tern() { TERN_DAEMON_SOCKET="$host_sock" tern "$@"; }
run_in_shell "TERN_DAEMON_SOCKET=$host_sock tern-kata"
ctl plugins expect '"Plugin second body"'

start_error="Cannot start an agent on"
no_start_error() { ! tree_has "$start_error"; }
# Any key takes the Pane's Notice away, so once it is gone after `w`, an error seen later is from this `g`.
press_start() {
  ctl key w
  wait_for no_start_error
  ctl key g
}
# The Pane asks Tern once: on a loaded machine `tern ls` can time out, and then the keys are pressed again.
agent_started() {
  local reason
  # agents.json has the agent before the Pane knows of it, and a card opened in between may list none for Enter to go to.
  agent_is '.background and (.open | not)' && tree_has "Started an agent on" && return
  reason=$(ctl tree | jq -r --arg error "$start_error" 'first(.. | strings | select(contains($error))) // empty')
  [[ -n $reason ]] || return 1
  [[ $reason == *"exit status 124: tern ls: "*"timed out"* ]] || die "$reason"
  printf 'tern ls timed out; pressing the keys again: %s\n' "$reason" >&2
  press_start
  return 1
}
press_start
wait_for agent_started
ctl key w
ctl key Enter
wait_for agent_is '.open'
wait_for tab_panes_are 2
ctl state | jq -c '{focused, tabs}'
block=$(jq -r '.agents[0].block' "$agents")
pane_block=$(jq -r '.agents[0].pane_block' "$agents")
# Where the host has the agent: "<session>/tab" or "<session>/parked".
agent_at() {
  [[ $(host_tern ls --json | jq -r --argjson b "$block" '[.sessions[] as $s | ($s.tabs[] | select(any(.blocks[]; .id == $b)) | "\($s.name)/tab"),
    ($s.parked[]? | select(.id == $b) | "\($s.name)/parked")] | join(" ")') == "$1" ]]
}
focus_left_pane() { ! focused_is "$pane"; }
# Parks the agent and goes back to the kata Pane. `ctl focus` would wait for a prompt the agent never shows.
park_agent() {
  host_tern focus "$block"
  wait_for focus_left_pane
  ctl park
  wait_for parked_are 1
  wait_for agent_at Default/parked
  host_tern focus "$pane_block"
  wait_for focused_is "$pane"
}

# Enter in the Agent card goes to the parked agent.
park_agent
if LC_ALL=C LANGUAGE=en host_tern unpark "$block" 2>"$tmp/unpark.err"; then die "Tern did not refuse the unpark, so nothing here tests the window's way"; fi
grep -q 'no Tern window on this machine' "$tmp/unpark.err" || die "unpark: $(cat "$tmp/unpark.err")"
ctl key w
ctl key Enter
wait_for parked_are 0
wait_for focus_left_pane
wait_for agent_at Default/tab
# The window took the request: it shows no file block.
tab_panes_are 2 || die "blocks in the tab: $(ctl state | jq -c '.tabs')"

# b sends the parked agent back to the hidden session.
park_agent
ctl key w
ctl key b
wait_for agent_at "kata agents/tab"
wait_for agent_is '.background and (.open | not)'
wait_for tab_panes_are 1
parked_are 0 || die "still parked: $(ctl state | jq -c '.park.cards')"
check_run_log
