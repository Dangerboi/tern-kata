#!/usr/bin/env bash
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo plugin.sh >"$tmp/smoke-running"
pid=
serve_pid=
export CGO_ENABLED=0 KATA_HOME="$tmp/kata" TERN_CONFIG_DIR="$tmp/config"
export TERN_DAEMON_SOCKET="$tmp/daemon.sock" STENCIL_LOG_DIR="$tmp/logs"
# The linked plugin's host half reads worker.toml from the config folder: point it at one the worker widget check fills in.
export XDG_CONFIG_HOME="$tmp/xdg-config" XDG_STATE_HOME="$tmp/xdg-state"
# Tern 0.9.61 renamed the crates the log filter names, so it lists both names.
export STENCIL_LOG=warn,stencil_plugins=debug,stencil_tern=debug,tern_plugins=debug,tern=debug
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP
cleanup() {
  status=$?
  trap - EXIT
  unlink_failed=
  if [[ -n "$pid" ]]; then
    if [[ $status -ne 0 ]]; then
      ctl tree >"$tmp/tree.json" 2>/dev/null || true
      ctl state >"$tmp/state.json" 2>/dev/null || true
    fi
    ctl quit >/dev/null 2>&1 || true
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  # A run that failed before the widget check's own stop must not leave its worker running: with worker.manual in place
  # nothing starts another.
  if [[ $status -ne 0 && -f "$XDG_CONFIG_HOME/tern-kata/worker.toml" ]]; then
    : >"$XDG_CONFIG_HOME/tern-kata/worker.manual"
    "$tmp/app/tern-kata" worker stop >/dev/null 2>&1 || true
  fi
  if [[ -f "$TERN_CONFIG_DIR/plugins/tern-kata.path" ]]; then
    was_ok=$((status == 0))
    tern plugin unlink tern-kata --json || unlink_failed=1
    [[ ! -f "$TERN_CONFIG_DIR/plugins/tern-kata.path" ]] || unlink_failed=1
    if [[ -n $unlink_failed ]]; then
      status=1
      if (( was_ok )); then trace_last="cleanup: plugin unlink did not remove the link"; fi
    fi
  fi
  if [[ $status -ne 0 ]] && declare -F note_failure >/dev/null; then note_failure plugin.sh "$tmp"; fi
  [[ -z "$serve_pid" ]] || { kill "$serve_pid" 2>/dev/null || true; wait "$serve_pid" 2>/dev/null || true; }
  kata daemon stop >/dev/null 2>&1 || true
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -eq 0 ]]; then rm -rf "$tmp"; else printf 'Plugin smoke artifacts: %s\n' "$tmp" >&2; fi
  exit "$status"
}
trap cleanup EXIT
source "$(dirname "$0")/ctl.sh"
ctl() { ctl_call "$@"; }
trace_failures
# settle <file> <jq args...>: waits until `ctl state` (saved to <file>) satisfies the jq -e program, so a read made while a Pane
# or tab is still being made does not fail the step; a state that never settles prints the last one.
state_settles() { local out=$1; shift; ctl state >"$out" && jq -e "$@" "$out" >/dev/null; }
settle() { local out=$1; wait_for state_settles "$@" || die "state never settled (${*:2}); last state: $(cat "$out")"; }
# focused_id: the focused Pane's id now. Record it right before the key press, click or palette action that opens a Pane.
focused_id() { ctl state | jq -r '.focused.id'; }
# opened <file> <source_pane> <jq args...>: settle for a step that opens a Pane or moves focus to one. The program (last argument)
# also has to see focus off <source_pane>, the Pane the step started from, so a shell that shares the opened Pane's directory or
# tab never passes for it. Read the opened Pane's id from <file>; $source is bound for the program too.
opened() {
  local out=$1 source=$2 program=${*: -1}
  shift 2
  settle "$out" --arg source "$source" "${@:1:$#-1}" ".focused != null and (.focused.id | tostring) != \$source and ($program)"
}
panes_are() { [[ $(ctl state | jq -r '.tabs[0].panes') == "$1" ]]; }
# One `ready` call (at most Tern's 20 s), so wait_for's deadline bounds the whole wait.
panes_ready() { tern ctl --control "$tmp/control.sock" ready >/dev/null && panes_are "$1"; }
# Waits (real time) until the active tab has $1 Panes: a quit closes the launch-command Pane.
expect_panes() {
  wait_for panes_ready "$1" || { echo "state: $(ctl state | jq -c '.tabs[0]')" >&2; return 1; }
}
# `! f` under set -e never fails the script, so the negated checks go through this.
expect_no_toast() {
  if tree_has "$1"; then echo "unexpected toast: $1" >&2; return 1; fi
}
# The startup-failure toasts, told apart by these fragments: which one shows is the contract with the binary.
failed_start_toast='It may be older than this plugin. Run Update tern-kata'
not_installed_toast='It is not installed or not on PATH'
didnt_start_toast='It may be older than this plugin or not installed'
# Both install hints point to the palette command.
install_hint='Run Install tern-kata'
update_hint='Update tern-kata'
expect_no_kata_toast() {
  expect_no_toast "$failed_start_toast"
  expect_no_toast "$not_installed_toast"
  expect_no_toast "$didnt_start_toast"
}
expect_toast() { wait_for tree_has "$1"; }
# Tern (0.9.54 on) drops an info or success toast while an error, warning or button toast is up, so a step whose check reads
# an info or success toast first waits until no toast shows: the toast before it (6 s at most, then its fade) has left,
# whatever its kind or text. Tern's toast layer draws each toast as one `.toast` element.
no_toast_up() { ctl tree ".toast" | jq -e '.ok and .count == 0' >/dev/null; }
mkdir -p "$tmp/workspace" "$tmp/bin" "$tmp/pane-bin" "$tmp/app"
fixture_plugins "$tmp"
if [[ $# -gt 0 ]]; then cp "$1" "$tmp/app/tern-kata"; else (cd "$repo" && go build -buildvcs=false -o "$tmp/app/tern-kata" ./cmd/tern-kata); fi
(cd "$repo" && go build -o "$tmp/app/omp" ./internal/worker/workertest/stub)
printf '#!/bin/sh\nexec env KATA_HOME=%q %q "$@"\n' "$KATA_HOME" "$tmp/app/tern-kata" >"$tmp/pane-bin/tern-kata"
chmod +x "$tmp/pane-bin/tern-kata"
# Tern reloads a plugin whenever a file in its folder changes, so the plugin under test is a private copy of the files a release
# carries: a file written in the checkout during the run (another edit, a build, tern.d.luau) cannot reload it.
mkdir -p "$tmp/plugin"
copy_plugin "$tmp/plugin"
ln -s "$tmp/plugin" "$fixtures_dir/tern-kata"
# The host half finds tern-kata and omp in $TERN_KATA_INSTALL_DIR, which is this folder (the window half must not find tern-kata on
# its PATH). Its tern-kata asks the real one for everything, except `worker status --json` while $worker_status_canned exists: then
# it prints that file. The held runs the worker card section shows come through the host half this way, so the state a window has
# is always the host half's own and nothing else sends a different one.
worker_status_canned="$tmp/worker-status.json"
mkdir -p "$tmp/host-bin"
printf '#!/bin/sh\nif [ "$1 $2 $3" = "worker status --json" ] && [ -f %q ]; then exec cat %q; fi\nexec %q "$@"\n' "$worker_status_canned" "$worker_status_canned" "$tmp/app/tern-kata" >"$tmp/host-bin/tern-kata"
chmod +x "$tmp/host-bin/tern-kata"
ln -s "$tmp/app/omp" "$tmp/host-bin/omp"
# A second plugin stands in for the Pane's `W`: its commands open a tab through the window's own new-tab path with a command
# shaped like an agent's (prompt file named for the starting Pane, here the focused one), as `tern new tab` does.
mkdir -p "$fixtures_dir/tab-launcher"
printf 'schema = 1\nid = "tab-launcher"\nname = "Tab launcher"\nversion = "0.0.1"\ndescription = "Smoke stand-in for W."\nwindow = "window.luau"\n' >"$fixtures_dir/tab-launcher/plugin.toml"
cat >"$fixtures_dir/tab-launcher/window.luau" <<'LUAU'
local function tab(cx: WindowCx, name: string)
    cx.layout:new_tab({command = "sleep 600 @/state/agent-prompts/" .. name .. ".md"})
end
tern.command({id = "agent-tab", title = "Launch agent tab", run = function(cx)
    local focused = cx.session:focused()
    tab(cx, string.format("prompt-%.0f-12345", focused or 0))
end})
-- The starter is the first tab's block while another tab is current: the agent tab opens away from its starter.
tern.command({id = "first-tab-agent", title = "Launch agent tab for the first tab", run = function(cx)
    local starter = 0
    for _, info in cx.session:tabs() do
        if info.position == 1 then starter = info.pane end
    end
    tab(cx, string.format("prompt-%.0f-12345", starter))
end})
tern.command({id = "plain-tab", title = "Launch plain tab", run = function(cx) tab(cx, "prompt-12345") end})
tern.command({id = "gone-tab", title = "Launch gone-starter tab", run = function(cx) tab(cx, "prompt-999999-12345") end})
local function waitPrompt(): string
    return tern.getenv("WAIT_AGENT_PROMPT") or ""
end
tern.command({id = "start-waiting", title = "Start waiting agent", run = function(cx)
    cx.agents:start({
        prompt = "hello", cwd = tern.getenv("WAIT_AGENT_CWD") or "/tmp", how = "tab",
        command = "sh -c 'printf \"\\033]9;4;4;50\\007\"; sleep 600' # @" .. waitPrompt(),
    })
end})
tern.command({id = "waiting-state", title = "Say whether the agent waits", run = function(cx)
    for _, agent in cx.agents:list() do
        if type(agent.command) == "string" and agent.command:find(waitPrompt(), 1, true) and agent.state == "waiting_input" then
            cx:toast("info", "Stand-in agent waiting")
            return
        end
    end
    cx:toast("info", "Stand-in agent not waiting")
end})
tern.command({id = "stop-waiting", title = "Stop waiting agent", run = function(cx)
    for _, agent in cx.agents:list() do
        if type(agent.command) == "string" and agent.command:find(waitPrompt(), 1, true) then cx.agents:stop(agent.pane) end
    end
end})
LUAU
# A stand-in for a kata agent that waits for the user (the tab-launcher's "Start waiting agent"): the window starts a block whose command
# names a prompt file and whose program reports a paused progress (OSC 9;4), which Tern reads as waiting_input. The host half names
# its Issue from agents.json.
export WAIT_AGENT_CWD="$tmp/workspace" WAIT_AGENT_PROMPT="$XDG_STATE_HOME/tern-kata/agent-prompts/prompt-mf20wait.md"
ln -s "$(command -v kata)" "$tmp/bin/kata"
ln -s "$(command -v tern)" "$tmp/bin/tern"

# zsh is required: headless Tern runs the window plugin's timers only when it draws a frame (stencil-hq/tern-sdk#298),
# and since Tern 0.9.14 too few frames come for the plugin to hand a new kata Pane its Issue. Each interactive zsh redraws
# its prompt every 0.1 s while it waits at it, so frames keep coming; nothing is written while a program runs in the Pane.
# The redraw runs in zle's own read loop, woken by a ticking pipe (`zle -F`): redrawn from a SIGALRM trap instead, zsh
# 5.9 crashed now and then when the trap landed while it redrew for a resize, such as a split.
command -v zsh >/dev/null 2>&1 || die "plugin.sh needs zsh"
export SHELL="$(command -v zsh)"
# Window process PATH lacks tern-kata; Pane shells resolve it via their shell rc.
export ZDOTDIR="$tmp" BASH_ENV="$tmp/.bashrc"
printf 'export PATH=%q:%q:"$PATH"\n' "$tmp/pane-bin" "$tmp/bin" >"$tmp/.zshenv"
cat >"$tmp/.zshrc" <<'ZSHRC'
exec {tick}< <(while sleep 0.1 && echo; do :; done)
redraw_prompt() {
  local line
  while read -t 0 -r -u $tick line; do :; done
  zle reset-prompt
}
zle -N redraw_prompt
zle -F -w $tick redraw_prompt
ZSHRC
printf 'export PATH=%q:%q:"$PATH"\n' "$tmp/pane-bin" "$tmp/bin" >"$tmp/.bashrc"
export PATH="$tmp/bin:/usr/bin:/bin"
# Update tern-kata reads version.txt from here.
mkdir -p "$tmp/dist"
printf '9.9.9\n' >"$tmp/dist/version.txt"
serve_dir "$tmp/dist" "$tmp/http.log"
export TERN_KATA_BASE_URL="$serve_url" TERN_KATA_NO_UPDATE_CHECK=1
# The host half finds the worker's binary and the omp stub in this folder, not on PATH (the window half must not find tern-kata there).
export TERN_KATA_INSTALL_DIR="$tmp/host-bin"
# The shells get the PATH above, with .zshenv's folders in front (pane-bin holds the only tern-kata they can find), ZDOTDIR,
# TERN_KATA_NO_UPDATE_CHECK and the rest.
pass_env_to_shells
# q asks "Quit tern-kata?" unless kata's [tui] confirm_quit is false: the steps quit with one key.
mkdir -p "$KATA_HOME"
printf '[tui]\nconfirm_quit = false\n' >"$KATA_HOME/config.toml"
kata_daemon_start
kata --workspace "$tmp/workspace" init --project smoke --json
kata --workspace "$tmp/workspace" create 'Plugin first Issue' --body 'Plugin first body' --json >"$tmp/first.json"
kata --workspace "$tmp/workspace" create 'Plugin second Issue' --body 'Plugin second body' --json >"$tmp/second.json"
first=$(jq -r '.issue.short_id' "$tmp/first.json")
second=$(jq -r '.issue.short_id' "$tmp/second.json")
# A Project name full of shell syntax: its links must still open, since the reference never reaches a shell.
odd_project='odd;$x&y'
mkdir -p "$tmp/odd"
kata --workspace "$tmp/odd" init --project "$odd_project" --json
kata --workspace "$tmp/odd" create 'Plugin odd Issue' --body 'Plugin odd body' --json >"$tmp/odd.json"
odd=$(jq -r '.issue.short_id' "$tmp/odd.json")
(cd "$tmp/plugin" && tern plugin link . --json)
! command -v tern-kata >/dev/null 2>&1 || die "tern-kata must not be on window PATH"
SHELL="$smoke_shell" tern serve --control "$tmp/control.sock" --out "$tmp/shots" --dir "$tmp/workspace" >"$tmp/tern.log" 2>&1 &
pid=$!
wait_for socket_ready "$pid" "$tmp/control.sock"
ctl ready
# Each split Pane gets half the window, and the checks below expect kata's wide layout (80 columns and up).
read -r window_height < <(ctl stats | jq -r '.viewport[1]')
ctl resize 1600 "$window_height"
ctl plugins fixtures
palette_source=$(focused_id)
printf 'palette "Open tern-kata"\nkey Enter\n' >"$tmp/palette.ctl"
ctl --file "$tmp/palette.ctl"
ctl plugins expect smoke
opened "$tmp/palette-state.json" "$palette_source" --arg cwd "$tmp/workspace" '.tabs[0].panes == 2 and .focused.cwd == $cwd'
# A normal quit of a Pane (status 0) is never an install failure: Tern closes the Pane and the plugin toasts only on a failing exit.
ctl focus left
ctl focus right
ctl key q
expect_panes 1
ctl focus left
# A second for a toast to show if the plugin read the quit as a failed start.
sleep 1 # proves a bound: no toast within 1 s of the quit
expect_no_kata_toast
f9_source=$(focused_id)
ctl key F9
ctl plugins expect smoke
opened "$tmp/key-state.json" "$f9_source" --arg cwd "$tmp/workspace" '.tabs[0].panes == 2 and .focused.cwd == $cwd'
ctl key q
expect_panes 1
# A quit soon after the start is a clean exit too, not a startup failure.
expect_no_kata_toast
# The palette toggle sends Open tern-kata to a new tab in the focused Pane's directory (here another kata workspace than the
# window's default), and a second toggle restores the split.
run_in_shell() { printf 'run %s\n' "$(jq -rRn --arg command "$1" '$command | @json')" >"$tmp/shell.ctl"; ctl --file "$tmp/shell.ctl"; }
focused_cwd_is() { [[ $(ctl state | jq -r '.focused.cwd') == "$1" ]]; }
printf 'palette "Toggle tern-kata in a tab"\nkey Enter\n' >"$tmp/open-tab-toggle.ctl"
ctl --file "$tmp/open-tab-toggle.ctl"
expect_toast "Open tern-kata opens the Pane in a new tab."
run_in_shell "cd $tmp/odd"
wait_for focused_cwd_is "$tmp/odd"
odd_tab_source=$(focused_id)
ctl key F9
ctl plugins expect '"Plugin odd Issue"'
opened "$tmp/tab-state.json" "$odd_tab_source" --arg cwd "$tmp/odd" '(.tabs | length) == 2 and .tabs[1].active and .tabs[1].panes == 1 and .tabs[0].panes == 1 and .focused.cwd == $cwd'
ctl key q
one_tab() { [[ $(ctl state | jq '.tabs | length') == 1 ]]; }
wait_for one_tab
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
ctl --file "$tmp/open-tab-toggle.ctl"
expect_toast "Open tern-kata opens the Pane in a split beside the focused Pane."
# With no agent waiting, the go-to-waiting palette command only toasts: no focus change, no Pane opened or closed.
ctl state >"$tmp/waiting-before.json"
printf 'palette "Go to waiting agent"\nkey Enter\n' >"$tmp/waiting.ctl"
ctl --file "$tmp/waiting.ctl"
expect_toast "No agent is waiting for you."
ctl state >"$tmp/waiting-after.json"
jq -e --slurpfile before "$tmp/waiting-before.json" '.tabs[0].panes == $before[0].tabs[0].panes and .focused.id == $before[0].focused.id' "$tmp/waiting-after.json" >/dev/null
# Nothing registers a host widget any more (the worker widget is a window mount): Tern reports no failure for the plugin, and the
# plugin's registrations and commands raised nothing.
[[ $(tern plugin list --json | jq '[.problems[] | select(tostring | contains("tern-kata"))] | length') == 0 ]]
! grep -qE 'could not register (the worker )?widget|hook="command add-widgets"' "$tmp/tern.log" || die "tern-kata widget registration failed"
# The worker the host half starts within a poll of worker.toml appearing. Its profile `hang` stands in for an agent that hangs until
# it is resumed: two jobs on it make the held runs the card section below settles. Its checkout is a plain folder.
mkdir -p "$XDG_CONFIG_HOME/tern-kata" "$tmp/hold-checkout"
printf 'executor = "plugin-smoke"\nactor = "smoke"\n[[projects]]\nname = "smoke"\n[checkouts]\nrepo = "%s"\nhold = "%s"\n[profiles.default]\ncommand = "omp"\n[profiles.hang]\ncommand = "%s"\nargs = ["--stub-hang-first", "--stub-text", "resumed ok"]\n' "$tmp/workspace" "$tmp/hold-checkout" "$tmp/app/omp" >"$XDG_CONFIG_HOME/tern-kata/worker.toml"
worker_up() { "$tmp/app/tern-kata" worker status >/dev/null 2>&1; }
worker_down() { ! worker_up; }
wait_for worker_up
# The worker widget (a window mount, drawn by ui-worker.luau from the host half's state push, and the only worker widget): off until
# Toggle worker widget turns it on, then it reads "idle" for the smoke worker, and the choice is kept in tern.kv.
worker_mount="#widgetbar .plugin-mount[data-plugin='tern-kata'][data-ui='worker']"
mount_count() { ctl tree "$worker_mount" | jq '.count'; }
mount_text() { ctl tree "$worker_mount .wk-text" | jq -r '.nodes[0].text // ""'; }
mount_reads() { [[ $(mount_text) == "$1" ]]; }
mount_shown() { [[ $(mount_count) == 1 ]]; }
mount_gone() { [[ $(mount_count) == 0 ]]; }
card_rows() { ctl tree "$worker_mount .wk-run" | jq '.count'; }
card_open() { [[ $(ctl tree "$worker_mount .wk-card" | jq '.count') == 1 ]]; }
card_closed() { [[ $(ctl tree "$worker_mount .wk-card" | jq '.count') == 0 ]]; }
card_text() { ctl tree "$worker_mount $1" | jq -r '[.nodes[].text] | join("|")'; }
# A folder change is a host event, which makes the host half send its state to the window: each call changes folder.
push_dirs=("$tmp/odd" "$tmp/workspace")
push_turn=0
push_state() { run_in_shell "cd ${push_dirs[push_turn]}"; push_turn=$((1 - push_turn)); }
mount_gone || die "the worker mount showed before it was turned on"
printf 'palette "Toggle worker widget"\nkey Enter\n' >"$tmp/toggle-worker.ctl"
ctl --file "$tmp/toggle-worker.ctl"
expect_toast "The worker widget shows in the widget bar"
mount_idle_now() { push_state; mount_reads idle; }
wait_for -i 4 mount_idle_now
grep -q '"mounts.worker": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the worker widget toggle is not kept in tern.kv"
# A click opens the card above the widget: no held run, the worker's executor and its slots in the footer. A press outside closes
# it, and so does Escape while focus is in the card (a click in headless Tern does not move focus into a button, so the card is
# opened through the accessibility action, which keeps focus in the widget as a real click does).
ctl click .wk
wait_for card_open
[[ $(card_rows) == 0 ]]
[[ $(card_text .wk-foot-name) == plugin-smoke ]] || die "card footer names: $(card_text .wk-foot-name)"
[[ $(card_text .wk-foot-activity) == 'idle · 0 of '*' slots' ]] || die "card footer activity: $(card_text .wk-foot-activity)"
ctl click 700 300
wait_for card_closed
ctl a11y focus .wk
ctl a11y click .wk
wait_for card_open
ctl key Escape
wait_for card_closed
# Held runs as the worker's status would list them: the host half asks for it at its next poll (every 10 s) and pushes what it made of
# it, so the card has a row for each, with the Issue ref chip, the title, the job and age, and the whole reason in words, and the
# widget reads held in the warning tone. The push reaches the window through the contexts of the host's last events, and a host half
# that loaded again since (seen once: a second `worker supervised` answer naming this run's worker) keeps none until the next event,
# so the wait sends a folder change at each try, as the reload steps below do.
held_at=$(date -u -d "@$(( $(date +%s) - 7300 ))" +%Y-%m-%dT%H:%M:%SZ)
jq -n --arg at "$held_at" '{Executor: "plugin-smoke", PID: 4242, Projects: [{Name: "smoke", Capacity: 3, InUse: 1}], Runs: [
  {UID: "01H5MK0000000000000000R001", Job: "review", Issue: "smoke#a1b2", IssueTitle: "Review open pull requests", Held: true, HoldLine: "agent_quota: out of tokens for this billing period; resume it once the quota resets at midnight, or switch the job to another agent", Resumable: true, Abandonable: false, EndedAt: $at},
  {UID: "01H5MK0000000000000000R002", Job: "triage", Issue: "smoke#c3d4", IssueTitle: "Triage incoming reports", Held: true, HoldLine: "interrupted", Resumable: false, Abandonable: true, EndedAt: $at},
  {UID: "01H5MK0000000000000000R003", Job: "digest", Issue: "smoke#e5f6", IssueTitle: "Send the weekly digest", Held: true, HoldLine: "launch_unproven", Resumable: false, Abandonable: false, EndedAt: $at},
  {UID: "01H5MK0000000000000000R004", Job: "nightly", Issue: "smoke#0a0b", IssueTitle: "Nightly sweep", Held: false, EndedAt: "0001-01-01T00:00:00Z"}]}' >"$worker_status_canned.new"
