# Sourced by the parts of the plugin smoke (pane-links.sh, sidebar-create.sh, worker-card.sh, install-update.sh and parked-agent.sh), which set
# $repo: a headless window of its own with a private copy of the plugin linked, a kata daemon with seeded Issues, and the helpers
# the parts share. A part given an argument takes it as the built binary. Each part ends with check_run_log.
part=$(basename "$0")
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo "$part" >"$tmp/smoke-running"
pid=
serve_pid=
export CGO_ENABLED=0 KATA_HOME="$tmp/kata" TERN_CONFIG_DIR="$tmp/config"
export TERN_DAEMON_SOCKET="$tmp/daemon.sock" STENCIL_LOG_DIR="$tmp/logs"
# The linked plugin's host half reads worker.toml from the config folder: point it at one of the run's own, which worker-card.sh fills in.
export XDG_CONFIG_HOME="$tmp/xdg-config" XDG_STATE_HOME="$tmp/xdg-state"
export STENCIL_LOG=warn,tern_plugins=debug,tern=debug
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP
check_run_log() {
  if grep -E 'plugin (window entry )?failed to load|plugin handler failed|plugin hook exceeded its budget|plugin bind left out|plugin style sheet has errors|plugin window mount (update )?failed|plugin UI failed' "$tmp/tern.log" >&2; then
    echo "$part: Tern logged the plugin errors above" >&2
    return 1
  fi
  grep -qF 'plugin window halves loaded count=2' "$tmp/tern.log"
}
cleanup() {
  status=$?
  trap - EXIT
  unlink_failed=
  if [[ -n "$pid" ]]; then
    if [[ $status -ne 0 ]]; then
      [[ ! -f "$tmp/tern.log" ]] || check_run_log || true # a plugin error may be why the part failed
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
  if [[ $status -ne 0 ]] && declare -F note_failure >/dev/null; then note_failure "$part" "$tmp"; fi
  [[ -z "$serve_pid" ]] || { kill "$serve_pid" 2>/dev/null || true; wait "$serve_pid" 2>/dev/null || true; }
  kata daemon stop >/dev/null 2>&1 || true
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -eq 0 ]]; then rm -rf "$tmp"; else printf '%s artifacts: %s\n' "$part" "$tmp" >&2; fi
  exit "$status"
}
trap cleanup EXIT
source "$(dirname "$0")/ctl.sh"
ctl() { ctl_call "$@"; }
plugin_time=1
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
toast_absent() {
  if tree_has "$1"; then echo "unexpected toast: $1" >&2; return 1; fi
}
# no_toast_pause: what would raise a toast runs at one of the plugin's looks, which are timers, a second apart at most, and a
# Pane seen exited gets one more look before its toast: two and a half seconds of the plugin's clock bring both. A toast
# lasts 5 s, so one raised in that time still shows.
no_toast_pause() { poll_sleep 0.1 2500; }
expect_no_toast() {
  no_toast_pause
  toast_absent "$1"
}
# The startup-failure toasts, told apart by these fragments: which one shows is the contract with the binary.
failed_start_toast='It may be older than this plugin. Run Update tern-kata'
not_installed_toast='It is not installed or not on PATH'
didnt_start_toast='It may be older than this plugin or not installed'
# Both install hints point to the palette command.
install_hint='Run Install tern-kata'
update_hint='Update tern-kata'
expect_no_kata_toast() {
  no_toast_pause
  toast_absent "$failed_start_toast"
  toast_absent "$not_installed_toast"
  toast_absent "$didnt_start_toast"
}
expect_toast() { wait_for tree_has "$1"; }
# Tern (0.9.54 on) drops an info or success toast while an error, warning or button toast is up, so a step whose check reads
# an info or success toast first waits until no toast shows: the toast before it (5 s at most, then its fade) has left,
# whatever its kind or text. Tern's toast layer draws each toast as one `.toast` element.
no_toast_up() { motion_ends; ctl tree ".toast" | jq -e '.ok and .count == 0' >/dev/null; }
# The timeline stands still between the waits (load_plugins in smoke/ctl.sh), and with it the fade of a toast whose time is up and
# the opening of a menu: this lets them run, so a toast that has expired leaves the tree and a menu's entries stand where a
# click finds them.
motion_ends() {
  printf 'thaw\nwait 400\nfreeze-anims\n' >"$tmp/motion-ends.ctl"
  ctl --file "$tmp/motion-ends.ctl" >/dev/null
}
mkdir -p "$tmp/workspace" "$tmp/bin" "$tmp/pane-bin" "$tmp/app"
fixture_plugins "$tmp"
if [[ $# -gt 0 ]]; then cp "$1" "$tmp/app/tern-kata"; else (cd "$repo" && go build -buildvcs=false -o "$tmp/app/tern-kata" ./cmd/tern-kata); fi
(cd "$repo" && go build -o "$tmp/app/omp" ./internal/worker/workertest/stub)
# As in run.sh, nothing goes to the user's cache or Docbank. Set after the builds, which use Go's cache there.
export XDG_CACHE_HOME="$tmp/xdg-cache" DOCBANK_HOME="$tmp/docbank" DOCBANK_TELEMETRY_ENABLED=0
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
# A second plugin stands in for the Pane's `W`: it opens a tab through the window's own new-tab path with a command
# shaped like an agent's (prompt file named for the starting Pane), as `tern new tab` does.
mkdir -p "$fixtures_dir/tab-launcher"
printf 'schema = 1\nid = "tab-launcher"\nname = "Tab launcher"\nversion = "0.0.1"\ndescription = "Smoke stand-in for W."\nwindow = "window.luau"\n' >"$fixtures_dir/tab-launcher/plugin.toml"
cat >"$fixtures_dir/tab-launcher/window.luau" <<'LUAU'
local function tab(cx: WindowCx, name: string)
    cx.layout:new_tab({command = "sleep 600 @/state/agent-prompts/" .. name .. ".md"})
end
-- The starter is the first tab's block while another tab is current: the agent tab opens away from its starter.
tern.command({id = "first-tab-agent", title = "Launch agent tab for the first tab", run = function(cx)
    local starter = 0
    for _, info in cx.session:tabs() do
        if info.position == 1 then starter = info.pane end
    end
    tab(cx, string.format("prompt-%.0f-12345", starter))
end})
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

# Window process PATH lacks tern-kata; Pane shells resolve it through bash's startup files: .bash_profile in a login shell,
# .bashrc in any other interactive one and, through BASH_ENV, in a script's. The Panes get $tmp as HOME, so the user's own
# startup files do not put their PATH in front.
export SHELL="$(command -v bash)"
export BASH_ENV="$tmp/.bashrc"
printf 'export PATH=%q:%q:"$PATH"\n' "$tmp/pane-bin" "$tmp/bin" >"$tmp/.bashrc"
# Tern keeps a resized Pane's size back from its shell for 100 ms of virtual time and waits for the prompt redrawn at it. A Pane
# opened and closed within that hold leaves the shell's size as it was, so no redraw comes and `ctl ready` never returns.
# `redraw=0` on the prompt turns both off.
printf '%s\n' 'PS1='\''\[\e]133;A;redraw=0\a\]$ '\' >>"$tmp/.bashrc"
printf '. %q\n' "$tmp/.bashrc" >"$tmp/.bash_profile"
export PATH="$tmp/bin:/usr/bin:/bin"
# Update tern-kata reads version.txt from here.
mkdir -p "$tmp/dist"
printf '9.9.9\n' >"$tmp/dist/version.txt"
serve_dir "$tmp/dist" "$tmp/http.log"
export TERN_KATA_BASE_URL="$serve_url" TERN_KATA_NO_UPDATE_CHECK=1
# The host half finds the worker's binary and the omp stub in this folder, not on PATH (the window half must not find tern-kata there).
export TERN_KATA_INSTALL_DIR="$tmp/host-bin"
# The shells get the startup files above (pane-bin holds the only tern-kata they can find), TERN_KATA_NO_UPDATE_CHECK and the rest.
HOME="$tmp" pass_env_to_shells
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
load_plugins
run_in_shell() { printf 'run %s\n' "$(jq -rRn --arg command "$1" '$command | @json')" >"$tmp/shell.ctl"; ctl --file "$tmp/shell.ctl"; }
focused_cwd_is() { [[ $(ctl state | jq -r '.focused.cwd') == "$1" ]]; }
printf 'palette "Toggle tern-kata in a tab"\nkey Enter\n' >"$tmp/open-tab-toggle.ctl"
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
second_tab_has_one_pane() { [[ $(ctl state | jq '.tabs[1].panes') == 1 ]]; }
# Tern writes a window plugin's tern.kv to kv.json off its UI thread, so a toggle's toast can show before the file has the choice:
# wait for the file.
kv_lacks() { ! grep -q "$1" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"; }
# `ctl remote loopback` waits a fixed 3 s for the daemon it starts, which a loaded machine can miss before anything is
# attached: remote_loopback asks again. Any other refusal ends the part at once.
loopback_answers() {
  local out
  out=$(ctl remote loopback "$1") && return 0
  [[ $out == *'the loopback daemon did not answer'* ]] || die "ctl remote loopback $1: $out"
  return 1
}
remote_loopback() { wait_for loopback_answers "$1"; }

# Tern gives a window's script 50 ms of real time to start and again to draw, and shows a card with the error in its place past
# that: on a busy machine the wait for the CPU alone can take as long. Presses that card's Reload for the mount of the bundle $1,
# as a person would, at most twice: a script that is too slow by itself fails its step, as does a card with any other error.
# An update past the limit fails the part all the same: Tern logs it (check_run_log).
declare -A starved_reloads=()
reload_if_starved() {
  local card=".plugin-mount[data-plugin='tern-kata'][data-ui='$1'] .plugin-ui > div" x y
  ctl tree "$card > p" | jq -e '.nodes[0].text // "" | test("exceeded [0-9]+ms")' >/dev/null || return 0
  (( ${starved_reloads[$1]:-0} < 2 )) || return 1
  read -r x y < <(ctl tree "$card > button" | jq -r '.nodes[0].rect // empty | "\(.[0] + 6) \(.[1] + 6)"') || return 1
  starved_reloads[$1]=$(( ${starved_reloads[$1]:-0} + 1 ))
  printf '%s: Tern stopped the %s window for its time limit; pressing Reload\n' "$part" "$1" >&2
  ctl click "$x" "$y"
}
