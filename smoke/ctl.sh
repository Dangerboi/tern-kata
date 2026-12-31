# Sourced by run.sh, plugin-window.sh, plugin-scenarios.sh, supervision.sh, team-drive.sh, crunch-run.sh and release-check.sh, which set $repo and $tmp; run.sh,
# plugin-window.sh and release-check.sh serve Tern on "$tmp/control.sock".
# Tern's own waits (`ready`, `expect`, ...) give up after a fixed 20 s that `tern ctl` cannot lengthen, and a shell
# starting while a dozen shards run at once can need longer. They are asked again until wait_limit seconds have passed;
# a condition that never comes still fails, and every other command runs once.
wait_limit=${SMOKE_WAIT_LIMIT:-120}
# The kata client gives each request 5 s by default (KATA_HTTP_TIMEOUT, a Go duration: cmd/kata/client.go envHTTPTimeout). While the
# shards load the machine a write takes 8 to 15 s, the client cancels it and the daemon rolls it back, so the step fails; every smoke
# script sources this file, and pass_env_to_shells hands the value to Tern's shells, so the Panes' kata gets room too.
export KATA_HTTP_TIMEOUT=${KATA_HTTP_TIMEOUT:-30s}
source "$repo/scripts/plugin-info.sh"
# Microseconds since the epoch; EPOCHREALTIME's radix character follows the locale.
epoch_us() { printf -v "$1" '%s' "${EPOCHREALTIME//[.,]/}"; }
# trace_failures: names the file, line and command of any command that ends a script run by itself (the plugin smoke's parts, release-check.sh),
# which has no step name for run.sh to print. A command whose failure is handled (`||`, `if`) is not named.
trace_failures() {
  set -E
  trap 'trace_err "$LINENO" "$BASH_COMMAND"' ERR
}
# source_line <file> <line>: the trimmed text of that line, or "(source unreadable)"; never fails, so no trap runs from it.
source_line() {
  local text
  text=$(sed -n "${2}p" "$1" 2>/dev/null | sed 's/^[[:space:]]*//') || text=
  printf '%s' "${text:-(source unreadable)}"
}
# trace_where <line> <kind> [command]: sets trace_last to where a failure happened. Called only by trace_err and die, whose own two frames it
# skips. <line> is the failing line in the innermost frame, <kind> "failed" or "die", [command] the failing command. It names the running script's
# own top-level line first (the outermost call, or <line> when the failure is at top level) and its text, then, when the failure is
# inside functions, the innermost location: "(<kind> inside FN at file:line[: command])". When the outermost function is the EXIT trap's
# cleanup, that function's failing line is named instead, since the line it was called from is not a line of the script; so is the
# failing line of a file the script sources, which says more than the `source` line.
trace_where() {
  local n=${#FUNCNAME[@]} s=2 o file line inner=
  o=$((n - 2))
  if (( s >= n - 1 )); then
    file=${BASH_SOURCE[n - 1]} line=$1
  elif [[ ${FUNCNAME[o]} == cleanup || ${FUNCNAME[o]} == source ]]; then
    file=${BASH_SOURCE[o]}
    if (( o == s )); then line=$1; else line=${BASH_LINENO[o - 1]} inner=" ($2 inside ${FUNCNAME[s]} at ${BASH_SOURCE[s]##*/}:$1${3:+: $3})"; fi
  else
    file=${BASH_SOURCE[n - 1]} line=${BASH_LINENO[o]}
    inner=" ($2 inside ${FUNCNAME[s]} at ${BASH_SOURCE[s]##*/}:$1${3:+: $3})"
  fi
  trace_last="${file##*/}:$line: $(source_line "$file" "$line")$inner"
}
# The ERR trap: names the script's own top-level line and the command written there, at any depth. A failure inside a function
# adds where it happened (the helper's file, line and command). A trap in a subshell or command substitution only prints: it
# cannot change the parent's trace_last, and the parent's own trap names the line that ran it.
trace_err() {
  trace_where "$1" failed "$2"
  printf '%s failed\n' "$trace_last" >&2
}
# die <message>: ends the script with the message, which the failure line carries too, and names the line that called it, then the
# top-level line it came from when a helper called it.
die() {
  printf '%s\n' "$*" >&2
  [[ -z ${tmp:-} ]] || printf '%s\n' "$*" >"$tmp/failure-reason"
  trace_where "${BASH_LINENO[0]}" die
  exit 1
}
# note_failure <script name> <artifacts folder>: the script's cleanup calls it on a failure. Under the full run (SMOKE_FAIL_LOG set)
# it writes the line that names the failure for run.sh's last line: the command trace_failures saw last, the wait that
# timed out ($tmp/failure-reason), the machine's load and this run's servers, which a rerun that passes reports as FLAKY.
note_failure() {
  local reason
  [[ -n ${SMOKE_FAIL_LOG:-} ]] || return 0
  reason=$(head -c 400 "$2/failure-reason" 2>/dev/null | tr '\n' ' ' | sed 's/ $//') || reason=
  printf '%s; failed at %s%s; artifacts: %s\n' "$1" "${trace_last:-an untraced command (see its output above)}" "${reason:+; reason: $reason}" "$2" >>"$SMOKE_FAIL_LOG"
  cut -d' ' -f1-3 /proc/loadavg >"$SMOKE_FAIL_LOG.load" 2>/dev/null || true
  [[ -z ${SMOKE_RUN_ID:-} ]] || "$repo/smoke/daemons.sh" run-processes "$SMOKE_RUN_ID" >"$SMOKE_FAIL_LOG.running" 2>/dev/null || true
}
# pass_env_to_shells: headless Tern (0.9.35) starts its shells with a private HOME, ZDOTDIR, TMPDIR and XDG folders and only
# the system folders on PATH, and passes nothing else of this script's environment. Steps expect what an older Tern gave them:
# the caller's PATH, HOME and XDG folders. Tern starts $SHELL, so this writes a wrapper that exports this script's values of
# those variables (as set when it is called; one unset in its environment keeps Tern's value) and runs the real shell, and sets
# smoke_shell to it: start Tern with SHELL="$smoke_shell". The wrapper has the real shell's name, since Tern picks its shell
# integration by that name (a shell it does not know reports no running command in `ctl state`). Tern's integration lives in
# ZDOTDIR for zsh and ENV for bash, so neither is set directly: set straight, it replaces the integration, and a shell then
# reports neither prompt nor folder (a `remote loopback` tab never becomes ready). The integration's .zshenv puts back
# KITTY_ORIG_ZDOTDIR, so the script's ZDOTDIR goes there.
pass_env_to_shells() {
  local name exports= real=${SHELL:-$(command -v zsh || command -v bash)}
  [[ -n $real ]] || { echo "pass_env_to_shells: no SHELL, zsh or bash" >&2; return 1; }
  for name in PATH HOME TMPDIR BASH_ENV XDG_CONFIG_HOME XDG_STATE_HOME XDG_CACHE_HOME XDG_DATA_HOME TERN_KATA_NO_UPDATE_CHECK DOCBANK_HOME DOCBANK_TELEMETRY_ENABLED SMOKE_RUN_ID KATA_HTTP_TIMEOUT; do
    [[ -z ${!name+set} ]] || exports+="export $name=$(printf %q "${!name}")"$'\n'
  done
  [[ -z ${ZDOTDIR+set} ]] || exports+="export KITTY_ORIG_ZDOTDIR=$(printf %q "$ZDOTDIR")"$'\n'
  mkdir -p "$tmp/shell"
  smoke_shell="$tmp/shell/${real##*/}"
  printf '#!/usr/bin/env bash\n%sexec %q "$@"\n' "$exports" "$real" >"$smoke_shell"
  chmod +x "$smoke_shell"
}
# kata_daemon_start [args]: starts a kata daemon with a HOME of its own in the run's folder. The daemon reads the built-in search by
# meaning choice the Kenn apps share from ~/.kenn: with it set on this machine the daemon would search by meaning and the steps
# that expect search by words would fail. Every `kata daemon start` of a smoke script goes through this one function, whichever
# KATA_HOME it is given, so no daemon a smoke script starts reads the user's home. A daemon the Pane starts itself (step 75, through
# `kata daemon recover`) has the real HOME.
kata_daemon_start() {
  mkdir -p "$tmp/daemon-home"
  HOME="$tmp/daemon-home" kata daemon start "$@"
}
# kata_daemon_restart: the same daemon again, with the same HOME.
kata_daemon_restart() { HOME="$tmp/daemon-home" kata daemon restart; }
# wait_for [-t seconds] [-i interval] <command...>: polls (every 0.1 s unless -i gives the seconds) until the command succeeds,
# for up to wait_limit seconds, and names the command when time runs out. Where Tern runs window plugins (plugin_time), each
# pause passes the interval of virtual time and at least half a second: most such waits are for a plugin timer (the host half's
# 10 s poll, a toast's 5 s), which a wait has no reason to sit out in real time. Half a second keeps ten looks at a toast that
# lasts 5 s (info, warning, error) and four at one that lasts 2 s (success).
wait_for() {
  local limit=$wait_limit interval=0.1 now deadline virtual_ms
  while :; do
    case ${1:-} in
      -t) limit=$2; shift 2 ;;
      -i) interval=$2; shift 2 ;;
      *) break ;;
    esac
  done
  printf -v virtual_ms %.0f "${interval}e3"
  (( virtual_ms >= 500 )) || virtual_ms=500
  epoch_us deadline
  deadline=$((deadline + limit * 1000000))
  until "$@"; do
    epoch_us now
    (( now < deadline )) || {
      printf 'timed out after %s s waiting for: %s\n' "$limit" "$*" >&2
      [[ -z ${tmp:-} ]] || printf 'timed out after %s s waiting for: %s\n' "$limit" "$*" >"$tmp/failure-reason"
      return 1
    }
    poll_sleep "$interval" "$virtual_ms"
  done
}
# poll_sleep <seconds> [virtual ms]: a pause. Headless Tern runs plugin timers and ages toasts on its own virtual time, which
# also follows the real time between two ctl commands: on a busy machine, where a look takes seconds, a toast was gone before
# anything looked. So a script whose Tern runs window plugins sets plugin_time and keeps Tern's timeline stopped (load_plugins
# leaves it stopped, and `ctl advance` stops it too), and each pause moves the clock on by `ctl advance`: as much virtual time
# as real, or the milliseconds given. A toast then lasts the same number of looks however slow the looks are. What stands still
# is toasts, motion and the window half's timers; the host half's timers also follow real time, as before. With the timeline
# stopped nothing fades or slides, so a wait for something to leave lets it run first (motion_ends in smoke/plugin-window.sh).
poll_sleep() {
  sleep "$1"
  [[ -n ${plugin_time:-} ]] || return 0
  local ms=${2:-}
  [[ -n $ms ]] || printf -v ms %.0f "${1}e3"
  tern ctl --control "$tmp/control.sock" advance "$ms" >/dev/null 2>&1 || true # no window yet, or one already gone
}
# pass_time <seconds>: lets that much real and virtual time pass, for a check that nothing happens within it. Half a second at a
# time, so the two clocks stay together and what a plugin timer starts has real time to finish.
pass_time() {
  local left=$(($1 * 2))
  while (( left-- > 0 )); do poll_sleep 0.5; done
}
# wait_settled <command...>: polls the command (every 0.05 s, through wait_for) until what it prints is the same on three reads in
# a row, which is when whatever it reads has stopped moving. Callers that expect a change wait for it first, as a late effect
# would otherwise pass as settled.
wait_settled() {
  local prev=. same=0
  settled_read() {
    local cur
    cur=$("$@")
    if [[ $cur == "$prev" ]]; then
      (( ++same < 3 )) || return 0
    else
      same=0
    fi
    prev=$cur
    return 1
  }
  wait_for -i 0.05 settled_read "$@"
}
# socket_ready <pid> <socket>: the process has made its socket; a process that exited ends the smoke at once.
socket_ready() {
  [[ -S $2 ]] && return 0
  kill -0 "$1" 2>/dev/null || die "process $1 exited before it made $2"
  return 1
}
# tern_at_least <version>: the tern on PATH is that version or newer.
tern_at_least() {
  : "${tern_version:=$(tern --version | sed -n 's/^tern \([0-9.]*\).*/\1/p')}"
  [[ -n $tern_version ]] || { echo "cannot read tern's version" >&2; exit 1; }
  [[ $(printf '%s\n%s\n' "$tern_version" "$1" | sort -V | sed -n 1p) == "$1" ]]
}
# fixture_plugins <dir>: makes the crate folder headless Tern takes its fixtures from, under <dir>, and sets fixtures_dir to
# the folder `ctl plugins fixtures` loads plugins from: the crate folder's sibling `tern-plugins/fixtures`. A plugin in the
# wrong one is not an error: the command loads nothing and still answers ok.
fixture_plugins() {
  export STENCIL_FIXTURE_ROOT="$1/crates/tern"
  fixtures_dir="$STENCIL_FIXTURE_ROOT/../tern-plugins/fixtures"
  mkdir -p "$STENCIL_FIXTURE_ROOT/goldens" "$fixtures_dir"
}
# load_plugins: loads the plugins of the fixtures folder (again), with Tern's timeline running, and stops the timeline when
# they are loaded (poll_sleep says why it is stopped). A load ends with 450 ms of Tern's clock, in which the window half's
# first timer runs, and it reads its stored state there, before the host half's first look at 500 ms; with the timeline
# stopped only the host half's clock would move, and the host half would be first. The three commands go in one call, so no
# time passes between them.
load_plugins() {
  printf 'thaw\nplugins fixtures\nfreeze-anims\n' >"$tmp/load-plugins.ctl"
  ctl --file "$tmp/load-plugins.ctl"
}
# tree_has <text>: the rendered tree (toasts included, which are not terminal text) holds the text.
tree_has() { ctl tree | jq -e --arg text "$1" 'tostring | contains($text)' >/dev/null; }
# serve_dir <dir> <log>: serves the folder on a free local port, which python reports in the log; sets serve_pid and serve_url.
serve_dir() {
  serve_log=$2
  : >"$serve_log"
  # Unbuffered, or python 3.15 keeps the "Serving" line in its buffer. The server is recorded in http_pids (stopped by run.sh's
  # cleanup) before the wait, so a failed wait leaves no server behind either.
  python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$1" >"$serve_log" 2>&1 &
  serve_pid=$!
  http_pids+=("$serve_pid")
  wait_for serve_url_logged
}
serve_url_logged() {
  serve_url=$(sed -n 's|^Serving HTTP on 127.0.0.1 port \([0-9]*\).*|http://127.0.0.1:\1|p' "$serve_log")
  [[ -n $serve_url ]]
}
# copy_plugin <dir>: the files a release carries, as `tern plugin install` would get them.
copy_plugin() {
  local f
  for f in $plugin_files; do cp "$repo/$f" "$1/"; done
}
# The full run builds the release folder and the old release once, beside its jobs, in SMOKE_RELEASES (dist/, tern-kata.old, and
# status once both are built): run_releases waits for that build and fails when it failed, or returns 1 when the run has none.
# release_limit is how long the build may take: run.sh's build ends itself that long after its start and records "hung" as
# its status, and a script gives up after waiting that long for it.
release_limit=${SMOKE_RELEASE_LIMIT:-600}
run_releases() {
  [[ -n ${SMOKE_RELEASES:-} ]] || return 1
  wait_for -t "$release_limit" test -s "$SMOKE_RELEASES/status" || die "this run's release build did not finish within $release_limit s"
  case $(<"$SMOKE_RELEASES/status") in
    0) ;;
    hung) die "this run's release build did not finish within $release_limit s" ;;
    *) die "this run's release build failed (see its output above)" ;;
  esac
}
# release_dist <var> <dir>: sets the variable to the release folder to serve: the run's when it has one, else one built
# in <dir> at the plugin's current version.
release_dist() {
  if run_releases; then
    printf -v "$1" '%s' "$SMOKE_RELEASES/dist"
  else
    build_release_dist "$2"
    printf -v "$1" '%s' "$2"
  fi
}
build_release_dist() { "$repo/scripts/release.sh" "v$(plugin_version "$repo/plugin.toml")" "$1" >/dev/null; }
# old_release <out>: the binary built with a release version older than any real one, copied from the run's when it has one.
old_release() {
  mkdir -p "$(dirname "$1")"
  if run_releases; then cp "$SMOKE_RELEASES/tern-kata.old" "$1"; else build_old_release "$1"; fi
}
build_old_release() { (cd "$repo" && go build -ldflags "-X main.version=v0.0.1" -o "$1" ./cmd/tern-kata); }
# rect <selector>: the first match's "x y w h", whole pixels.
rect() { ctl tree "$1" | jq -er '.nodes[0].rect | map(floor) | "\(.[0]) \(.[1]) \(.[2]) \(.[3])"'; }
# drag <selector> <x> <y>: presses on the element's middle, moves in steps and releases at x y. It waits for the element's rect to
# settle first: a card that just moved slides into its column, and a read mid-slide would press on the card beneath it.
drag() {
  local ex ey ew eh
  wait_settled rect "$1"
  read -r ex ey ew eh < <(rect "$1")
  local sx=$((ex + ew / 2)) sy=$((ey + eh / 2))
  printf 'down %s %s\nmove %s %s\nmove %s %s\nmove %s %s\nup %s %s\n' \
    "$sx" "$sy" $((sx + 6)) $((sy + 6)) $(((sx + $2) / 2)) $(((sy + $3) / 2)) "$2" "$3" "$2" "$3" >"$tmp/drag.ctl"
  ctl --file "$tmp/drag.ctl"
}
ctl_call() {
  case "${1:-}" in
    ready | expect | git-read | link-read | completing) ctl_waiting "$@" ;;
    plugins) if [[ ${2:-} == expect ]]; then ctl_waiting "$@"; else tern ctl --control "$tmp/control.sock" "$@"; fi ;;
    *) tern ctl --control "$tmp/control.sock" "$@" ;;
  esac
}
ctl_waiting() {
  local out tries=0 deadline=$((SECONDS + wait_limit))
  while :; do
    if out=$(tern ctl --control "$tmp/control.sock" "$@"); then
      printf '%s\n' "$out"
      return 0
    fi
    if [[ $out != *'timed out after'* ]] || (( SECONDS >= deadline )); then
      printf '%s\n' "$out"
      return 1
    fi
    # In a plugin part Tern's timeline stands still (poll_sleep), and these commands pass none of it: what a try waits for
    # may need a timer of the window half, so the clock moves on before the next try. By two seconds in all: an error toast
    # lasts 5 s, and one raised early in this wait must still show at the end of an expect_no_toast (2.5 s) that follows.
    (( ++tries > 2 )) || [[ -z ${plugin_time:-} ]] || tern ctl --control "$tmp/control.sock" advance 1000 >/dev/null 2>&1 || true
  done
}