mv "$worker_status_canned.new" "$worker_status_canned"
mount_held_now() { push_state; mount_reads "3 held"; }
wait_for -t 60 -i 4 mount_held_now
# Runs newly held at a push are announced; headless Tern counts as in front, so the notice is a warning toast, not a notification.
expect_toast "3 runs are held"
ctl a11y focus .wk
ctl a11y click .wk
wait_for card_open
[[ $(card_rows) == 3 ]] || die "held rows: $(card_rows)"
[[ $(card_text .wk-chip) == 'smoke#a1b2|smoke#c3d4|smoke#e5f6' ]] || die "chips: $(card_text .wk-chip)"
[[ $(card_text .wk-title) == 'Review open pull requests|Triage incoming reports|Send the weekly digest' ]] || die "titles: $(card_text .wk-title)"
[[ $(card_text .wk-byt) == 'review · 2h|triage · 2h|digest · 2h' ]] || die "bylines: $(card_text .wk-byt)"
[[ $(card_text .wk-why) == 'Quota reached: out of tokens for this billing period; resume it once the quota resets at midnight, or switch the job to another agent|Interrupted|Launch not confirmed' ]] || die "reasons: $(card_text .wk-why)"
[[ $(card_text .wk-more) == '' ]] || die "more: $(card_text .wk-more)"
[[ $(card_text .wk-foot-activity) == '1 running · 1 of 3 slots' ]] || die "footer: $(card_text .wk-foot-activity)"
# A run the worker would resume has Resume, one it would only abandon has Abandon (outlined in the error colour), and one it would take
# neither verb for has no button; Open Jobs page is the card's own.
[[ $(card_text .wk-act) == 'Resume|Abandon' ]] || die "run buttons: $(card_text .wk-act)"
[[ $(ctl tree "$worker_mount .wk-act.abandon" | jq '.count') == 1 ]] || die "Abandon is not marked as the destructive button"
[[ $(card_text .wk-jobs) == 'Open Jobs page' ]] || die "foot button: $(card_text .wk-jobs)"
[[ $(ctl tree "$worker_mount button:not(.wk):not(.wk-close):not(.wk-act):not(.wk-jobs)" | jq '.count') == 0 ]] || die "the card offers a button it should not"
# ↑ and ↓ move between the runs and stop at the ends; Enter would press the selected run's button.
# A run's Issue is titled with the run's start time after " — ": it is left off.
selected_title() { ctl tree "$worker_mount .wk-run.sel .wk-title" | jq -r '.nodes[0].text // "" | sub(" — .*$"; "")'; }
card_titles() { card_text .wk-title | sed 's/ — [^|]*//g'; }
selected_is() { [[ $(selected_title) == "$1" ]]; }
selected_is 'Review open pull requests' || die "first selected: $(selected_title)"
ctl key Down
wait_for selected_is 'Triage incoming reports'
ctl key Down
wait_for selected_is 'Send the weekly digest'
ctl key Down
selected_is 'Send the weekly digest' || die "Down at the last run moved to: $(selected_title)"
ctl key Up
wait_for selected_is 'Triage incoming reports'
ctl key Escape
wait_for card_closed
# The status is the worker's own again: the host half's next poll takes the held runs off the widget.
rm -f "$worker_status_canned"
# Held runs of the real worker, settled from the card. Two jobs on the `hang` profile each have a run in flight when the worker is
# killed; the one the host half starts again holds both as interrupted. The second run's omp session file is removed, so the worker
# could only abandon it: its card row has Abandon, and the first has Resume.
hold_job() { # name
  cat >"$tmp/hold-job.json" <<JSON
{"name":"Smoke hold job $1","definition":{"version":1,"kind":"job","enabled":true,"trigger":{"kind":"manual"},
 "action":{"kind":"execute","prompt":"say done"},"checkout_key":"hold","options":{"profile":"hang"},
 "issue":{"kind":"per-run","title":"Held $1"},"overlap":"forbid","catchup":"skip","grace_seconds":60}}
JSON
  kata --workspace "$tmp/workspace" cron job create --file "$tmp/hold-job.json" --json | jq -r '.job.uid'
}
hold_job_a=$(hold_job A)
hold_job_b=$(hold_job B)
wait_for -i 4 mount_idle_now
hold_run=
hold_run_started() { hold_run=$("$tmp/app/tern-kata" run "$1" 2>/dev/null | awk '{print $2}') || true; [[ -n $hold_run ]]; }
hold_journal_started() { jq -e '.phase == "started"' "$XDG_STATE_HOME/tern-kata/runs/$1/run.json" >/dev/null 2>&1; }
wait_for hold_run_started "$hold_job_a"
run_a=$hold_run
wait_for hold_journal_started "$run_a"
wait_for hold_run_started "$hold_job_b"
run_b=$hold_run
wait_for hold_journal_started "$run_b"
kill -9 "$(cat "$XDG_STATE_HOME/tern-kata/worker.lock")"
pkill -9 -f -- "$tmp/app/omp .*--stub-hang-first" || true
find "$XDG_STATE_HOME/tern-kata/runs/$run_b" -name '*_*.jsonl' -delete
held_as_expected() {
  "$tmp/app/tern-kata" worker status --json 2>/dev/null | jq -e --arg a "$run_a" --arg b "$run_b" \
    '[.Runs[] | select((.UID == $a and .Held and .Resumable) or (.UID == $b and .Held and (.Resumable | not) and .Abandonable))] | length == 2' >/dev/null
}
wait_for held_as_expected
mount_two_held() { push_state; mount_reads "2 held"; }
wait_for -i 4 mount_two_held
expect_toast "2 runs are held"
wait_for no_toast_up
# The panes are in the bound workspace for the Panes the buttons start, and no kata Pane is open.
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
expect_panes 1
ctl a11y focus .wk
ctl a11y click .wk
wait_for card_open
[[ $(card_rows) == 2 ]] || die "held rows: $(card_rows)"
[[ $(card_titles) == 'Held A|Held B' || $(card_titles) == 'Held B|Held A' ]] || die "titles: $(card_text .wk-title)"
if [[ $(card_titles) == 'Held A|Held B' ]]; then [[ $(card_text .wk-act) == 'Resume|Abandon' ]]; else [[ $(card_text .wk-act) == 'Abandon|Resume' ]]; fi || die "run buttons: $(card_text .wk-act) for $(card_text .wk-title)"
# Enter presses the selected run's button: move to the run with Resume, and press it with no kata Pane open: the plugin starts one,
# the Pane runs the worker's resume and says so, and the run leaves the card.
selected_is "Held A" || { ctl key Down; wait_for selected_is "Held A"; }
ctl key Enter
wait_for card_closed
expect_panes 2
# The button focused the kata Pane; the folder changes below are for the shell on its left.
ctl focus left
wait_for tree_has "Resuming the run"
a_resumed() { "$tmp/app/tern-kata" worker status --json 2>/dev/null | jq -e --arg a "$run_a" '.Runs[] | select(.UID == $a and (.Held | not))' >/dev/null; }
wait_for a_resumed
mount_one_held() { push_state; mount_reads "1 held"; }
wait_for -i 4 mount_one_held
# Abandon, by a click, through the Pane that is open now: its answer shows, and the run leaves the card.
ctl a11y focus .wk
ctl a11y click .wk
wait_for card_open
[[ $(card_rows) == 1 && $(card_titles) == 'Held B' && $(card_text .wk-act) == Abandon ]] || die "the card after the resume: $(card_rows) rows, $(card_text .wk-title), $(card_text .wk-act)"
ctl click .wk-act.abandon
wait_for card_closed
ctl focus left
wait_for tree_has "Abandoned the run."
b_abandoned() { "$tmp/app/tern-kata" worker status --json 2>/dev/null | jq -e --arg b "$run_b" '.Runs[] | select(.UID == $b and .State == "cancelled")' >/dev/null; }
wait_for b_abandoned
mount_no_runs_held() { push_state; [[ $(mount_text) != *held* ]]; }
wait_for -i 4 mount_no_runs_held
expect_panes 2
# Open Jobs page shows the Jobs Page of the kata Pane.
ctl a11y focus .wk
ctl a11y click .wk
wait_for card_open
ctl click .wk-jobs
wait_for card_closed
jobs_page_shows_the_jobs() { ctl tree "[data-id^='main.columns.list.jobs.']" | jq -e '.ok and .count >= 2' >/dev/null; }
wait_for jobs_page_shows_the_jobs
ctl key q
expect_panes 1
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
# The real state comes back with the next host event after the real worker changes; stop and start the smoke worker: the widget is
# gone while no worker runs, and back when one starts.
: >"$XDG_CONFIG_HOME/tern-kata/worker.manual"
"$tmp/app/tern-kata" worker stop >/dev/null
wait_for worker_down
push_state
wait_for mount_gone
rm -f "$XDG_CONFIG_HOME/tern-kata/worker.manual"
mount_idle_again() { push_state; mount_reads idle; }
wait_for -i 4 mount_idle_again
# `ctl plugins fixtures` reloads the plugin's host and window halves together and there is no ctl command that reloads the window half
# alone, so a window half that reloads while the host half keeps running (a remote window attached to a session host) is not run here:
# the controller tests (test/mounts_test.luau) cover a window that starts from the copy in tern.kv and fills in from the host's next event.
# A remote-style window has no tern.kv copy until the host's next event: a reload starts the window from the copy in tern.kv, here
# a snapshot of two running runs put there before it, and the next folder change makes the host send what it knows.
jq '.["state.snapshot"] = {v: 1, worker: {executor: "seeded", pid: 1, running: 2, capacity: 3, inUse: 2, held: [], heldMore: 0}}' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" >"$tmp/kv.json"
mv "$tmp/kv.json" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
ctl plugins fixtures
mount_seeded() { mount_reads "2 running"; }
wait_for mount_seeded
reload_filled() { push_state; mount_reads idle; }
wait_for -i 4 reload_filled
# An agent chat pane fires no folder change and no finished command, only titles: after a reload, a command that only sets its title
# (and never finishes) makes the host half send its state, at most once every few seconds for the pane.
jq '.["state.snapshot"] = {v: 1, worker: {executor: "seeded", pid: 1, running: 2, capacity: 3, inUse: 2, held: [], heldMore: 0}}' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" >"$tmp/kv.json"
mv "$tmp/kv.json" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
ctl plugins fixtures
wait_for mount_seeded
# The loop runs about 18 s, past the host half's first look after the reload; it ends by itself, since an interrupt left the pane busy.
run_in_shell "i=0; while [ \$i -lt 60 ]; do printf '\\033]0;title %s\\007' \$i; i=\$((i + 1)); sleep 0.3; done"
wait_for -t 15 mount_reads idle # proves a bound: the loop has not finished (no command_finished) within 15 s
shell_free() { [[ $(ctl state | jq '.tabs[0].busy') == false ]]; }
wait_for shell_free
# A window with no tern.kv copy at all (a remote-style window that has heard no push yet) is filled in by the next host event alone: the
# copy is taken out, the plugin is loaded again, and the folder changes that follow make the host half send its state (it sends at every
# folder change). The check is the fill; the host half on this machine may have written a copy again first.
jq 'del(.["state.snapshot"])' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" >"$tmp/kv.json"
mv "$tmp/kv.json" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
ctl plugins fixtures
wait_for -i 4 reload_filled
# Turned off, the widget is gone and stays off; the toggle command says so.
ctl --file "$tmp/toggle-worker.ctl"
expect_toast "The worker widget is off."
wait_for mount_gone
# The host-drawn worker widget this plugin once offered is gone from the bar's widgets setting, and the mount is turned on in its place,
# once: the setting holds the old id (and the dead waiting one, which stays), the window's record of having looked is cleared, and the
# plugin is loaded again.
ctl widgets set clock tern-kata/worker tern-kata/waiting
jq 'del(.["mounts.worker.migrated"])' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" >"$tmp/kv.json"
mv "$tmp/kv.json" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
ctl plugins fixtures
# The widget leaves the bar once the window has had a push from the host half: the folder change that makes it send.
bar_migrated() { push_state; [[ $(ctl state | jq -c '.widgets.ids') == '["clock","tern-kata/waiting"]' ]]; }
wait_for -i 4 bar_migrated
wait_for -i 4 mount_idle_now
grep -q '"mounts.worker": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the migration did not turn the worker widget on"
# It looked once: an id put back later stays, and a mount the user turned off stays off.
ctl widgets set clock tern-kata/worker
ctl plugins fixtures
wait_for -i 4 mount_idle_now
[[ $(ctl state | jq -c '.widgets.ids') == '["clock","tern-kata/worker"]' ]] || die "the migration ran twice: $(ctl state | jq -c '.widgets.ids')"
ctl widgets set
wait_for no_toast_up
ctl --file "$tmp/toggle-worker.ctl"
expect_toast "The worker widget is off."
wait_for mount_gone
# push_state moved the shell between two folders, and the later sections open Panes in the focused Pane's folder: put it back in
# the bound workspace whichever folder the last push left it in.
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
: >"$XDG_CONFIG_HOME/tern-kata/worker.manual"
"$tmp/app/tern-kata" worker stop >/dev/null
wait_for worker_down
# The Kata sidebar (a window mount in Tern's sidebar, drawn by ui-sidebar.luau from the host half's snapshot of each pane folder's
# Binding and ready Issues): it shows only with side tabs, lists the ready Issues of the focused folder's Project, follows the
# focus to another folder, says "No Project here" for an unbound one, opens an Issue in the Pane on a click, and drops an Issue that
# was closed within a host poll. Every toggle and setting it changes is put back before the section ends.
sidebar_mount="#sidebar .plugin-mount[data-plugin='tern-kata'][data-ui='sidebar']"
sb_count() { ctl tree "$sidebar_mount" | jq '.count'; }
sb_gone() { [[ $(sb_count) == 0 ]]; }
sb_text() { ctl tree "$sidebar_mount $1" | jq -r '[.nodes[].text] | join("|")'; }
sb_reads() { [[ $(sb_text "$1") == "$2" ]]; }
sb_has_title() { [[ "|$(sb_text .sb-title)|" == *"|$1|"* ]]; }
sb_at() { run_in_shell "cd $1"; wait_for focused_cwd_is "$1"; }
printf 'palette "Toggle Kata sidebar"\nkey Enter\n' >"$tmp/toggle-sidebar.ctl"
mkdir -p "$tmp/free"
sb_gone || die "the Kata sidebar showed before it was turned on"
sb_panes=$(ctl state | jq '.tabs[0].panes')
# With top tabs the toggle refuses and says why, and nothing is kept.
ctl tabs horizontal
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar shows only with side tabs"
sb_gone || die "the Kata sidebar mounted with top tabs"
! grep -q '"mounts.sidebar"' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "a refused toggle was kept in tern.kv"
ctl tabs vertical
wait_for no_toast_up
kata --workspace "$tmp/workspace" create 'Plugin third Issue' --body 'Plugin third body' --json >"$tmp/third.json"
third=$(jq -r '.issue.short_id' "$tmp/third.json")
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar lists the ready Issues"
grep -q '"mounts.sidebar": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the Kata sidebar toggle is not kept in tern.kv"
# The window learns what the host read from the next host event of a pane (a folder change), as after a plugin reload, so the first
# folder is a change. A folder bound to the odd Project: its name and its one ready Issue.
sb_at "$tmp/odd"
wait_for sb_reads .sb-name "$odd_project"
wait_for sb_reads .sb-count 1
# The bound workspace: the Project's name, its ready count and a row for each ready Issue.
sb_at "$tmp/workspace"
wait_for sb_reads .sb-name smoke
# The worker card section above left its two held-run Issues ready, so the Project lists them with the three plugin Issues.
wait_for sb_reads .sb-count 5
sb_has_title 'Plugin first Issue' || die "sidebar rows: $(sb_text .sb-title)"
sb_has_title 'Plugin second Issue' || die "sidebar rows: $(sb_text .sb-title)"
sb_has_title 'Plugin third Issue' || die "sidebar rows: $(sb_text .sb-title)"
# An unbound folder says it has no Project, and lists nothing.
sb_at "$tmp/free"
wait_for sb_reads .sb-msg "No Project here"
sb_reads .sb-title "" || die "an unbound folder lists Issues: $(sb_text .sb-title)"
sb_at "$tmp/workspace"
wait_for sb_reads .sb-name smoke
# A click on a row opens the Issue in the Pane, which takes focus; q puts the window back as it was.
read -r sb_x sb_y < <(ctl tree "$sidebar_mount .sb-row" | jq -r '.nodes[] | select((.title // "") | endswith("Plugin first Issue")) | .rect | "\(.[0] + 20) \(.[1] + 8)"')
[[ -n ${sb_x:-} ]] || die "no sidebar row for the first Issue: $(ctl tree "$sidebar_mount .sb-row" | jq -c '[.nodes[].title]')"
sidebar_source=$(focused_id)
ctl click "$sb_x" "$sb_y"
ctl plugins expect '"Plugin first body"'
opened "$tmp/sidebar-click.json" "$sidebar_source" --argjson want "$((sb_panes + 1))" '.tabs[0].panes == $want'
ctl key q
expect_panes "$sb_panes"
wait_for focused_cwd_is "$tmp/workspace"
# An Issue closed in kata leaves the list within a host poll.
kata --workspace "$tmp/workspace" close "$third" --done --message 'Closed by the plugin smoke to see the sidebar drop it.' --evidence 'external:smoke' >/dev/null
wait_for sb_reads .sb-count 4
if sb_has_title 'Plugin third Issue'; then die "a closed Issue stayed in the sidebar"; fi
# Turned off, the sidebar is gone and the choice with it; the tabs go back to the top.
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar is off."
wait_for sb_gone
! grep -q '"mounts.sidebar": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the Kata sidebar toggle stayed in tern.kv"
ctl tabs horizontal
# The sidebar's Waiting on you section: a kata agent that waits for the user shows with its Issue ref (named by the host half from
# agents.json), the first line of what it asks and its age; a click goes to the agent; the row leaves when the agent stops waiting.
# Everything it changes is put back: the sidebar toggle, the tab orientation, the agent tab and agents.json.
wait_state="$XDG_STATE_HOME/tern-kata"
mkdir -p "$wait_state"
jq -n --arg file "$WAIT_AGENT_PROMPT" '{agents: [{issue_uid: "01H5MK0000000000000000W001", issue_ref: "smoke#wait1", block: "900", started_at: "2026-01-01T00:00:00Z", prompt_file: $file, pane_block: "", background: false, open: true}]}' >"$wait_state/agents.json"
printf 'palette "Start waiting agent"\nkey Enter\n' >"$tmp/wait-start.ctl"
printf 'palette "Stop waiting agent"\nkey Enter\n' >"$tmp/wait-stop.ctl"
wait_tabs() { [[ $(ctl state | jq '.tabs | length') == "$1" ]]; }
focused_is() { [[ $(ctl state | jq -r '.focused.id') == "$1" ]]; }
wait_for no_toast_up
ctl tabs vertical
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar lists the ready Issues"
sb_reads .sw-ref "" || die "the Waiting on you section showed with no agent waiting: $(sb_text .sw-ref)"
wait_for no_toast_up
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar is off."
wait_for sb_gone
# The agent begins to wait while the sidebar is off, so the window reads nothing of it then; turned on, the panel reads what it asks
# as it mounts, with no agent event to bring it.
wait_before_pane=$(focused_id)
ctl --file "$tmp/wait-start.ctl"
wait_for wait_tabs 2
opened "$tmp/wait-agent.json" "$wait_before_pane" 'true'
wait_agent_pane=$(jq -r '.focused.id' "$tmp/wait-agent.json")
# The window has seen the agent wait (its agent_state came) before the sidebar comes on, so only the mount can bring the row.
printf 'palette "Say whether the agent waits"\nkey Enter\n' >"$tmp/wait-state.ctl"
agent_seen_waiting() { wait_for no_toast_up; ctl --file "$tmp/wait-state.ctl"; wait_for -t 5 tree_has "Stand-in agent"; tree_has "Stand-in agent waiting"; }
wait_for agent_seen_waiting
# A try whose toast had not come yet left its timeout as the failure reason; the wait passed, so it is not one.
rm -f "$tmp/failure-reason"
wait_for no_toast_up
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar lists the ready Issues"
# The host half has named the agent's Issue within a poll; what it asks reads as the stand-in has nothing to say, and it began a moment ago.
wait_for sb_reads .sw-ref smoke#wait1
sb_reads .sw-text "Waiting for you" || die "waiting text: $(sb_text .sw-text)"
# The window saw it begin to wait, so the row has an age (not "—"); how many minutes depends on how long the steps above took.
age_re='^(<1m|[0-9]+m)$'
[[ $(sb_text .sw-age) =~ $age_re ]] || die "waiting age: $(sb_text .sw-age)"
# A click on the row goes to the agent, from the first tab.
ctl tab 1
ctl ready
focused_is "$wait_agent_pane" && die "the first tab still shows the agent"
read -r sw_x sw_y < <(ctl tree "$sidebar_mount .sw-row" | jq -r '.nodes[0].rect | "\(.[0] + 20) \(.[1] + 8)"')
ctl click "$sw_x" "$sw_y"
wait_for focused_is "$wait_agent_pane"
# When the agent stops waiting the row leaves and the agent's tab goes with the agent.
ctl --file "$tmp/wait-stop.ctl"
wait_for sb_reads .sw-ref ""
wait_for wait_tabs 1
rm -f "$wait_state/agents.json"
wait_for no_toast_up
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar is off."
wait_for sb_gone
! grep -q '"mounts.sidebar": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the Kata sidebar toggle stayed in tern.kv after the Waiting on you check"
ctl tabs horizontal
wait_for focused_cwd_is "$tmp/workspace"
# A real OSC-8 terminal link exercises route.link, not a plugin-origin cx:open.
show_issue_link() {
  command="printf '\\033[2J\\033[H\\033]8;;$1\\007Plugin link\\033]8;;\\007\\n'"
  printf 'run %s\n' "$(jq -rRn --arg command "$command" '$command | @json')" >"$tmp/link.ctl"
  ctl --file "$tmp/link.ctl"
  ctl expect Plugin
  ctl tree '.tv-grid' >"$tmp/link-tree.json"
  read -r x y < <(jq -r '.nodes[0].rect | "\(.[0]+4) \(.[1]+8)"' "$tmp/link-tree.json")
}
click_issue_link() {
  show_issue_link "$1"
  ctl click "$x" "$y" cmd
}
link_source=$(focused_id)
click_issue_link "kata://smoke/$first"
ctl plugins expect '"Plugin first body"'
opened "$tmp/link-open.json" "$link_source" '.tabs[0].panes == 2'
kata_pane=$(jq -r '.focused.id' "$tmp/link-open.json")
ctl focus left
click_issue_link "https://kata.invalid/smoke/$second"
ctl plugins expect '"Plugin second body"'
settle "$tmp/link-focus.json" --argjson id "$kata_pane" '.tabs[0].panes == 2 and .focused.id == $id'
# A link in a tab with no kata Pane opens one in that tab, leaving the other tab's kata Pane alone; a second link reuses it.
ctl tab new
ctl ready
new_tab_shell_focused() { ctl state | jq -e --argjson id "$kata_pane" '.tabs[1].active and .focused != null and .focused.id != $id' >/dev/null; }
wait_for new_tab_shell_focused
link_tab_source=$(focused_id)
click_issue_link "kata://smoke/$first"
ctl plugins expect '"Plugin first body"'
opened "$tmp/link-tab.json" "$link_tab_source" --argjson id "$kata_pane" '.tabs[1].active and .tabs[0].panes == 2 and .tabs[1].panes == 2 and .focused.id != $id'
tab_kata_pane=$(jq -r '.focused.id' "$tmp/link-tab.json")
ctl focus left
click_issue_link "https://kata.invalid/smoke/$second"
ctl plugins expect '"Plugin second body"'
settle "$tmp/link-tab-focus.json" --argjson id "$tab_kata_pane" '.tabs[1].active and .tabs[0].panes == 2 and .tabs[1].panes == 2 and .focused.id == $id'
ctl key q
second_tab_has_one_pane() { [[ $(ctl state | jq '.tabs[1].panes') == 1 ]]; }
wait_for second_tab_has_one_pane
ctl tab close
ctl ready
settle "$tmp/link-tab-back.json" --argjson id "$kata_pane" '(.tabs | length) == 1 and .focused.id == $id'
ctl key q
expect_panes 1
# Shell syntax in a reference is passed to kata as data: the odd Project's Issue opens in a new kata Pane.
odd_source=$(focused_id)
click_issue_link "kata://$odd_project/$odd"
ctl plugins expect '"Plugin odd body"'
opened "$tmp/odd-link.json" "$odd_source" '.tabs[0].panes == 2'
expect_panes 2
ctl key q
expect_panes 1
expect_no_kata_toast
# The Issue actions menu: the click that opens a link, with Alt added (Ctrl+Alt in a terminal), opens a menu with six rows instead
# of the Issue. Escape closes it; Copy ref and Copy link copy in the window (read back by pasting into the palette's field, since
# Tern's control has no clipboard read); Claim claims the Issue in kata; Close as done... and Comment... open the Pane's cards on it.
kata --workspace "$tmp/workspace" create 'Plugin menu Issue' --body 'Plugin menu body' --json >"$tmp/menu.json"
menu_issue=$(jq -r '.issue.short_id' "$tmp/menu.json")
alt_click_issue_link() {
  show_issue_link "$1"
  ctl click "$x" "$y" cmd alt
}
menu_count() { ctl tree '[role=menu]' | jq '.count'; }
menu_open() { [[ $(menu_count) == 1 ]]; }
menu_gone() { [[ $(menu_count) == 0 ]]; }
menu_rows() { ctl tree '[role=menuitem]' | jq -r '[.nodes[].text] | join("|")'; }
choose_menu_row() { ctl click "[role=menuitem]:nth-of-type($1)"; }
printf 'palette ""\n' >"$tmp/palette-empty.ctl"
# What the clipboard holds: pasted into the open palette's field, then the palette closed again.
clipboard_is() {
  ctl --file "$tmp/palette-empty.ctl"
  ctl key cmd+v
  [[ $(ctl state | jq -r '.palette') == "$1" ]] || { ctl key Escape; die "clipboard holds $(ctl state | jq -r '.palette'), want $1"; }
  ctl key Escape
}
menu_issue_owner() { kata --workspace "$tmp/workspace" show "$menu_issue" --json | jq -r '.issue.owner // ""'; }
owner_is_set() { [[ -n $(menu_issue_owner) ]]; }
# The Pane's cards by layer id: how many are drawn.
layer_count() { ctl tree "[data-id='$1']" | jq '.count'; }
layer_is() { [[ $(layer_count "$1") == "$2" ]]; }
alt_click_issue_link "kata://smoke/$menu_issue"
wait_for menu_open
[[ $(menu_rows) == 'Open in Kata Pane|Comment…|Claim|Close as done…|Copy ref|Copy link' ]] || die "menu rows: $(menu_rows)"
expect_panes 1
ctl key Escape
wait_for menu_gone
expect_panes 1
[[ -z $(menu_issue_owner) ]] || die "the menu claimed the Issue by itself"
choose_row_after_alt() { alt_click_issue_link "$2"; wait_for menu_open; choose_menu_row "$1"; wait_for menu_gone; }
choose_row_after_alt 5 "kata://smoke/$menu_issue"
clipboard_is "smoke#$menu_issue"
choose_row_after_alt 6 "https://kata.invalid/smoke/$menu_issue"
clipboard_is "kata://smoke/$menu_issue"
expect_panes 1
# Claim sends the Pane's claim act: the Pane opens beside the shell and the Issue has an owner in kata.
choose_row_after_alt 3 "kata://smoke/$menu_issue"
wait_for owner_is_set
expect_panes 2
ctl key q
expect_panes 1
# Close as done... opens the Close card on the Issue, and Comment... the comment editor on it; neither writes.
choose_row_after_alt 4 "kata://smoke/$menu_issue"
wait_for layer_is layer.close 1
ctl key Escape
wait_for layer_is layer.close 0
ctl key q
expect_panes 1
choose_row_after_alt 2 "kata://smoke/$menu_issue"
wait_for layer_is layer.editor.input 1
ctl key Escape
wait_for layer_is layer.editor 0
ctl key q
expect_panes 1
[[ $(kata --workspace "$tmp/workspace" show "$menu_issue" --json | jq -r '.issue.status') == open ]] || die "the Close card closed the Issue"
# Without Alt the same link still opens the Issue in the Pane and no menu appears.
click_issue_link "kata://smoke/$menu_issue"
ctl plugins expect '"Plugin menu body"'
menu_gone || die "a plain link click opened the menu"
ctl key q
expect_panes 1
expect_no_kata_toast
# Issue actions... asks for an Issue in Tern's picker: the ready Issues of the focused folder's Project, then a row that asks for a typed
# reference (the picker takes choices only). A choice opens the same menu as an Alt-click; a typed `project#id`, kata link or bare id
# does too, and one the link rule refuses toasts and opens nothing. Every step leaves the window as it was: no layer, menu or Pane.
printf 'palette "Issue actions…"\nkey Enter\n' >"$tmp/issue-actions.ctl"
menu_head() { ctl tree '.im-head' | jq -r '.nodes[0].text // ""'; }
menu_is_for() { [[ $(menu_head) == *"$1"* ]]; }
open_issue_actions() { ctl --file "$tmp/issue-actions.ctl"; ctl ready; }
# The picker's text field takes the typing; Enter chooses the first row left.
ask_issue_actions() { open_issue_actions; ctl type "$(jq -n --arg text "$1" '$text')"; ctl key Enter; }
wait_for_toast_gone() { wait_for no_toast_up; }
open_issue_actions
wait_for tree_has 'Plugin first Issue' || die "the Issue picker lacks a ready Issue: $(ctl tree | jq -rc '[.. | objects | select(.text? != null) | .text] | join("|")' | cut -c1-600)"
wait_for tree_has 'Plugin second Issue' || die "the Issue picker lacks a ready Issue"
wait_for tree_has 'Type an Issue reference' || die "the Issue picker lacks the typed-reference row"
# A closed Issue leaves the list; a typed reference reaches any Issue, the claimed menu Issue included (kata's ready list keeps a claimed Issue, so the picker lists it).
if tree_has 'Plugin third Issue'; then die "the Issue picker lists a closed Issue"; fi
ctl key Escape
menu_gone || die "dismissing the Issue picker opened a menu"
expect_panes 1
ask_issue_actions 'Plugin first Issue'
wait_for menu_open
wait_for menu_is_for "smoke#$first"
[[ $(menu_rows) == 'Open in Kata Pane|Comment…|Claim|Close as done…|Copy ref|Copy link' ]] || die "menu rows: $(menu_rows)"
ctl key Escape
wait_for menu_gone
for typed in "smoke#$menu_issue" "kata://smoke/$menu_issue" "https://kata.invalid/smoke/$menu_issue" "$menu_issue"; do
  ask_issue_actions 'Type an Issue'
  ctl ready
  ctl type "$(jq -n --arg text "$typed" '$text')"
  ctl key Enter
  wait_for menu_open
  wait_for menu_is_for "smoke#$menu_issue"
  ctl key Escape
  wait_for menu_gone
