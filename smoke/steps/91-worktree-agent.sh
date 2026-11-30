# w then Shift+G on an Issue whose workspace is a git repository starts a Background agent in the Issue worktree: a git linked
# worktree beside the repository on the branch omp/<short id>-<title slug>, tracking the repository's branch, with the kata binding
# copied into it. The agent's block runs with the worktree as its working directory, the Notice says where it started, agents.json
# holds the worktree, branch and backend, the Issue carries work.branch, and the Agent card's row for the agent ends with the branch
# and its worktree line names the branch and the backend. agent.toml's `isolation = "worktree"` forces git, whatever is on the Tern PATH.
# Once the agent is stopped, a commit in the worktree keeps the automatic cleanup from taking it, and Shift+W then y removes it (the
# branch stays, being unmerged) and the card's worktree line is gone.
# A stand-in script from agent.toml's `command` plays omp (only the block's command line and working directory are checked), and the
# Pane's blocks live on a session daemon of the step's own, as in the Background agent step (77) (its header says why).
wa_root="$tmp/worktree-agent"
wa_repo="$wa_root/demo"
wa_config="$tmp/wa-config"
wa_state="$tmp/wa-state"
wa_sock="$tmp/wa-daemon.sock"
wa_standin="$tmp/wa-omp"
mkdir -p "$wa_repo" "$wa_config/tern-kata" "$wa_state"
# isolation = "worktree" keeps the step on git worktrees on a host whose Tern PATH has ovnfs, which would make an ovnfs checkout.
printf 'name = "omp"\nisolation = "worktree"\ncommand = ["%s"]\n' "$wa_standin" >"$wa_config/tern-kata/agent.toml"
printf '#!/bin/sh\ntrap "kill \\$!" TERM\nsleep 600 &\nwait\n' >"$wa_standin"
chmod +x "$wa_standin"
wa_git() { git -C "$wa_repo" -c user.name=Smoke -c user.email=smoke@example.invalid -c commit.gpgsign=false "$@"; }
wa_tern() { TERN_DAEMON_SOCKET="$wa_sock" tern "$@"; }
wa_daemon_pid=
wa_stop() {
  [[ -z "$wa_daemon_pid" ]] || { kill "$wa_daemon_pid" 2>/dev/null || true; wait "$wa_daemon_pid" 2>/dev/null || true; }
  wa_daemon_pid=
  pkill -f -- "$wa_standin" 2>/dev/null || true
  # The step's own worktree, as the repository knows it; the folders go with $tmp.
  wa_git worktree remove --force "$wa_root/demo-worktrees/omp-${wa_short:-none}-smoke-worktree-agent" 2>/dev/null || true
  wa_git worktree prune 2>/dev/null || true
}
trap 'wa_status=$?; wa_stop; set +e; (exit $wa_status); cleanup' EXIT
wa_git init -q -b main
printf 'demo\n' >"$wa_repo/README.md"
wa_git add README.md
wa_git commit -q -m "first"
kata --workspace "$wa_repo" init --project smokewt --json >/dev/null
kata --workspace "$wa_repo" create "Smoke worktree agent" --body "Started with w then Shift+G" --json >"$tmp/wa-issue.json"
wa_uid=$(jq -r '.issue.uid' "$tmp/wa-issue.json")
wa_short=$(jq -r '.issue.short_id' "$tmp/wa-issue.json")
wa_branch="omp/$wa_short-smoke-worktree-agent"
wa_path="$wa_root/demo-worktrees/omp-$wa_short-smoke-worktree-agent"
wa_row="[data-id='main.columns.list.issues.$wa_uid']"

tern daemon --socket "$wa_sock" >"$tmp/wa-daemon.log" 2>&1 &
wa_daemon_pid=$!
wait_for socket_ready "$wa_daemon_pid" "$wa_sock"
# The daemon exits once idle: the block the Pane stands in keeps it up.
wa_pane=$(wa_tern new session wa-pane --json -- sleep 600 | jq -r '.block')

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP TERN_DAEMON_SOCKET=%s TERN_PANE=%s XDG_CONFIG_HOME=%s XDG_STATE_HOME=%s KATA_HOME=%s %s/tern-kata)"\n' "$wa_repo" "$wa_sock" "$wa_pane" "$wa_config" "$wa_state" "$KATA_HOME" "$tmp" >"$tmp/wa-launch.ctl"
ctl --file "$tmp/wa-launch.ctl"
expect_tree "$wa_row" '.ok and .count == 1'
ctl click "$wa_row"

