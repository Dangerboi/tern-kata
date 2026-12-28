#!/usr/bin/env bash
# A Team is driven with no kata Pane: `tern-kata team start --limit 1` starts a Coordinator and one child, and when that child's
# agent exits the plugin's host half (`team drive`, asked every poll) starts the next ready child. No window is ever opened, so no
# Pane exists to drive. Own temp state and daemon.
# The stand-in agent is a script named omp (a Team needs an omp command): it records what it was started on, the Coordinator
# stays up, and a child runs until the step releases it. Its folder is on the PATH of the daemon's blocks (a block's shell
# searches it for `tern-kata` and `omp`); the host half finds `tern-kata` through TERN_KATA_INSTALL_DIR, not through a PATH.
# Usage: smoke/team-drive.sh [path to a built tern-kata]
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo team-drive.sh >"$tmp/smoke-running"
daemon_pid=
tern_bin=$(command -v tern)
export CGO_ENABLED=0 KATA_HOME="$tmp/kata" TERN_CONFIG_DIR="$tmp/config" TERN_DAEMON_SOCKET="$tmp/daemon.sock"
export STENCIL_LOG_DIR="$tmp/logs" XDG_CONFIG_HOME="$tmp/xdg-config" XDG_STATE_HOME="$tmp/xdg-state"
export STENCIL_LOG=warn,tern::plugin=debug,stencil_tern=info,tern=info
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP TERN_PANE TERN_PANE_SOCKET TERN_WINDOW_SOCKET
cleanup() {
  status=$?
  trap - EXIT
  [[ -z "$daemon_pid" ]] || { kill "$daemon_pid" 2>/dev/null || true; wait "$daemon_pid" 2>/dev/null || true; }
  # The stand-ins the daemon's death left behind are the smoke's own: their script lies in $tmp.
  pkill -f -- "$tmp/bin/omp" 2>/dev/null || true
  tern plugin unlink tern-kata >/dev/null 2>&1 || true
  kata daemon stop >/dev/null 2>&1 || true
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -eq 0 ]]; then rm -rf "$tmp"; else printf 'Team drive smoke artifacts: %s\n' "$tmp" >&2; [[ ! -f "$STENCIL_LOG_DIR/tern-daemon.log" ]] || tail -n 40 "$STENCIL_LOG_DIR/tern-daemon.log" >&2; fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
source "$repo/smoke/ctl.sh"
mkdir -p "$tmp/bin" "$tmp/workspace" "$tmp/release" "$XDG_CONFIG_HOME/tern-kata" "$XDG_STATE_HOME"
if [[ $# -gt 0 ]]; then cp "$1" "$tmp/bin/tern-kata"; else (cd "$repo" && go build -buildvcs=false -o "$tmp/bin/tern-kata" ./cmd/tern-kata); fi
export TERN_KATA_INSTALL_DIR="$tmp/bin"
started="$tmp/started"
: >"$started"
cat >"$tmp/bin/omp" <<SH
#!/bin/sh
# The last word is the prompt file, @path.
for last; do :; done
prompt=\${last#@}
ref=\$(sed -n 's/^Issue: \([^ ]*\) - .*/\1/p' "\$prompt" | head -n 1)
if grep -q 'You are the coordinator' "\$prompt"; then
  echo "coordinator \$ref" >>"$started"
  trap 'kill \$!' TERM
  sleep 600 &
  wait
  exit 0
fi
echo "child \$ref" >>"$started"
while [ ! -e "$tmp/release/\${ref#*#}" ]; do sleep 0.2; done
SH
chmod +x "$tmp/bin/omp"
printf 'actor = "smoke"\ncommand = ["omp"]\n[projects.smoke]\ncheckout = "%s"\n' "$tmp/workspace" >"$XDG_CONFIG_HOME/tern-kata/agent.toml"

kata_daemon_start
kata --workspace "$tmp/workspace" init --project smoke --json >/dev/null
parent=$(kata --workspace "$tmp/workspace" create "Smoke team parent" --json | jq -r '.issue.short_id')
for name in first second; do
  kata --workspace "$tmp/workspace" create "Smoke team $name child" --parent "$parent" --json >/dev/null
done

# Tern runs a block's program with the PATH its login shell builds (the environment capture), and no profile of this machine
# lists the folder of the stand-in and of tern-kata. SHELL names a bash that puts that folder first on every -c command it runs,
# the capture included; the daemon's own PATH stays short, as a desktop launcher leaves it. Tern then starts the program through
# the account's zsh, and where ~/.zshenv loads ~/.profile (the WSL gate host) that puts ~/.local/bin, and so the real omp, ahead
# of the folder again: ZDOTDIR gives that zsh a .zshenv of its own that restores the order.
cat >"$tmp/shell" <<SH
#!/bin/bash
args=()
while [ \$# -gt 0 ]; do
  if [ "\$1" = -c ]; then args+=(-c "PATH=$tmp/bin:\\\$PATH; \$2"); shift 2; else args+=("\$1"); shift; fi
done
exec /bin/bash "\${args[@]}"
SH
chmod +x "$tmp/shell"
mkdir -p "$tmp/zdotdir"
printf 'PATH=%s:$PATH\n' "$tmp/bin" >"$tmp/zdotdir/.zshenv"
env ZDOTDIR="$tmp/zdotdir" SHELL="$tmp/shell" PATH=/usr/bin:/bin TERN_EXE="$tern_bin" "$tern_bin" daemon --socket "$TERN_DAEMON_SOCKET" >"$tmp/daemon.out" 2>&1 &
daemon_pid=$!
wait_for socket_ready "$daemon_pid" "$TERN_DAEMON_SOCKET"
# A block that stays keeps the daemon from stopping as idle before the Coordinator's block exists.
tern new session holder --json -- sleep 3600 >/dev/null
mkdir -p "$tmp/plugin"
copy_plugin "$tmp/plugin"
(cd "$tmp/plugin" && tern plugin link . --json >/dev/null)
tern plugin reload tern-kata >/dev/null

cli() { (cd "$tmp/workspace" && "$tmp/bin/tern-kata" "$@"); }
out=$(cli team start "smoke#$parent" --limit 1 --no-worktrees --json)
jq -e --arg parent "smoke#$parent" '.ParentRef == $parent and .State == "running" and .Limit == 1' <<<"$out" >/dev/null || { echo "team start printed: $out" >&2; exit 1; }
count_started() { grep -c "^$1 " "$started" || true; }
started_at_least() { (( $(count_started "$1") >= $2 )); }
# team start runs one drive at once: the Coordinator and the first child are up without waiting for a poll.
wait_for started_at_least coordinator 1
wait_for started_at_least child 1
first=$(sed -n 's/^child //p' "$started")
# The Team as `team <ref> --json` shows it: the one child that runs has an agent, the other waits its turn, and no second child
# has started beside the first (the limit is 1).
team_json() { cli team "smoke#$parent" --json; }
team_json | jq -e --arg first "$first" '.Children | length == 2 and (map(select(.Ref == $first and .State == "agent")) | length == 1) and (map(select(.State == "queued")) | length == 1)' >/dev/null || { team_json >&2; exit 1; }
[[ $(count_started child) -eq 1 ]] || { echo "a second child started beside the first" >&2; cat "$started" >&2; exit 1; }
# The first child's agent exits. No Pane exists: the host half's drive, once a poll (10 s), starts the next ready child. The
# wait proves a bound in which three or four looks fit: on a busy machine one run had no second child in 25 s and another a
# drive that failed once.
drive_wait=45
# The bound is for a host half that is driving this Team. Two more drives that succeed (their debug lines) come first: the first
# may have begun before the Team was up, and one runs at a time, so the second began after this count.
drives() { grep -c 'the team drive ran' "$STENCIL_LOG_DIR/tern-daemon.log" || true; }
drives_before=$(drives)
drove_twice() { (( $(drives) >= drives_before + 2 )); }
wait_for drove_twice || { echo "the host half logged no two team drives that ran with the Team up" >&2; exit 1; }
touch "$tmp/release/${first#*#}"
second_up() { (( $(count_started child) >= 2 )); }
wait_for -t "$drive_wait" second_up || { echo "no second child started within $drive_wait s of the first one's exit" >&2; cat "$started" >&2; exit 1; }
second=$(sed -n 's/^child //p' "$started" | tail -n 1)
[[ $second != "$first" ]]
second_running() { team_json | jq -e --arg second "$second" '.Children | map(select(.Ref == $second and .State == "agent")) | length == 1' >/dev/null; }
wait_for second_running || { team_json >&2; exit 1; }
printf 'Team drive smoke passed: team start made a Coordinator and one child, and with no Pane the host half started the next child after the first one'"'"'s agent exited\n'