done
for refused in 'smoke#' 'two words' "other/$menu_issue" 'https://example.com/smoke/x'; do
  wait_for_toast_gone
  ask_issue_actions 'Type an Issue'
  ctl ready
  ctl type "$(jq -n --arg text "$refused" '$text')"
  ctl key Enter
  expect_toast "Not an Issue reference"
  menu_gone || die "the refused reference '$refused' opened a menu"
done
# A folder bound to no Project has no ready Issues to list and no Project for a bare id: the bare id toasts, `project#id` still works.
run_in_shell "cd $tmp/free"
wait_for focused_cwd_is "$tmp/free"
# Until the host half has read the folder (within a poll) the refusal says it is still reading, which is retried.
bare_id_without_project() {
  wait_for_toast_gone
  ask_issue_actions 'Type an Issue'
  ctl ready
  ctl type "$(jq -n --arg text "$menu_issue" '$text')"
  ctl key Enter
  wait_for -t 12 tree_has "A bare id needs a folder bound to a Project"
}
wait_for -i 1 bare_id_without_project
menu_gone || die "a bare id with no Project opened a menu"
ask_issue_actions 'Type an Issue'
ctl ready
ctl type "$(jq -n --arg text "smoke#$menu_issue" '$text')"
ctl key Enter
wait_for menu_open
wait_for menu_is_for "smoke#$menu_issue"
ctl key Escape
wait_for menu_gone
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
expect_panes 1
# The quick-create modal (a window mount in Tern's modal slot, drawn by ui-create.luau): the palette command opens it with the title
# focused for the focused folder's Project; typing and Enter file the Issue through the kata Pane, which toasts its ref; a blank title
# is refused in the foot; Esc closes it and sends nothing; an unbound folder says so and offers the Pane; a second opening while one
# is open focuses it and files nothing; the sidebar's ＋ opens it for the Project the sidebar shows. Everything it changes (tabs,
# sidebar toggle, shell folder, Panes) is put back before the section ends.
# The modal is a layer: Tern draws it outside its mount's node, so the checks start at its own root.
qc_mount=".qc"
qc_count() { ctl tree "$qc_mount" | jq '.count'; }
qc_open() { [[ $(qc_count) == 1 ]]; }
qc_gone() { [[ $(qc_count) == 0 ]]; }
qc_text() { ctl tree "$qc_mount $1" | jq -r '[.nodes[].text] | join("|")'; }
qc_reads() { [[ $(qc_text "$1") == "$2" ]]; }
qc_issue_count() { kata --workspace "$tmp/workspace" list --json | jq '.issues | length'; }
# The click point of a node of the modal, from its rect.
qc_click() {
  local x y
  read -r x y < <(ctl tree "$qc_mount $1" | jq -r --argjson n "${2:-0}" '.nodes[$n].rect | "\(.[0] + 6) \(.[1] + 6)"')
  [[ -n ${x:-} ]] || die "no modal node $1"
  ctl click "$x" "$y"
}
printf 'palette "New kata Issue"\nkey Enter\n' >"$tmp/qc-open.ctl"
# Opens the modal and says whether it shows the form for the Project: the host's read of the folder arrives within a poll, and until
# then the modal says it is still reading, which is closed and asked again.
qc_form_shown() {
  ctl --file "$tmp/qc-open.ctl"
  wait_for qc_open
  [[ $(qc_text .qc-project) == smoke ]] && return 0
  ctl key Escape
  wait_for qc_gone
  return 1
}
qc_issues_before=$(qc_issue_count)
qc_panes=$(ctl state | jq '.tabs[0].panes')
qc_gone || die "the quick-create modal showed before it was asked for"
wait_for -i 1 qc_form_shown
qc_reads .qc-name "New kata Issue" || die "modal head: $(qc_text .qc-name)"
# A blank title is refused in the foot, and nothing is sent: the modal stays, no Pane starts and no Issue is made.
ctl key Enter
wait_for qc_reads .qc-err "Enter a title to create the Issue."
qc_open || die "a refused create closed the modal"
(( $(ctl state | jq '.tabs[0].panes') == qc_panes )) || die "a refused create started a Pane"
(( $(qc_issue_count) == qc_issues_before )) || die "a refused create made an Issue"
# Esc closes the modal without sending anything.
ctl key Escape
wait_for qc_gone
(( $(ctl state | jq '.tabs[0].panes') == qc_panes )) || die "Esc sent a create"
(( $(qc_issue_count) == qc_issues_before )) || die "Esc made an Issue"
# The title takes typing at once; Priority, Labels (chips), Body and Claim it are set, and Enter in the title files the Issue.
ctl --file "$tmp/qc-open.ctl"
wait_for qc_open
ctl type '"Quick smoke Issue"'
qc_click '.qc-opt' 3
qc_click '.qc-field' 1
ctl type '"alpha, beta ,,"'
wait_for qc_reads .qc-chip "alpha|beta"
qc_click '.qc-field' 2
ctl type '"Quick smoke body"'
qc_click '.qc-switch'
qc_click '.qc-field' 0
ctl key Enter
wait_for qc_gone
qc_issue_made() { [[ $(qc_issue_count) == $((qc_issues_before + 1)) ]]; }
wait_for qc_issue_made
qc_json=$(kata --workspace "$tmp/workspace" list --json | jq -c '.issues[] | select(.title == "Quick smoke Issue")')
qc_id=$(jq -r '.short_id' <<<"$qc_json")
[[ -n $qc_id ]] || die "no Issue titled Quick smoke Issue in kata"
qc_shown=$(kata --workspace "$tmp/workspace" show "$qc_id" --json)
[[ $(jq -r '.issue.priority' <<<"$qc_shown") == 2 ]] || die "priority: $(jq -c .issue <<<"$qc_shown")"
[[ $(jq -r '.issue.body' <<<"$qc_shown") == 'Quick smoke body' ]] || die "body: $(jq -c .issue <<<"$qc_shown")"
[[ $(jq -r '[.issue.labels[]?] | sort | join(",")' <<<"$qc_shown") == alpha,beta ]] || die "labels: $(jq -c . <<<"$qc_shown")"
[[ -n $(jq -r '.issue.owner // ""' <<<"$qc_shown") ]] || die "claim it left the Issue without an owner"
# The Pane (started for the act, and focused) toasts the new ref.
expect_toast "Created smoke#$qc_id"
expect_panes $((qc_panes + 1))
(( $(qc_issue_count) == qc_issues_before + 1 )) || die "one create made more than one Issue"
ctl key q
expect_panes "$qc_panes"
wait_for focused_cwd_is "$tmp/workspace"
# The shortcut opens it too (Ctrl+Shift+F8: headless Tern takes the PC's Ctrl of a window shortcut as Meta).
ctl key Meta+Shift+F8
wait_for qc_open
ctl type '"Typed once"'
# A second opening while one is open brings the focus back to its title and files nothing. It comes from the palette: Tern keeps
# the keys pressed in an open modal there, the shortcut's too.
qc_field_focused() { ctl tree "$qc_mount .qc-field" | jq -e --argjson n "$1" '.nodes[$n].focused' >/dev/null; }
qc_to_labels() { qc_click .qc-field 1; qc_field_focused 1; }
# Twice: the modal's own focus on opening may come late and pass for one of them, never for both.
for _ in 1 2; do
  wait_for qc_to_labels
  ctl --file "$tmp/qc-open.ctl"
  wait_for qc_field_focused 0
