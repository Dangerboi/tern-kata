#!/usr/bin/env bash
# The plugin's host half supervises the worker with no Tern window: it starts `tern-kata worker` in a headless session
# daemon, restarts it with backoff, and starts it again after a daemon restart. Own temp state; no window is ever opened.
# Usage: smoke/supervision.sh [path to a built tern-kata]
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo supervision.sh >"$tmp/smoke-running"
daemon_pid=
serve_pid=
client=
tern_bin=$(command -v tern)
export CGO_ENABLED=0 KATA_HOME="$tmp/kata" TERN_CONFIG_DIR="$tmp/config" TERN_DAEMON_SOCKET="$tmp/daemon.sock"
export STENCIL_LOG_DIR="$tmp/logs" XDG_CONFIG_HOME="$tmp/xdg-config" XDG_STATE_HOME="$tmp/xdg-state"
# The info level of Tern's own crate (tern) logs the daemon's own stop ("daemon stopped
# kind=\"idle\""), which explains a host half that went quiet.
export STENCIL_LOG=warn,tern::plugin=warn,tern=info
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP TERN_PANE_SOCKET TERN_WINDOW_SOCKET
state="$XDG_STATE_HOME/tern-kata"
cleanup() {
  status=$?
  trap - EXIT
  stop_daemon
  [[ -z "$serve_pid" ]] || { kill "$serve_pid" 2>/dev/null || true; wait "$serve_pid" 2>/dev/null || true; }
  # A worker the daemon's death left behind is the smoke's own: end it, asking the binary this run built.
  "$tmp/bin/tern-kata" worker stop --now >/dev/null 2>&1 || true
  tern plugin unlink tern-kata >/dev/null 2>&1 || true
  kata daemon stop >/dev/null 2>&1 || true
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -eq 0 ]]; then rm -rf "$tmp"; else printf 'Supervision smoke artifacts: %s\n' "$tmp" >&2; [[ ! -f "$STENCIL_LOG_DIR/tern-daemon.log" ]] || tail -n 40 "$STENCIL_LOG_DIR/tern-daemon.log" >&2; fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
source "$repo/smoke/ctl.sh"
one_poll=13 # s: the host half polls every 10 s, so this covers one; the look that uses it proves that nothing starts and stays short
some_polls=45 # s: room for a start on a busy machine; three or four looks fit in it
mkdir -p "$tmp/bin" "$tmp/workspace" "$tmp/checkout" "$XDG_CONFIG_HOME/tern-kata" "$state"
if [[ $# -gt 0 ]]; then cp "$1" "$tmp/bin/tern-kata"; else (cd "$repo" && go build -buildvcs=false -o "$tmp/bin/tern-kata" ./cmd/tern-kata); fi
# The stub stands for omp. Both programs sit in a folder the daemon's PATH does not list: the host half must find them.
(cd "$repo" && go build -o "$tmp/bin/omp" ./internal/worker/workertest/stub)
export TERN_KATA_INSTALL_DIR="$tmp/bin"

kata_daemon_start
kata --workspace "$tmp/workspace" init --project smoke --json >/dev/null
cat >"$tmp/job.json" <<JSON
{"name":"Supervised smoke job","definition":{"version":1,"kind":"job","enabled":true,"trigger":{"kind":"manual"},
 "action":{"kind":"execute","prompt":"say done"},"checkout_key":"repo",
 "issue":{"kind":"per-run","title":"Supervised run"},"overlap":"forbid","catchup":"skip","grace_seconds":60}}
JSON
job=$(kata --workspace "$tmp/workspace" cron job create --file "$tmp/job.json" --json | jq -r '.job.uid')

attached() { grep -c 'daemon client attached' "$STENCIL_LOG_DIR/tern-daemon.log" 2>/dev/null || true; }
attached_since() { (( $(attached) > $1 )); } # $1 the count before
start_daemon() {
  local before
  # A short PATH, as a daemon started by a desktop launcher has: it lists neither tern-kata nor omp.
  env PATH=/usr/bin:/bin "$tern_bin" daemon --socket "$TERN_DAEMON_SOCKET" >"$tmp/daemon.out" 2>&1 &
  daemon_pid=$!
  wait_for socket_ready "$daemon_pid" "$TERN_DAEMON_SOCKET"
  # A session daemon with no panes stops 60 s after its start when no client has come, and 10 s after its last client leaves, and the
  # host half under test with it. So one client stays attached as long as the daemon runs. Asking it something every few seconds is
  # not enough: a daemon that stalls for 10 s on a busy machine finds itself idle before it sees who is waiting. On such a machine
  # the daemon also drops a client it could not answer in time (`tern events` ends with "Resource temporarily unavailable"), so
  # the client is started again whenever it ends while the daemon runs.
  before=$(attached)
  keep_client "$daemon_pid" >/dev/null 2>&1 &
  client=$!
  wait_for attached_since "$before"
}
keep_client() { # $1 the daemon's pid
  local events=
  trap '[[ -z $events ]] || kill "$events" 2>/dev/null; exit 0' TERM
  while kill -0 "$1" 2>/dev/null; do
    tern events >/dev/null 2>>"$tmp/client.err" &
    events=$!
    wait "$events" || true
    events= # ended: its pid may be another process's by the time a TERM comes
    sleep 0.2
  done
}
stop_daemon() {
  [[ -z "$client" ]] || { kill "$client" 2>/dev/null || true; wait "$client" 2>/dev/null || true; }
  client=
  [[ -z "$daemon_pid" ]] || { kill "$daemon_pid" 2>/dev/null || true; wait "$daemon_pid" 2>/dev/null || true; }
  daemon_pid=
  rm -f "$TERN_DAEMON_SOCKET"
}
worker_pid() { [[ -f "$state/worker.lock" ]] && cat "$state/worker.lock" || true; }
alive() { [[ -n "${1:-}" ]] && kill -0 "$1" 2>/dev/null; }
worker_gone() { ! alive "$1"; }
wait_gone() { wait_for worker_gone "$1"; } # $1 the pid
# The worker answers on its control socket: `worker status` works.
worker_answers() { "$tmp/bin/tern-kata" worker status >"$tmp/status.txt" 2>&1; }
# The waits below run up to wait_limit seconds; a caller that proves a bound passes the seconds as the last argument.
wait_worker() { # [$1 seconds]
  wait_for ${1:+-t "$1"} worker_answers || { cat "$tmp/status.txt" >&2; return 1; }
}
new_worker_answers() { # $1 the old pid
  local new
  new=$(worker_pid)
  [[ -n "$new" && "$new" != "$1" ]] && alive "$new" && "$tmp/bin/tern-kata" worker status >/dev/null 2>&1
}
wait_new_worker() { wait_for ${2:+-t "$2"} new_worker_answers "$1"; } # $1 the old pid, [$2 seconds]

# The daemon reloads a linked plugin whenever a file in its folder changes, and a reloaded host half starts the worker at
# once, with no wait. Link a private copy, so other work in the repository (a parallel check step) cannot reload it
# in the middle of the backoff measurement.
mkdir -p "$tmp/plugin"
copy_plugin "$tmp/plugin"
(cd "$tmp/plugin" && tern plugin link . --json >/dev/null)
# No worker.toml: the host half does nothing, quietly.
start_daemon
sleep 3 # proves a bound: no worker or log line may come from the host half within 3 s of its start without worker.toml
[[ -z "$(worker_pid)" ]] || { echo "a worker started without worker.toml" >&2; exit 1; }
if grep -qs 'tern-kata:' "$STENCIL_LOG_DIR/tern-daemon.log"; then echo "host half logged without worker.toml" >&2; exit 1; fi

cat >"$XDG_CONFIG_HOME/tern-kata/worker.toml" <<TOML
executor = "smoke-machine"
actor = "smoke"
[[projects]]
name = "smoke"
[checkouts]
repo = "$tmp/checkout"
[profiles.default]
command = "omp"
args = ["--stub-text", "supervised ok", "--stub-fail-when", "FAILME"]
TOML
# Every window is closed (none was ever opened); the worker comes up from the daemon alone.
wait_worker
grep -q 'Supervised by Tern' "$tmp/status.txt" || { echo "worker status does not say Tern supervises it" >&2; cat "$tmp/status.txt" >&2; exit 1; }
first=$(worker_pid)

# The job forbids overlap: a fresh worker may still be settling the last run (it shows succeeded before kata holds it
# settled), so a refusal saying so is retried for a while; so is a fresh worker that has not resolved its Project yet.
job_accepted() { # $1 the job's uid
  run_out=$("$tmp/bin/tern-kata" run "$1" 2>&1) && return 0
  grep -Eq 'is not settled|no job .* in a Project this worker serves' <<<"$run_out" || { echo "$run_out" >&2; exit 1; }
  return 1
}
runs_succeeded() { # $1 how many
  "$tmp/bin/tern-kata" worker status >"$tmp/status.txt"
  [[ $(grep -c '"Supervised smoke job"  succeeded' "$tmp/status.txt") -ge $1 ]]
}
accept_run() { # $1 the job's uid
  wait_for job_accepted "$1"
  grep -q accepted <<<"$run_out" || { echo "$run_out" >&2; return 1; }
}
run_job() { # $1 how many runs have succeeded when it returns
  accept_run "$job"
  wait_for runs_succeeded "$1" || { cat "$tmp/status.txt" >&2; return 1; }
}
run_job 1
# A crashing worker is restarted, and each quick crash waits longer than the last.
kill -9 "$first"
wait_new_worker "$first"
second=$(worker_pid)
epoch_us crash_at
kill -9 "$second"
wait_new_worker "$second"
epoch_us restarted_at
third=$(worker_pid)
restart_ms=$(( (restarted_at - crash_at) / 1000 ))
(( restart_ms >= 1800 )) || { echo "restart after a quick second crash came after $restart_ms ms: backoff missing" >&2; exit 1; }
run_job 2

# A daemon restart: the host half loads again and the worker runs again.
stop_daemon
# The worker may outlive the daemon (the next stage ends it): give it a moment to go with it. A short grace, not a
# requirement, so it keeps its 10 s and a worker that stays is not waited for until wait_limit.
wait_for -t 10 worker_gone "$third" 2>/dev/null || true
start_daemon
wait_worker
fourth=$(worker_pid)
alive "$fourth"
run_job 3
# The worker the old daemon left running keeps its lock, so the new host half starts none while it runs; when it ends, the
# next look starts a worker.
alive "$third" && kill -9 "$third"
wait_new_worker "$third"
run_job 4
good_config=$(<"$XDG_CONFIG_HOME/tern-kata/worker.toml")
# A crash loop on a broken worker.toml grows the wait to 32 s, past three polls; fixing the file drops the wait, so a worker
# starts at the next look.
fifth=$(worker_pid)
printf 'this is = = not toml\n' >"$XDG_CONFIG_HOME/tern-kata/worker.toml"
log_from=$(( $(wc -l <"$STENCIL_LOG_DIR/tern-daemon.log") + 1 ))
kill -9 "$fifth"
backoff_grew() { grown=$(tail -n +"$log_from" "$STENCIL_LOG_DIR/tern-daemon.log" | grep -m1 'restarting in 32 s'); }
wait_for backoff_grew || { echo "the broken config never grew the wait to 32 s" >&2; exit 1; }
printf '%s\n' "$good_config" >"$XDG_CONFIG_HOME/tern-kata/worker.toml"
wait_new_worker "$fifth" "$some_polls" || { echo "fixing worker.toml did not start a worker within $some_polls s" >&2; exit 1; }
epoch_us started_at
# The host half logs that line as it sets the wait, so a start that sat the wait out comes 32 s after the line's time or
# later. One before that dropped the wait; the look that sees the fixed file is due 10 s after the line, so 22 s are spare.
waited_ms=$(( started_at / 1000 - $(date -d "${grown%% *}" +%s%3N) ))
(( waited_ms < 32000 )) || { echo "fixing worker.toml did not drop the wait: a worker answered $waited_ms ms after the 32 s backoff began" >&2; exit 1; }
# The supervision rule lives in Go (worker.SupervisionOn, whose config folder is worker.ConfigDir). It answers `worker stop`
# ("a fresh worker" or "nothing will start it again") and the host half asks it through `worker supervised`; the host half
# either starts a worker at one of its looks (every 10 s) or does not. This end-to-end step checks the host half acts on the
# answer; that a start comes within one poll is checked above, after the broken worker.toml, and below, after a reload.
config="$XDG_CONFIG_HOME/tern-kata"
# stop_expecting <fresh|none>: `worker stop` the running worker and check what it promises.
stop_expecting() {
  local pid out
  pid=$(worker_pid)
  out=$("$tmp/bin/tern-kata" worker stop 2>&1) || { echo "worker stop failed: $out" >&2; return 1; }
  case "$1" in
    fresh) grep -q 'The plugin will start a fresh worker' <<<"$out" || { echo "worker stop did not promise a fresh worker: $out" >&2; return 1; } ;;
    none) grep -q 'Nothing will start it again' <<<"$out" || { echo "worker stop did not say nothing will start it again: $out" >&2; return 1; } ;;
  esac
  wait_gone "$pid"
}
# no_worker_within <seconds> <reason>: the host half starts none within the seconds (one_poll covers a poll).
# A bound the step proves, so the seconds stay fixed.
no_worker_within() {
  sleep "$1"
  [[ -z "$(worker_pid)" ]] || ! alive "$(worker_pid)" || { echo "a worker started although $2" >&2; return 1; }
}
# worker.manual beside worker.toml: stop promises nothing follows, and the host half starts none.
: >"$config/worker.manual"
stop_expecting none
no_worker_within "$one_poll" "worker.manual is present"
# Removing worker.manual: the host half starts a worker at one of its next looks (the wait proves a bound, some_polls), and
# stop promises a fresh one, which comes.
rm "$config/worker.manual"
wait_new_worker "" "$some_polls" || { echo "removing worker.manual did not start a worker within $some_polls s" >&2; exit 1; }
manual_worker=$(worker_pid)
stop_expecting fresh
wait_new_worker "$manual_worker" || { echo "the host half did not start the fresh worker stop promised" >&2; exit 1; }
# A plugin reload gives the host half fresh state while its worker runs on, as a Tern update's handoff does. The reloaded
# host half starts no second worker for worker.lock to refuse and knows the held answer (an older host.luau would log it
# as an unknown status); it names the running worker once, over two reloads and three looks, and starts a worker within a
# poll of its end.
adopted=$(worker_pid)
log_from=$(( $(wc -l <"$STENCIL_LOG_DIR/tern-daemon.log") + 1 ))
tern plugin reload tern-kata >/dev/null
# The fixed 15 s of looks prove a bound: the reload must leave the running worker alone within them.
for k in {0..14}; do # looks at 0.5 s (first load), then 3.5 s and 13.5 s (the load after the second reload)
  sleep 1
  if ((k == 2)); then epoch_us reloaded_at; tern plugin reload tern-kata >/dev/null; fi