ctl key w
expect_tree "[data-id^='layer.agent']" '.ok and .count >= 1'
# The footer's New agent group offers the three Shift starts on a row of their own below Split, Tab and Background.
expect_tree "[data-id='layer.agent.foot.new-worktree.buttons.worktree-background']" '.ok and .count == 1 and (.nodes[0].text | contains("Background in worktree"))'
ctl key G
expect_tree "[data-id\$='.notice']" '.ok and .count == 1 and (.nodes[0].text | contains("Started an agent on") and contains("in the background, in worktree '"$wa_branch"'"))'

# The worktree is beside the repository, on the Issue's branch, which tracks the repository's branch.
[[ $(git -C "$wa_path" symbolic-ref --short HEAD) == "$wa_branch" ]]
[[ $(git -C "$wa_path" rev-parse --abbrev-ref '@{u}') == main ]]
[[ $(git -C "$wa_path" rev-parse HEAD) == "$(git -C "$wa_repo" rev-parse HEAD)" ]]
wa_git worktree list --porcelain | grep -qx "worktree $wa_path"
# git does not track the Binding, so the Pane copied it for the agent's kata commands.
[[ -f "$wa_path/.kata.toml" ]] && cmp -s "$wa_repo/.kata.toml" "$wa_path/.kata.toml"

# The agent's block runs in the worktree.
wa_block=$(jq -r '.agents[0].block' "$wa_state/tern-kata/agents.json")
wa_cwd=$(wa_tern ls --json | jq -r --arg b "$wa_block" '[.sessions[].tabs[].blocks[] | select(.id == ($b | tonumber)) | .cwd][0]')
[[ $wa_cwd == "$wa_path" ]]
# agents.json (the Agent mapping) holds where it works.
jq -e --arg path "$wa_path" --arg branch "$wa_branch" '.agents | length == 1 and .[0].worktree == $path and .[0].branch == $branch and .[0].backend == "git" and .[0].background == true' \
  "$wa_state/tern-kata/agents.json" >/dev/null
# The Issue records the branch.
[[ $(kata --workspace "$wa_repo" show "$wa_uid" --json | jq -r '.issue.metadata["work.branch"]') == "$wa_branch" ]]

# The Agent card's row for the agent ends with the branch.
ctl key w
expect_tree "[data-id^='layer.agent']" '.ok and .count >= 1'
expect_tree "[data-id^='layer.agent.list']" '.ok and (.nodes | map(.text) | join(" ") | contains(" · '"$wa_branch"'"))'
# The card's worktree line names the branch and the backend.
expect_tree "[data-id='layer.agent.worktree']" '.ok and .count == 1 and (.nodes[0].text | contains("worktree '"$wa_branch"'") and contains("git"))'
# The worktree has a commit its base lacks, so stopping the last agent leaves it to Shift+W.
git -C "$wa_path" -c user.name=Smoke -c user.email=smoke@example.invalid -c commit.gpgsign=false commit -q --allow-empty -m "work"
ctl key x
expect_tree "[data-id^='layer.agent']" '.ok and (.nodes | map(.text) | join(" ") | contains("Stop the agent on"))'
ctl key y
expect_tree "[data-id^='layer.agent']" '.ok and .count == 0'
[[ -d "$wa_path" ]]
ctl key w
expect_tree "[data-id='layer.agent.worktree']" '.ok and .count == 1 and (.nodes[0].text | contains("1 ahead"))'
# Shift+W asks, y removes the worktree through the Pane (git's plain removal, never forced); the unmerged branch stays.
ctl key W
expect_tree "[data-id^='layer.agent']" '.ok and (.nodes | map(.text) | join(" ") | contains("Remove worktree '"$wa_branch"'?"))'
ctl key y
expect_tree "[data-id\$='.notice']" '.ok and .count == 1 and (.nodes[0].text | contains("Removed worktree '"$wa_branch"'") and contains("kept: not merged"))'
[[ ! -e "$wa_path" ]]
[[ -n $(wa_git branch --list "$wa_branch") ]]
if wa_git worktree list --porcelain | grep -qx "worktree $wa_path"; then exit 1; fi
# The card's worktree line is gone.
ctl key w
expect_tree "[data-id^='layer.agent']" '.ok and .count >= 1'
expect_tree "[data-id='layer.agent.worktree']" '.ok and .count == 0'
ctl key Escape
expect_tree "[data-id^='layer.agent']" '.ok and .count == 0'
quit_app
wa_stop
trap cleanup EXIT
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