done
[[ $(qc_count) == 1 ]] || die "a second opening made a second modal"
ctl type '" and more"'
ctl key Enter
wait_for qc_gone
qc_second_made() { [[ $(qc_issue_count) == $((qc_issues_before + 2)) ]]; }
wait_for qc_second_made
[[ $(kata --workspace "$tmp/workspace" list --json | jq '[.issues[] | select(.title == "Typed once and more")] | length') == 1 ]] || die "the second opening lost the text or made two Issues"
expect_panes $((qc_panes + 1))
ctl key q
expect_panes "$qc_panes"
wait_for focused_cwd_is "$tmp/workspace"
# An unbound folder says there is no Project and offers the kata Pane, which Create never reaches.
sb_at "$tmp/free"
qc_unbound_shown() {
  ctl --file "$tmp/qc-open.ctl"
  wait_for qc_open
  [[ $(qc_text .qc-msg) == "This folder has no kata Project." ]] && return 0
  ctl key Escape
  wait_for qc_gone
  return 1
}
wait_for -i 1 qc_unbound_shown
qc_reads .qc-field "" || die "an unbound folder drew the form: $(qc_text .qc-field)"
qc_click '.qc-primary'
wait_for qc_gone
expect_panes $((qc_panes + 1))
(( $(qc_issue_count) == qc_issues_before + 2 )) || die "the unbound modal made an Issue"
ctl key q
expect_panes "$qc_panes"
sb_at "$tmp/workspace"
# The sidebar's plus opens the modal for the Project the sidebar shows.
ctl tabs vertical
wait_for no_toast_up
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar lists the ready Issues"
wait_for sb_reads .sb-name smoke
qc_plus_opens() {
  ctl tree "$sidebar_mount .sb-create" | jq -e '.count == 1' >/dev/null || return 1
  read -r x y < <(ctl tree "$sidebar_mount .sb-create" | jq -r '.nodes[0].rect | "\(.[0] + 6) \(.[1] + 6)"')
  ctl click "$x" "$y"
  wait_for qc_open
  [[ $(qc_text .qc-project) == smoke ]]
}
wait_for qc_plus_opens
ctl key Escape
wait_for qc_gone
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar is off."
wait_for sb_gone
ctl tabs horizontal
(( $(ctl state | jq '.tabs[0].panes') == qc_panes )) || die "the quick-create section left a Pane open"
focused_cwd_is "$tmp/workspace" || die "the quick-create section left the shell in $(ctl state | jq -r '.focused.cwd')"
expect_no_kata_toast
# A remote host's Pane ids carry its host tag above bit 44, which Tern 0.9.4 dropped for plugins, so they could not split
# or find such a Pane. A link there opens a kata split and selects its Issue; a second link reuses that Pane.
ctl remote loopback loop
ctl ready
remote_pane=$(ctl state | jq -r '.focused.id')
(( remote_pane >= 1 << 44 )) || die "remote Pane id $remote_pane carries no host tag"
# The window keeps one state per host and draws the focused pane's host: a push reaches the window by the link route with the id of the
# Pane that carried it (link.pane), and the host list (hosts:list) says which Panes are the window machine's own. This machine's worker
# runs, so its Pane shows "idle". tern.kv holds a copy of a host with another id ("2 running"); the copy is this machine's own host's,
# so the remote Pane, whose host list entry is not local, never draws it. The loopback remote's events reach this machine's host half,
# which names that Pane as its own host's from then on, so a second host's state cannot be made here: the controller tests
# (test/mounts_test.luau) cover two hosts with ids and pushes without one.
# Tabs are numbered from 1: the first is this machine's, the second the remote host's.
remote_tab_focused() { [[ $(ctl state | jq -r '.focused.id') == "$remote_pane" ]]; }
mount_not_seed() { [[ $(mount_text) != "2 running" ]]; }
rm -f "$XDG_CONFIG_HOME/tern-kata/worker.manual"
wait_for no_toast_up
ctl --file "$tmp/toggle-worker.ctl"
expect_toast "The worker widget shows in the widget bar"
ctl tab 1
wait_for -i 4 mount_idle_now
jq '.["state.snapshot"] = {v: 1, host: "feedfeedfeedfeed", worker: {executor: "seeded", pid: 1, running: 2, capacity: 3, inUse: 2, held: [], heldMore: 0}}' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" >"$tmp/kv.json"
mv "$tmp/kv.json" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
ctl plugins fixtures
ctl tab 2
wait_for remote_tab_focused
for _ in 1 2 3 4 5 6; do
  mount_not_seed || die "the remote Pane drew the tern.kv copy of a host that is not its own"
  sleep 0.5