done
since_reload=$(tail -n +"$log_from" "$STENCIL_LOG_DIR/tern-daemon.log")
[[ "$(worker_pid)" == "$adopted" ]] && alive "$adopted" || { echo "the reload replaced the running worker" >&2; exit 1; }
if grep -q 'already running on this machine' <<<"$since_reload"; then echo "the reloaded host half started a second worker" >&2; exit 1; fi
if grep -q '`worker supervised` exited with status' <<<"$since_reload"; then echo "the reloaded host half does not know the held answer" >&2; exit 1; fi
[[ $(grep -c "worker $adopted .*runs on from an earlier load of the plugin" <<<"$since_reload") -eq 1 ]] || { echo "the reloaded host half did not name the running worker once" >&2; exit 1; }
# The reloaded host half is told when the worker its earlier load started ends: it starts a worker at once, without waiting
# for its next poll, and logs the old one's exit.
log_from=$(( $(wc -l <"$STENCIL_LOG_DIR/tern-daemon.log") + 1 ))
kill -9 "$adopted"
wait_new_worker "$adopted" "$some_polls" || { echo "the reloaded host half did not start a worker within $some_polls s of the running one's end" >&2; exit 1; }
epoch_us started_at
# The second reload's load looks 0.5 s after it, then 10 s after each look ends: its second look is past at the kill (12 s of
# sleeps after the reload) and its third comes 20.5 s after the reload at the earliest. A worker that answers 20 s after the
# reload began or sooner was therefore not started by a poll; about 8 s of that are left at the kill.
since_reload_ms=$(( (started_at - reloaded_at) / 1000 ))
(( since_reload_ms < 20000 )) || { echo "the reloaded host half started a worker $since_reload_ms ms after its reload, not at once: a poll may have started it" >&2; exit 1; }
[[ $(tail -n +"$log_from" "$STENCIL_LOG_DIR/tern-daemon.log" | grep -c "worker $adopted exited with status") -eq 1 ]] || { echo "the reloaded host half did not log the old worker's exit once" >&2; exit 1; }
run_job 5
# The worker has no time limit and Tern streams its stderr to the daemon log as it comes. A job that fails three
# times in a row makes the worker write "job ... is paused after 3 failed runs" to stderr: that line must reach the daemon
# log once prefixed (the worker prefixes its own lines, so a doubled prefix is a bug), while the worker runs.
sed 's/"Supervised smoke job"/"Failing smoke job"/; s/say done/FAILME/; s/Supervised run/Failing run/' "$tmp/job.json" >"$tmp/failjob.json"
failjob=$(kata --workspace "$tmp/workspace" cron job create --file "$tmp/failjob.json" --json | jq -r '.job.uid')
for attempt in 1 2 3; do
  accept_run "$failjob"
