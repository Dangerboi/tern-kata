#!/usr/bin/env bash
# A Crunch run from the shell, with no window and no Pane: `tern-kata crunch` starts a lead, this script drives it through
# `tern-kata crunch-lead` as the lead would, and the run is checked in Kata. A second run loses its lead while an Issue is
# worked: the plugin's host half (`team drive`, asked every poll) pauses it, `tern-kata crunch` gives it a new lead, and
# `crunch stop` ends it. Own temp state and daemon.
# The stand-in agent is a script named omp (a lead must be omp). It stays up and runs, in its own block and so with the lead's
# own environment, the command files this script writes into its folder ($tmp/lead-<n>), so no model is asked anything.
# Usage: smoke/crunch-run.sh [path to a built tern-kata]
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo crunch-run.sh >"$tmp/smoke-running"
daemon_pid=
tern_bin=$(command -v tern)
export CGO_ENABLED=0 KATA_HOME="$tmp/kata" TERN_CONFIG_DIR="$tmp/config" TERN_DAEMON_SOCKET="$tmp/daemon.sock"
export STENCIL_LOG_DIR="$tmp/logs" XDG_CONFIG_HOME="$tmp/xdg-config" XDG_STATE_HOME="$tmp/xdg-state"
export STENCIL_LOG=warn,tern::plugin=debug,stencil_tern=info,tern=info
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP TERN_PANE TERN_PANE_SOCKET TERN_WINDOW_SOCKET TERN_KATA_CRUNCH TERN_KATA_BIN
cleanup() {
  status=$?
  trap - EXIT
  # The daemon takes its blocks, and so every stand-in, with it; a stand-in it leaves ends on the file it watches for.
  touch "$tmp/stop"
  [[ -z "$daemon_pid" ]] || { kill "$daemon_pid" 2>/dev/null || true; wait "$daemon_pid" 2>/dev/null || true; }
  tern plugin unlink tern-kata >/dev/null 2>&1 || true
  kata daemon stop >/dev/null 2>&1 || true
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -eq 0 ]]; then rm -rf "$tmp"; else printf 'Crunch run smoke artifacts: %s\n' "$tmp" >&2; [[ ! -f "$STENCIL_LOG_DIR/tern-daemon.log" ]] || tail -n 40 "$STENCIL_LOG_DIR/tern-daemon.log" >&2; fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
source "$repo/smoke/ctl.sh"
trace_failures
ws="$tmp/workspace"
mkdir -p "$tmp/bin" "$ws" "$XDG_CONFIG_HOME/tern-kata" "$XDG_STATE_HOME"
if [[ $# -gt 0 ]]; then cp "$1" "$tmp/bin/tern-kata"; else (cd "$repo" && go build -buildvcs=false -o "$tmp/bin/tern-kata" ./cmd/tern-kata); fi
export TERN_KATA_INSTALL_DIR="$tmp/bin"
cat >"$tmp/bin/omp" <<SH
#!/bin/sh
n=1
while [ -e "$tmp/lead-\$n" ]; do n=\$((n + 1)); done
dir="$tmp/lead-\$n"
mkdir "\$dir"
step=1
while [ ! -e "$tmp/stop" ] && [ ! -e "\$dir/exit" ]; do
  if [ -e "\$dir/\$step.sh" ]; then
    status=0
    sh "\$dir/\$step.sh" >"\$dir/\$step.out" 2>&1 </dev/null || status=\$?
    echo "\$status" >"\$dir/\$step.status.new"
    mv "\$dir/\$step.status.new" "\$dir/\$step.status"
    step=\$((step + 1))
  else
    sleep 0.1
  fi
done
SH
chmod +x "$tmp/bin/omp"
# isolation = "worktree" keeps the run on git worktrees on a host whose PATH has ovnfs.
printf 'actor = "smoke"\nname = "omp"\nisolation = "worktree"\ncommand = ["omp"]\n[projects.smoke]\ncheckout = "%s"\n' "$ws" >"$XDG_CONFIG_HOME/tern-kata/agent.toml"

kata_daemon_start
ws_git() { git -C "$ws" -c user.name=Smoke -c user.email=smoke@example.invalid -c commit.gpgsign=false "$@"; }
ws_git init -q -b main
printf 'demo\n' >"$ws/README.md"
ws_git add README.md
ws_git commit -q -m first
kata --workspace "$ws" init --project smoke --json >/dev/null
# new_issue <title> <create flags...>: prints the new Issue's short id.
new_issue() { kata --workspace "$ws" create "$@" --force-new --json | jq -r '.issue.short_id'; }
alpha=$(new_issue "Alpha first by priority" --priority 1)
bravo=$(new_issue "Bravo blocks charlie" --priority 2)
charlie=$(new_issue "Charlie waits for bravo" --priority 3 --blocked-by "$bravo")
delta=$(new_issue "Delta is below the floor" --priority 4)
echo_=$(new_issue "Echo belongs to someone" --priority 2 --owner someone-else)

# Tern runs a block's program with the PATH its login shell builds: see smoke/team-drive.sh, which this setup follows.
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
# A block that stays keeps the daemon from stopping as idle.
tern new session holder --json -- sleep 3600 >/dev/null

cli() { (cd "$ws" && "$tmp/bin/tern-kata" "$@"); }
# has <text> <fixed string...>: the text holds every string.
has() {
  local text=$1 want
  shift
  for want; do
    grep -qF -- "$want" <<<"$text" || { printf 'missing "%s" in:\n%s\n' "$want" "$text" >&2; return 1; }
  done
}
lacks() { ! grep -qF -- "$2" <<<"$1" || { printf 'unexpected "%s" in:\n%s\n' "$2" "$1" >&2; return 1; }; }
# lead <shell command>: runs it in the current lead's block; sets out to what it printed. A command that fails ends the script.
lead_dir= lead_step=0 out=
next_lead() { # next_lead <n>: waits for the n-th lead to be up and drives it from here on
  lead_dir="$tmp/lead-$1" lead_step=0
  wait_for test -d "$lead_dir"
}
lead() {
  lead_step=$((lead_step + 1))
  printf '%s\n' "$1" >"$lead_dir/$lead_step.new"
  mv "$lead_dir/$lead_step.new" "$lead_dir/$lead_step.sh"
  wait_for test -e "$lead_dir/$lead_step.status"
  out=$(<"$lead_dir/$lead_step.out")
  [[ $(<"$lead_dir/$lead_step.status") == 0 ]] || die "the lead's command failed: $1: $out"
}
verb() { lead "\"\$TERN_KATA_BIN\" crunch-lead $1"; }
kata_json() { kata --workspace "$ws" "$@" --json; }
show() { kata_json show "$1"; }
everything() { kata_json list --status all | jq -S '[.issues[] | {short_id, status, owner, revision, labels}] | sort_by(.short_id)'; }
record="$XDG_STATE_HOME/tern-kata/crunch.json"

# The dry run shows the order, leaves out the Issue below the floor and the owned one, and writes nothing.
before=$(everything)
dry=$(cli crunch --dry-run)
has "$dry" "Dry run in smoke: nothing was started." "1 below the priority floor." "smoke#$echo_: "
order=$(sed -n '/^To prepare:/,/^[A-Z]/s/^  \(smoke#[a-z0-9]*\) .*/\1/p' <<<"$dry" | paste -sd' ')
[[ $order == "smoke#$alpha smoke#$bravo smoke#$charlie" ]] || die "the dry run's order is '$order': $dry"
lacks "$dry" "smoke#$delta"
[[ $(everything) == "$before" ]] || die "the dry run changed Kata"
[[ ! -e $record ]] || die "the dry run wrote a run record"

# A run with a lead in the background. The lead is told what it is by its environment.
started=$(cli crunch --background)
has "$started" "Started Crunch on smoke#" "its lead is in the background"
run=$(sed -n 's/.*Started Crunch on \(smoke#[a-z0-9]*\):.*/\1/p' <<<"$started")
next_lead 1
lead 'printf "%s\n%s\n" "$TERN_KATA_CRUNCH" "$TERN_KATA_BIN"; pwd'
run_uid=$(show "$run" | jq -r '.issue.uid')
has "$out" "$run_uid" "$tmp/bin/tern-kata" "$ws"

verb next
has "$out" "Prepare these" "$alpha Alpha" "$bravo Bravo" "$charlie Charlie"
lacks "$out" "$delta"
lacks "$out" "$echo_"
design() { # design <file>: a design that changes that file, written for the lead
  printf '# Current code\n\nA demo repository.\n\n## Files\n\n- %s\n\n## Change\n\nAdd the file.\n\n## Acceptance\n\nThe file exists.\n\n## Blockers\n\nNone beyond the Issue links.\n\n## Open questions\n\nNone.\n' "$1" >"$tmp/$1.design.md"
}
for pair in "$alpha alpha.txt" "$bravo bravo.txt" "$charlie charlie.txt"; do
  read -r ref file <<<"$pair"
  design "$file"
  verb "prepared smoke#$ref --files $file --design-file $tmp/$file.design.md"
  has "$out" "smoke#$ref is prepared"
done
printf '{"text":"Which words go in the file?","findings":"Both read well.","options":["plain","fancy"],"recommendation":"plain"}\n' >"$tmp/question.json"
verb "question smoke#$charlie --file $tmp/question.json"
has "$out" "Saved as "
question=$(sed -n 's/^Saved as \([^ ]*\) .*/\1/p' <<<"$out")

# The question holds up only its own Issue: the others start.
verb next
has "$out" "crunch-lead start smoke#$alpha" "crunch-lead start smoke#$bravo"
lacks "$out" "crunch-lead start smoke#$charlie"
# start_issue <short id> <closes>: sets worktree and brief from what `start` prints.
start_issue() {
  verb "start smoke#$1 --closes $2"
  brief=$out
  worktree=$(sed -n 's/^Worktree: //p' <<<"$brief")
  [[ -d $worktree ]] || die "start printed no worktree: $brief"
  has "$brief" "Subagent name: Crunch-$1" "Commit on the branch"
}
# commit_work <worktree> <file>: the subagent's commit; sets sha.
commit_work() {
  lead "cd '$1' && echo work >$2 && git add $2 && git -c user.name=Smoke -c user.email=smoke@example.invalid -c commit.gpgsign=false commit -q -m 'add $2' && git rev-parse HEAD"
  sha=$(tail -n 1 <<<"$out")
}
start_issue "$alpha" agent
alpha_tree=$worktree
start_issue "$bravo" agent
bravo_tree=$worktree bravo_brief=$brief

# Bravo's agent closes its own Issue with the command its brief gives.
commit_work "$bravo_tree" bravo.txt
bravo_sha=$sha
close=$(sed -n 's/.*close it yourself: `\(.*\)`\.$/\1/p' <<<"$bravo_brief")
[[ -n $close ]] || die "the brief names no close command: $bravo_brief"
close=${close/<what was done and how it was verified>/Added bravo.txt and checked that the file exists in the worktree.}
close=${close/<full sha>/$bravo_sha}
close=${close/<command>/test -f bravo.txt}
lead "cd '$bravo_tree' && $close"
verb "finish smoke#$bravo --commit $bravo_sha --test 'test -f bravo.txt'"

# Alpha's agent leaves its Issue open: the run closes it with the evidence.
commit_work "$alpha_tree" alpha.txt
alpha_sha=$sha
[[ $(show "smoke#$alpha" | jq -r '.issue.status') == open ]]
verb "finish smoke#$alpha --commit $alpha_sha --test 'test -f alpha.txt'"
has "$out" "smoke#$alpha is closed with commit $alpha_sha."

# Charlie's blocker is closed, and its commit is not in the checkout yet: it waits. Its question is asked now.
verb next
has "$out" "$question on smoke#$charlie" "crunch-lead answer <id>"
lacks "$out" "crunch-lead start smoke#$charlie"
verb "answer $question --text plain"
has "$out" "recorded on smoke#$charlie"
verb asked
# `status` reads only: a `next` now would end the run, as nothing else is left and Charlie can only wait.
has "$(cli crunch status)" "smoke#$charlie: waits for smoke#$bravo to be merged"
ws_git merge -q --no-edit "$(git -C "$bravo_tree" symbolic-ref --short HEAD)"
verb next
has "$out" "crunch-lead start smoke#$charlie"
start_issue "$charlie" agent
has "$brief" "The person decided:" "Answer: plain"
commit_work "$worktree" charlie.txt
charlie_sha=$sha
verb "finish smoke#$charlie --commit $charlie_sha --test 'test -f charlie.txt'"
verb next
has "$out" "end: the run is over." "Closed:" "smoke#$alpha Alpha" "smoke#$bravo Bravo" "smoke#$charlie Charlie" "1 below the priority floor"

# Kata after the run: the closes with their evidence, the links to the run's Issue, the summary on it, nothing else touched.
closed_with() { # closed_with <short id> <commit>
  show "smoke#$1" | jq -e --arg sha "$2" '.issue.status == "closed" and .issue.closed_reason == "done" and ([.. | objects | select(.type? == "commit") | .sha] | index($sha) != null) and ([.. | objects | select(.type? == "test")] | length > 0)' >/dev/null ||
    die "smoke#$1 is not closed as done with commit $2 and a test: $(show "smoke#$1")"
}
closed_with "$alpha" "$alpha_sha"
closed_with "$bravo" "$bravo_sha"
closed_with "$charlie" "$charlie_sha"
run_json=$(show "$run")
jq -e '.issue.status == "closed" and ([.comments[].body | select(startswith("Crunch run ended."))] | length == 1)' <<<"$run_json" >/dev/null || die "the run's Issue: $run_json"
for ref in "$alpha" "$bravo" "$charlie"; do
  show "smoke#$ref" | jq -e --arg run "${run#*#}" '[.links[]? | select(.type == "related") | .. | strings | select(. == $run)] | length > 0' >/dev/null ||
    die "smoke#$ref has no related link to $run: $(show "smoke#$ref")"
done
after=$(everything)
for ref in "$delta" "$echo_"; do
  query='.[] | select(.short_id == $ref)'
  [[ $(jq -S --arg ref "$ref" "$query" <<<"$after") == $(jq -S --arg ref "$ref" "$query" <<<"$before") ]] || die "smoke#$ref was touched: $after"
done
unclaimed() { everything | jq -e '[.[] | select(.status == "open" and .owner == "smoke")] | length == 0' >/dev/null || die "a claim is left: $(everything)"; }
unclaimed
no_run() { [[ ! -e $record ]] || jq -e '[.. | objects | select(has("issue_uid") and has("state"))] | length == 0' "$record" >/dev/null; }
no_run || die "the run's record is left: $(<"$record")"
touch "$lead_dir/exit"

# The second run. The host half is linked only now, so that in the first run no drive could end it before the lead's `next`.
mkdir -p "$tmp/plugin"
copy_plugin "$tmp/plugin"
(cd "$tmp/plugin" && tern plugin link . --json >/dev/null)
tern plugin reload tern-kata >/dev/null
foxtrot=$(new_issue "Foxtrot outlives its lead" --priority 2)
started=$(cli crunch --background)
run=$(sed -n 's/.*Started Crunch on \(smoke#[a-z0-9]*\):.*/\1/p' <<<"$started")
next_lead 2
verb next
has "$out" "$foxtrot Foxtrot"
design foxtrot.txt
verb "prepared smoke#$foxtrot --files foxtrot.txt --design-file $tmp/foxtrot.txt.design.md"
verb next
has "$out" "crunch-lead start smoke#$foxtrot"
start_issue "$foxtrot" agent
foxtrot_tree=$worktree
commit_work "$foxtrot_tree" foxtrot.txt
foxtrot_sha=$sha

# The lead's agent exits. No Pane exists: the host half's drive pauses the run.
touch "$lead_dir/exit"
paused() { cli crunch status | grep -qF "Paused because its lead's block is gone"; }
wait_for paused || die "the run was not paused: $(cli crunch status)"
resumed=$(cli crunch --background)
has "$resumed" "Resumed Crunch on $run"
next_lead 3
verb next
has "$out" "started by the earlier lead" "crunch-lead start smoke#$foxtrot --again"
verb "start smoke#$foxtrot --again"
has "$out" "Worktree: $foxtrot_tree" "Subagent name: Crunch-$foxtrot-2"
close=$(sed -n 's/.*close it yourself: `\(.*\)`\.$/\1/p' <<<"$out")
[[ -n $close ]] || die "the brief names no close command: $out"
close=${close/<what was done and how it was verified>/Added foxtrot.txt and checked that the file exists in the worktree.}
close=${close/<full sha>/$foxtrot_sha}
close=${close/<command>/test -f foxtrot.txt}
stopping=$(cli crunch stop)
has "$stopping" "is stopping"
# The subagent closes its Issue: the stopped run stays until its lead accepts the close.
lead "cd '$foxtrot_tree' && $close"
verb next
has "$out" "smoke#$foxtrot is closed. Read the report"
lacks "$out" "end: the run is over."
verb "finish smoke#$foxtrot"
has "$out" "smoke#$foxtrot is accepted as closed."
# The stopped run has nothing left to accept: the drive or the lead's `next`, whichever comes first, ends it.
ended() { show "$run" | jq -e '.issue.status == "closed"' >/dev/null && no_run; }
wait_for ended || die "the stopped run did not end: $(cli crunch status)"
closed_with "$foxtrot" "$foxtrot_sha"
unclaimed
status=$(cli crunch status)
has "$status" "No Crunch run in smoke."
touch "$lead_dir/exit"

printf 'Crunch run smoke passed: a dry run wrote nothing, a run closed three Issues through its lead, and a run whose lead exited was paused, continued by a new lead and stopped\n'