done
ctl tab 1
wait_for -i 4 mount_idle_now
# push_state left this tab's shell in whichever of its two folders the count of tries ends on, and later sections open Panes in its
# folder: put it back in the bound workspace.
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
ctl tab 2
wait_for remote_tab_focused
mount_not_seed || die "the remote Pane drew the tern.kv copy of a host that is not its own, after this machine's host pushed"
# Back to the section's start: this machine's worker stopped, the widget off, the remote Pane focused.
ctl tab 1
wait_for no_toast_up
ctl --file "$tmp/toggle-worker.ctl"
expect_toast "The worker widget is off."
: >"$XDG_CONFIG_HOME/tern-kata/worker.manual"
"$tmp/app/tern-kata" worker stop >/dev/null
wait_for worker_down
ctl tab 2
wait_for remote_tab_focused
click_issue_link "kata://smoke/$first"
ctl plugins expect '"Plugin first body"'
opened "$tmp/remote-open.json" "$remote_pane" '(.tabs | length) == 2 and .tabs[1].active and .tabs[1].panes == 2'
remote_kata=$(jq -r '.focused.id' "$tmp/remote-open.json")
# Its tab face carries the kata mark: the face's own id is the one `ctl state` shows, though Lua got it packed, and the mark
# replaces the face's terminal icon, so the icon is no longer there.
face_marked() {
  [[ $(ctl tree ".tn-face[data-pane='$remote_kata']" | jq '.count') == 1 && $(ctl tree ".tn-face[data-pane='$remote_kata'] > *" | jq '.count') == 0 ]]
}
wait_for face_marked
ctl focus left
click_issue_link "https://kata.invalid/smoke/$second"
ctl plugins expect '"Plugin second body"'
settle "$tmp/remote-focus.json" --arg id "$remote_kata" '.tabs[1].panes == 2 and (.focused.id | tostring) == $id'
ctl key q
wait_for second_tab_has_one_pane
# In tab mode, F9 from the remote host's Pane opens the kata tab on that host, as the split does, while a link still opens
# its kata Pane in the current tab.
ctl --file "$tmp/open-tab-toggle.ctl"
expect_toast "Open tern-kata opens the Pane in a new tab."
remote_f9_source=$(focused_id)
ctl key F9
ctl plugins expect smoke
opened "$tmp/remote-tab.json" "$remote_f9_source" '(.tabs | length) == 3 and .tabs[2].active and .tabs[2].panes == 1 and .focused.id >= (1 * pow(2; 44))'
ctl key q
two_tabs() { [[ $(ctl state | jq '.tabs | length') == 2 ]]; }
wait_for two_tabs
remote_link_source=$(focused_id)
click_issue_link "kata://smoke/$first"
ctl plugins expect '"Plugin first body"'
opened "$tmp/remote-tab-link.json" "$remote_link_source" '(.tabs | length) == 2 and .tabs[1].active and .tabs[1].panes == 2'
ctl key q
wait_for second_tab_has_one_pane
ctl --file "$tmp/open-tab-toggle.ctl"
expect_toast "Open tern-kata opens the Pane in a split beside the focused Pane."
ctl remote disconnect loop
settle "$tmp/remote-gone.json" '(.tabs | length) == 1 and .tabs[0].active'
# A `W` agent's tab lands right of the tab of the Pane that started it; no other tab moves. Tabs are named by their first
# Pane's program, so the order is read from the program names: a shell tab is `zsh`/`bash`/..., a launched one is `sleep`.
tab_order() { ctl state | jq -r '[.tabs[] | if .panes == 1 and (.title | test("sleep")) then "agent" else "shell" end] | join(",")'; }
tab_order_is() { tern ctl --control "$tmp/control.sock" ready >/dev/null && [[ $(tab_order) == "$1" ]]; }
wait_tab_order() {
  wait_for tab_order_is "$1" || { echo "got tab order $(tab_order): $(ctl state | jq -c '.tabs')" >&2; return 1; }
}
ctl state | jq -e '.tabs | length == 1' >/dev/null
ctl tab new
ctl ready
ctl tab new
ctl ready
wait_tab_order shell,shell,shell
# Back in the first tab, the agent tab goes second, ahead of the two tabs already there.
ctl tab 1
ctl ready
ctl plugins run plugin.tab-launcher.agent-tab
wait_tab_order shell,agent,shell,shell
# From the last tab it is the new last tab.
ctl tab 4
ctl ready
ctl plugins run plugin.tab-launcher.agent-tab
wait_tab_order shell,agent,shell,shell,agent
# Started for the first tab's block while the third tab is current, the agent tab still goes second: Tern opens it last
# right of the current tab, and the plugin moves it beside the starting Pane's tab.
ctl tab 3
ctl ready
ctl plugins run plugin.tab-launcher.first-tab-agent
wait_tab_order shell,agent,agent,shell,shell,agent
# A prompt file with no starter or a starter that is gone leaves the tab where Tern opened it.
ctl tab 1
ctl ready
ctl plugins run plugin.tab-launcher.plain-tab
wait_tab_order shell,agent,agent,agent,shell,shell,agent
ctl tab 1
ctl ready
ctl plugins run plugin.tab-launcher.gone-tab
wait_tab_order shell,agent,agent,agent,agent,shell,shell,agent
# Back to one shell tab for what follows: close the launched tabs, then the extra shell tabs.
while index=$(ctl state | jq -r '[.tabs | to_entries[] | select(.value.title | test("sleep")) | .key + 1] | first // empty') && [[ -n $index ]]; do
  ctl tab "$index"
  ctl tab close
  ctl ready