done
worker_line_logged() { grep -Eq 'tern-kata worker: .*is paused after 3 failed runs' "$STENCIL_LOG_DIR/tern-daemon.log"; }
wait_for worker_line_logged || { echo "a line the worker wrote to stderr never reached the daemon log" >&2; exit 1; }
! grep -q 'tern-kata worker: tern-kata worker: ' "$STENCIL_LOG_DIR/tern-daemon.log" || { echo "a worker line was logged with a doubled prefix" >&2; exit 1; }
# `update` moves a supervised worker to the new binary: a release build older than the dist/ is what the host half starts,
# `update` against the local dist/ swaps it and stops the worker when idle, and the fresh worker the host half starts
# reports the new version. The plugin is linked here, so the update leaves it and says so.
up_version=$(plugin_version "$repo/plugin.toml")
release_dist up_dist "$tmp/update-dist"
serve_dir "$up_dist" "$tmp/update-server.log"
old_release "$tmp/bin/tern-kata.old"
mv "$tmp/bin/tern-kata.old" "$tmp/bin/tern-kata"
old_worker=$(worker_pid)
stop_expecting fresh
wait_new_worker "$old_worker" || { echo "no worker started from the older release build" >&2; exit 1; }
old_worker=$(worker_pid)
"$tmp/bin/tern-kata" worker status | grep -q 'tern-kata v0.0.1' || { echo "the worker is not the older build" >&2; exit 1; }
TERN_KATA_BASE_URL="$serve_url" "$tmp/bin/tern-kata" update >"$tmp/update.out"
grep -q 'Stopping when idle' "$tmp/update.out" || { echo "update did not stop the worker" >&2; cat "$tmp/update.out" >&2; exit 1; }
grep -q 'The plugin will start a fresh worker' "$tmp/update.out"
grep -q 'tern-kata plugin is linked' "$tmp/update.out"
wait_gone "$old_worker"
wait_new_worker "$old_worker" || { echo "the host half did not start a worker after update" >&2; exit 1; }
"$tmp/bin/tern-kata" worker status | grep -q "tern-kata v$up_version" || { echo "the new worker does not run v$up_version" >&2; exit 1; }
printf 'Supervision smoke passed: no config = nothing, worker started and run with no window, quick crashes back off, worker back after a daemon restart and when the worker it left behind ends, a reloaded host half leaves the running worker alone and starts one when it ends, update moves the supervised worker to the new release, host half and `worker stop` agree on worker.manual (marker, no marker) over the same config folder, fixing a broken worker.toml drops the wait\n'