done
while [[ $(ctl state | jq '.tabs | length') -gt 1 ]]; do
  ctl tab 2
  ctl tab close
  ctl ready
done
ctl tab 1
expect_panes 1
# A Pane started by hand is marked as a kata Pane when its title is `tern-kata` or its program's file name is tern-kata or
# tern-kata.exe, whatever the path, but a link is delivered only to one that is waited on or shows kata's screen. The real
# binary (through its wrapper script) sets the title and draws the screen, so a link focuses it and opens no second Pane. A
# stand-in with the program name draws no surface, so nothing can be delivered to it: the link opens a new Pane. The wrapper
# under another name is identified by title alone, and a longer name containing tern-kata is not a kata Pane at all.
standin_dir="$tmp/standin"
mkdir -p "$standin_dir"
# It prints while it waits for Enter so frames keep coming, or ctl focus would stall. EOF ends it too (status 1; a timeout
# is above 128), so a stand-in whose stdin closed doesn't spin.
printf '#!/bin/bash\nuntil read -t 0.2 line; (($? < 128)); do echo tick; done\n' >"$standin_dir/tern-kata"
# A file name that holds backslashes stands for a Windows path: Linux has no .exe files, but the program name Tern
# reports is what the plugin splits.
cp "$standin_dir/tern-kata" "$standin_dir/C:\\Tools\\tern-kata.exe"
cp "$standin_dir/tern-kata" "$standin_dir/my-tern-kata"
ln -s "$tmp/pane-bin/tern-kata" "$standin_dir/kata-pane"
chmod +x "$standin_dir"/*
# ctl focus stalls while a hand-started Pane runs, so the link is shown before the split and clicked in place.
start_hand_pane() { # $1 the shell word that starts the Pane, $2 optional text its surface shows once up (else the stand-in's tick)
  show_issue_link "kata://smoke/$first"
  ctl split right
  ctl ready
  printf 'run %s\n' "$(jq -rRn --arg command "$1" '$command | @json')" >"$tmp/start.ctl"
  ctl --file "$tmp/start.ctl"
  if [[ -n "${2:-}" ]]; then ctl plugins expect "$2"; else ctl expect tick; fi
  started=$(ctl state | jq -r '.focused.id')
}
link_focuses_pane() { # the click opened no Pane and focused the one started
  ctl click "$x" "$y" cmd
  ctl state >"$tmp/full-path.json"
  jq -e --argjson id "$started" '.tabs[0].panes == 2 and .focused.id == $id' "$tmp/full-path.json" >/dev/null
}
# The program ends back at the shell prompt, so the Pane is closed by hand.
end_hand_started_pane() { # $1 the key that ends the program
  ctl key "$1"
  ctl ready
  ctl close
  expect_panes 1
}
# expect_panes waits for every Pane to reach its prompt, which a running stand-in never does.
wait_panes() {
  wait_for panes_are "$1" || { echo "state: $(ctl state | jq -c '.tabs[0]')" >&2; return 1; }
}
link_opens_new_pane() { # the click opened a third Pane (the new kata) beside the stand-in
  ctl click "$x" "$y" cmd
  wait_panes 3
  ctl key q
  wait_panes 2
  # Focus went back to the left Pane; ctl focus would stall, so a click on the stand-in's Pane focuses it.
  read -r x y < <(ctl tree '.tv-grid' | jq -r '.nodes[1].rect | "\(.[0]+4) \(.[1]+8)"')
  ctl click "$x" "$y"
}
start_hand_pane "$standin_dir/tern-kata"
link_opens_new_pane
end_hand_started_pane Enter
start_hand_pane "$standin_dir/C:\\\\Tools\\\\tern-kata.exe"
link_opens_new_pane
end_hand_started_pane Enter
start_hand_pane "$standin_dir/kata-pane" '"local"'
link_focuses_pane
end_hand_started_pane q
# The real binary starts on the other Issue, so the link's select-issue must arrive for the first one to show.
start_hand_pane "$tmp/pane-bin/tern-kata --issue smoke/$second" '"Plugin second body"'
link_focuses_pane
ctl plugins expect '"Plugin first body"'
end_hand_started_pane q
# A real kata that quit back to its shell has no surface any more (kata's is discarded on quit). A shell that keeps the title
# kata set is still taken for a kata Pane, so only the missing surface keeps a link from going to it: the click opens a new
# kata Pane that shows the Issue, and the shell gets nothing. Tern's zsh integration resets the title at the prompt, so the
# shell is put in that state: it sets the title itself and runs a program that is not tern-kata.
start_hand_pane "$tmp/pane-bin/tern-kata --issue smoke/$second" '"Plugin second body"'
quit_shell=$started
ctl key q
shell_back() { ctl state | jq -e '.focused.running == null' >/dev/null; }
wait_for shell_back
ctl ready
printf 'run %s\n' "$(jq -rRn --arg command "printf '\\033]0;tern-kata\\007'; sleep 120" '$command | @json')" >"$tmp/start.ctl"
ctl --file "$tmp/start.ctl"
shell_is_kata() {
  ctl state | jq -e --argjson id "$quit_shell" '.focused.id == $id and (.focused.running // "" | tostring | test("sleep"))' >/dev/null &&
    [[ $(ctl tree ".tn-face[data-pane='$quit_shell']" | jq '.count') == 1 && $(ctl tree ".tn-face[data-pane='$quit_shell'] > *" | jq '.count') == 0 ]]
}
wait_for shell_is_kata || die "shell not taken for kata: $(ctl state | jq -c '.focused')"
# The title also starts the plugin's title pump, which reuses the Pane while it waits for a surface: 50 ticks of a 200 ms timer
# (10 s plus the queries between ticks) and nothing observable marks its end, so the wait is three times that; once the pump
# gives up, only a surface would make the Pane live. The sleep outlasts the wait, so it is ended with Ctrl+c below.
sleep 30 # proves a bound: the Pane stays unmade for kata for the pump's whole wait, so it is not shortened
quit_source=$(focused_id)
ctl click "$x" "$y" cmd
ctl plugins expect '"Plugin first body"'
wait_for panes_are 3
opened "$tmp/quit-shell.json" "$quit_source" 'true'
expect_no_toast "Cannot send the action to tern-kata"
expect_no_toast "Cannot send the click"
ctl key q
wait_for panes_are 2
read -r x y < <(ctl tree '.tv-grid' | jq -r '.nodes[1].rect | "\(.[0]+4) \(.[1]+8)"')
ctl click "$x" "$y"
end_hand_started_pane Ctrl+c
start_hand_pane "$standin_dir/my-tern-kata"
ctl click "$x" "$y" cmd
wait_panes 3
ctl key q
wait_panes 2
# Focus went back to the left Pane; ctl focus would stall, so a click on the stand-in's Pane focuses it.
read -r x y < <(ctl tree '.tv-grid' | jq -r '.nodes[1].rect | "\(.[0]+4) \(.[1]+8)"')
ctl click "$x" "$y"
end_hand_started_pane Enter
# A tern-kata that fails after its Pane drew its screen still closes the Pane, with no install toast. The stub runs the real
# tern-kata, which draws, and kills it and fails once `stub-fail` exists. The step waits until kata's screen shows (the workspace's
# name, asserted by `ctl plugins expect`), then makes the stub fail with no fixed wait, so a slow start cannot read as a failed
# one. By then kata has drawn, which keeps the close silent. Tern 0.9.57's `ctl focus` returns only when the stub has exited, hence
# it comes last.
cat >"$tmp/pane-bin/tern-kata" <<STUB
#!/bin/sh
exec 3<&0
env KATA_HOME=$KATA_HOME $tmp/app/tern-kata <&3 &
child=\$!
while [ ! -e "$tmp/stub-fail" ]; do sleep 0.2; done
kill -9 \$child
exit 1
STUB
ctl plugins run plugin.tern-kata.open
ctl plugins expect smoke
seen=0
failing_pane_closed() {
  panes=$(ctl state | jq -r '[.tabs[].panes] | add')
  if [[ $panes == 2 && $seen == 0 ]]; then
    seen=1
    touch "$tmp/stub-fail"
    ctl focus left
  fi
  [[ $seen == 1 && $panes == 1 ]]
}
wait_for failing_pane_closed || die "failing tern-kata Pane did not close (seen=$seen panes=$panes)"
expect_no_kata_toast
# A launch of tern-kata that fails before it draws closes its Pane and toasts by exit status: 2 (Go panic) and 3
# (the binary's own error) are a failed start; 1 can be either (PowerShell's not-found, and Windows reports every failing
# launch as 1); anything else, such as 127, is "not installed".
no_kata_toast() { ! tree_has "$failed_start_toast" && ! tree_has "$not_installed_toast" && ! tree_has "$didnt_start_toast"; }
expect_launch_toast() { # $1 the one startup-failure toast that must show, the rest text it must also carry
  wait_for no_kata_toast
  ctl plugins run plugin.tern-kata.open
  ctl focus left
  expect_toast "$1"
  for hint in "${@:2}"; do tree_has "$hint"; done
  for toast in "$failed_start_toast" "$not_installed_toast" "$didnt_start_toast"; do
    [[ $toast == "$1" ]] || expect_no_toast "$toast"
  done
  expect_panes 1
}
# The fallback: a tern-kata with TSP off hands its Pane to `kata tui`, titling it "kata tui" first. kata failing later is kata's
# quit, not a failed start: the Pane closes with no toast. The stand-in kata runs 10 s, time for the window to hear the title
# event before kata fails (a bound: the event comes with Tern's next frame).
printf '#!/bin/sh\ntouch %q\nsleep 10\nexit 1\n' "$tmp/fallback-started" >"$tmp/pane-bin/kata"
chmod +x "$tmp/pane-bin/kata"
printf '#!/bin/sh\nexec env TERN_TSP=0 KATA_HOME=%q %q "$@"\n' "$KATA_HOME" "$tmp/app/tern-kata" >"$tmp/pane-bin/tern-kata"
wait_for no_kata_toast
ctl plugins run plugin.tern-kata.open
ctl focus left
wait_for test -e "$tmp/fallback-started"
fallback_closed() { (( $(ctl state | jq '[.tabs[].panes] | add') == 1 )); }
wait_for fallback_closed
expect_no_kata_toast
rm "$tmp/pane-bin/kata"
for status in 2 3; do
  printf '#!/bin/sh\nexit %s\n' "$status" >"$tmp/pane-bin/tern-kata"
  expect_launch_toast "$failed_start_toast" "$update_hint"
done
printf '#!/bin/sh\nexit 1\n' >"$tmp/pane-bin/tern-kata"
expect_launch_toast "$didnt_start_toast" 'Install tern-kata' "$update_hint"
printf '#!/bin/sh\nexit 127\n' >"$tmp/pane-bin/tern-kata"
expect_launch_toast "$not_installed_toast" "$install_hint"
# The real binary failing before it connects exits 3, which reads as a failed start.
printf '#!/bin/sh\necho start\nexec %q --issue\n' "$tmp/app/tern-kata" >"$tmp/pane-bin/tern-kata"
expect_launch_toast "$failed_start_toast" "$update_hint"
rm "$tmp/pane-bin/tern-kata"
expect_launch_toast "$not_installed_toast" "$install_hint"
# The install command asks first: dismissing the picker opens no Pane, choosing a row opens one running the install one-liner.
printf 'palette "Install tern-kata"\nkey Enter\n' >"$tmp/install.ctl"
ctl --file "$tmp/install.ctl"
ctl ready
tree_has 'Windows (PowerShell)'
tree_has 'Linux or macOS'
ctl key Escape
expect_panes 1
ctl --file "$tmp/install.ctl"
ctl ready
tree_has 'Linux or macOS'
ctl key Enter
# Under Tern 0.9.55 the Pane may open only after this key returns: wait for it.
expect_panes 2
# The Pane waits for Enter after the script, then closes.
ctl expect Press
ctl key Enter
expect_panes 1
# The stand-in ends only on an empty line (Enter): the plugin sends a link's Issue to a kata Pane it opened as a non-empty line.
# Update tern-kata on a local session host runs `tern-kata update --pause` in a Pane and no plugin-only step: the binary
# brings the plugin along itself.
# A blocking read that also ends on EOF: the host half may start this as the supervised worker over pipes.
printf '#!/bin/bash\necho "$@" >%q\nprintf "Press Enter to close "\nwhile IFS= read -r line && [[ -n $line ]]; do :; done\n' "$tmp/update-args.txt" >"$tmp/pane-bin/tern-kata"
chmod +x "$tmp/pane-bin/tern-kata"
# A curl stand-in on the PATH records any plugin-only step (`sh -c "curl … | sh"`), which a local session host never runs.
printf '#!/bin/sh\necho "$@" >>%q\necho "curl: smoke stand-in refuses" >&2\nexit 1\n' "$tmp/plugin-step.log" >"$tmp/bin/curl"
chmod +x "$tmp/bin/curl"
printf 'palette "Update tern-kata"\nkey Enter\n' >"$tmp/update.ctl"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
[[ $(cat "$tmp/update-args.txt") == "update --pause" ]]
settle "$tmp/update-state.json" '.tabs[0].panes == 2'
ctl expect Press
# The local update finishes first, so the checks below exercise the watcher with a local session host.
ctl key Enter
expect_panes 1
# The watcher polls once a second: 5 s let it act on the closed Pane.
sleep 5 # proves a bound: the watcher (once a second) must not run a plugin step within 5 s of the closed Pane
[[ ! -e "$tmp/plugin-step.log" ]]
# Only a plugin step leaves the pending key that an "Updated" toast reports, so no key means no such toast.
! grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending set by a local update"
# A plugin reload while a second update Pane is open (a local update brings the plugin along) must not turn that Pane into a
# kata Pane: a link opens a new kata Pane instead of focusing the update Pane.
rm -f "$tmp/update-args.txt"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
ctl expect Press
# The plugin is linked, and a linked window plugin is left as it is: for the remote plugin step below it must look installed,
# so `tern plugin dir` names the fixtures folder it loads from. The reload below makes the plugin ask again.
real_tern=$(readlink "$tmp/bin/tern")
printf '#!/bin/sh\n[ "$1 $2" = "plugin dir" ] && { echo %q; exit 0; }\nexec %q "$@"\n' "$fixtures_dir" "$real_tern" >"$tmp/stub-tern"
chmod +x "$tmp/stub-tern"
mv -f "$tmp/stub-tern" "$tmp/bin/tern"
ctl plugins fixtures
ctl focus left
click_issue_link "kata://smoke/$first"
wait_for panes_are 3
# The new kata Pane is the stand-in too: Enter ends it, leaving the update Pane to the right.
ctl key Enter
expect_panes 2
ctl focus right
ctl key Enter
expect_panes 1
# On a remote session host the update also runs the plugin step on this machine; the curl stand-in makes it fail, which toasts
# the script's last stderr line and leaves no pending key behind.
rm -f "$tmp/plugin-step.log" "$tmp/update-args.txt"
ctl remote loopback loop
ctl ready
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
[[ $(cat "$tmp/update-args.txt") == "update --pause" ]]
ctl expect Press
ctl key Enter
expect_toast 'Cannot update the tern-kata plugin'
expect_toast 'curl: smoke stand-in refuses'
[[ -s "$tmp/plugin-step.log" ]]
! grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending left behind"
wait_for second_tab_has_one_pane
# A plugin reload while the plugin step still runs delivers the step's end to the reloaded window VM as a
# process_exit event: the toast then comes from the marker match, not from the old VM's callback. The curl stand-in records
# that it started, sleeps, then answers; the plugin reloads in between.
reload_during_step() {
  rm -f "$tmp/step-started" "$tmp/update-args.txt"
  printf '#!/bin/sh\n: >%q\nsleep 4\n%s\n' "$tmp/step-started" "$1" >"$tmp/bin/curl"
  chmod +x "$tmp/bin/curl"
  ctl --file "$tmp/update.ctl"
  wait_for test -s "$tmp/update-args.txt"
  [[ $(cat "$tmp/update-args.txt") == "update --pause" ]]
  ctl expect Press
  ctl key Enter
  wait_for test -e "$tmp/step-started"
  grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending not set while the step runs"
  ctl plugins fixtures
  # The stand-in is still asleep, so only the reloaded VM can see the step end.
  pending_cleared() { ! grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"; }
  wait_for pending_cleared
}
wait_for no_toast_up
reload_during_step 'echo "exit 0"'
expect_toast 'Updated the tern-kata plugin to v9.9.9.'
! grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending left behind after a reloaded success"
wait_for second_tab_has_one_pane
reload_during_step 'echo "curl: smoke stand-in refuses after a reload" >&2; exit 1'
expect_toast 'curl: smoke stand-in refuses after a reload'
expect_toast 'Cannot update the tern-kata plugin'
! grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending left behind after a reloaded failure"
wait_for second_tab_has_one_pane
# The original refusing stand-in again, for the checks below.
printf '#!/bin/sh\necho "$@" >>%q\necho "curl: smoke stand-in refuses" >&2\nexit 1\n' "$tmp/plugin-step.log" >"$tmp/bin/curl"
chmod +x "$tmp/bin/curl"
# A window plugin already at the release's version is left alone: no plugin step, and the toast says it is up to date.
wait_for no_toast_up
own_version=$(plugin_version "$tmp/plugin/plugin.toml")
printf '%s\n' "$own_version" >"$tmp/dist/version.txt"
rm -f "$tmp/plugin-step.log" "$tmp/update-args.txt"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
ctl expect Press
ctl key Enter
expect_toast "The tern-kata plugin v$own_version is up to date."
[[ ! -e "$tmp/plugin-step.log" ]]
wait_for second_tab_has_one_pane
# A linked window plugin is left as it is, as the install script would: no plugin step, and the toast says so.
ln -sfn "$real_tern" "$tmp/bin/tern"
ctl plugins fixtures
printf '9.9.9\n' >"$tmp/dist/version.txt"
rm -f "$tmp/plugin-step.log" "$tmp/update-args.txt"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
ctl expect Press
ctl key Enter
expect_toast 'The tern-kata plugin is linked, so it stays as it is.'
[[ ! -e "$tmp/plugin-step.log" ]]
wait_for second_tab_has_one_pane
ctl remote disconnect loop
# Tern toasts the disconnect a moment later; the Attachments toggle below waits it out (no_toast_up) once it has shown.
expect_toast 'Disconnected from loop'
jq -Rse 'contains("plugin window halves loaded count=2") and (contains("plugin bind left out") | not) and (contains("plugin hook exceeded its budget") | not)' "$tmp/tern.log" >/dev/null
# An Attachment the kata Pane opens with `tern open --preview <its download folder>/...` floats over the tab; the palette toggle
# puts it back in the side panel, and a file outside that folder is left to Tern.
attachment_dir="$tmp/cache/tern-kata/attachments/issue/1/v"
mkdir -p "$attachment_dir"
printf '# Glimpseable\n' >"$attachment_dir/note.md"
glimpse_shown() { tree_has "drag the header to keep it"; }
open_preview() {
  printf 'run %s\n' "$(jq -rRn --arg command "tern open --preview $1" '$command | @json')" >"$tmp/attachment.ctl"
  ctl --file "$tmp/attachment.ctl"
}
jq -e '.focused.prompt == true' <(ctl state) >/dev/null || die "attachment check needs a shell focused"
printf 'palette "Toggle Attachments panel"\nkey Enter\n' >"$tmp/attachment-toggle.ctl"
wait_for no_toast_up
ctl --file "$tmp/attachment-toggle.ctl"
expect_toast "tern-kata Attachments open in the side panel beside the Pane."
open_preview "$attachment_dir/note.md"
wait_for tree_has Glimpseable
! glimpse_shown || die "the side panel choice still floated the Attachment"
ctl focus left
ctl --file "$tmp/attachment-toggle.ctl"
expect_toast "tern-kata Attachments open floating over the tab."
open_preview "$attachment_dir/note.md"
wait_for tree_has "drag the header to keep it"
printf 'Plugin smoke passed: the Kata sidebar'"'"'s Waiting on you section showing a waiting agent with its Issue ref, going to it on a click and dropping it when it stops waiting, Attachments floating by default and in the side panel by choice, consecutive palette/key splits without reload, F9 opening a tab in the focused Pane'"'"'s directory and on a remote host by the palette toggle, real link open/focus/select, links reuse only the current tab'"'"'s kata Pane, shell-syntax Project link, links on a remote host'"'"'s Pane, quick quit without toast, the go-to-waiting command toasting with no agent waiting and moving nothing, links into Panes started by full path, backslash path and title alone, a longer name not matched, an agent tab opened right of the Pane'"'"'s tab and no other tab moved, startup-failure and not-installed toasts by exit status, Update tern-kata on a local session host running update --pause and no plugin step, the update Pane not a kata Pane after a plugin reload, a failed plugin step after Update tern-kata on a remote host toasting its last stderr line, no plugin step and an up-to-date toast when the window plugin is already at the release, no plugin step and a linked toast when the window plugin is linked, and (Tern 0.9.16 and later) a plugin step still running at a plugin reload ending as a process_exit in the reloaded window toasting its success with the pending key gone and its failure with the last stderr line, the worker widget card settling held runs and opening the Jobs Page through the kata Pane (keyboard included), and the old widget id leaving the bar once\n'
