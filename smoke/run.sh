#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
# `flock <lock> run.sh` hands run.sh its lock fd, and every child would inherit it: a daemon or server that outlives a killed run
# would hold the lock for good. flock itself keeps the lock while run.sh runs, so close every fd above 2 here (not 255, bash's
# own script fd). Without /proc (macOS) nothing is closed.
if [[ -d /proc/self/fd ]]; then
  for inherited_fd in /proc/self/fd/*; do
    inherited_fd=${inherited_fd##*/}
    (( inherited_fd > 2 && inherited_fd != 255 )) && eval "exec $inherited_fd>&-" 2>/dev/null || true
  done
fi
# The plugin and the Pane need Tern 1.0.2 or newer (internal/model.MinTern), so the steps assume it.
source "$repo/smoke/ctl.sh"
tern_at_least 1.0.2 || { echo "smoke needs Tern 1.0.2 or newer" >&2; exit 1; }
# A run that is not a shard starts itself again, with --in-own-list, in a process list of its own (a bwrap PID namespace; files
# and network stay the host's): a cleanup or a step that stops the wrong process reaches only what this run started, and nothing it
# starts outlives it. The run's folders lie in one mktemp folder owned by this process, since the pids recorded inside mean nothing
# outside: without that, the sweep of a run beside it would take its daemons for a dead run's.
own_list=(bwrap --unshare-user --unshare-pid --die-with-parent --dev-bind / / --proc /proc)
if [[ ${1:-} == --in-own-list ]]; then
  shift
elif [[ -z ${SMOKE_SHARD:-} ]]; then
  if [[ -d /proc ]] && "${own_list[@]}" true 2>/dev/null; then
    run_dir=
    boxed=
    left() { find "$run_dir" -mindepth 1 -maxdepth 1 -name 'tmp.*'; }
    end_run() { # end_run <status>
      # Every script removes its own folder when it passes, so one left here is a failure's: this run's, that of a job that passed
      # on its rerun (its FLAKY line names it), or that of a step a signal cut short.
      [[ -z $run_dir || -n $(left) ]] || rm -rf "$run_dir" || true
      exit "$1"
    }
    # After an end a cleanup may not have lived to report: names what each folder was at, a job's that had failed before too. One with no
    # smoke-running is a build's, or that of steps that had passed.
    name_folders() {
      local folder
      while IFS= read -r folder; do
        if [[ -s $folder/smoke-running ]]; then
          echo "Smoke ended early; $(<"$folder/smoke-running") has its artifacts in $folder" >&2 || true
        else
          rm -rf "$folder" || true
        fi
      done < <(left)
    }
    stop_run() { # stop_run <status>: ends the namespace, and so every process in it, at once; a second signal changes nothing
      trap '' INT TERM HUP QUIT PIPE
      boxed=${boxed:-${!:-}}
      [[ -z $boxed ]] || { kill -KILL "$boxed" 2>/dev/null || true; wait "$boxed" 2>/dev/null || true; }
      [[ -z $run_dir ]] || name_folders
      end_run "$1"
    }
    trap 'stop_run 129' HUP
    trap 'stop_run 130' INT
    trap 'stop_run 131' QUIT
    trap 'stop_run 143' TERM
    "$repo/smoke/daemons.sh" sweep-folders spare
    run_dir=$(mktemp -d)
    "$repo/smoke/daemons.sh" own "$run_dir"
    TMPDIR=$run_dir "${own_list[@]}" "$repo/smoke/run.sh" --in-own-list "$@" <&0 &
    boxed=$!
    status=0
    wait "$boxed" || status=$?
    trap '' INT TERM HUP QUIT PIPE # the run is over: nothing to stop, and its pid may be another's by now
    (( status <= 128 )) || name_folders # killed, by the OOM killer say
    end_run "$status"
  fi
  [[ ! -d /proc ]] || echo "warning: smoke: bwrap cannot start here, so this run shares your process list" >&2
  # Such a run first stops the kata and Docbank daemons killed smoke runs left (smoke/daemons.sh), then removes their day-old
  # folders (owner exited; a recent failure's folder stays).
  "$repo/smoke/daemons.sh" sweep
  "$repo/smoke/daemons.sh" sweep-folders
fi

# The scripts that run beside the steps, each given the binary. The first five are the parts of the plugin smoke, one headless
# window each (smoke/plugin-window.sh).
extra_scripts=(pane-links.sh sidebar-create.sh worker-card.sh install-update.sh parked-agent.sh plugin-scenarios.sh supervision.sh team-drive.sh crunch-run.sh release-check.sh)

# With no argument the suite fans out. Step 62 waits a minute for an every-minute job's first occurrence and steps 81 and 82 on
# the release build, so those steps and the other scripts run beside the rest on their own headless Tern and kata daemon;
# a shard is one such run (SMOKE_SHARD set, the steps given as arguments, the binary built once in SMOKE_BIN).
# With arguments the run is only those: step files in the order given on one server, then the extra_scripts that are named
# (./smoke/run.sh smoke/steps/72-x.sh smoke/supervision.sh), handed the binary built once.
# A failed run ends with a line naming the failing step or script and the artifacts folder.
if [[ -z ${SMOKE_SHARD:-} && $# -eq 0 ]]; then
  export CGO_ENABLED=0
  source "$repo/smoke/ctl.sh"
  bin_dir=$(mktemp -d)
  "$repo/smoke/daemons.sh" own "$bin_dir"
  # The jobs are subshells that wait for a shard or script, so the signal goes to each job's own child; each of those
  # runs its cleanup on TERM, and the subshell ends with it, so `wait` returns once every cleanup is done. The release build
  # leads a process group of its own, which is signalled instead, so that the compilers under scripts/release.sh end with it:
  # SIGKILL, since a hung build may not heed less and all it leaves is under $bin_dir. No other job leads a group, so for those
  # the group signal fails and their child gets TERM. Only jobs still running are signalled: a finished job's pid may be
  # another process's by now.
  stop_jobs() {
    local job
    for job in $(jobs -pr); do
      kill -KILL -- "-$job" 2>/dev/null || pkill -TERM -P "$job" 2>/dev/null || true
    done
    wait 2>/dev/null || true
  }
  trap 'stop_jobs; rm -rf "$bin_dir"' EXIT
  trap 'exit 130' INT
  trap 'exit 131' QUIT # bash ignores it otherwise, while the programs of the run in its process group can die of it
  trap 'exit 143' TERM
  # -buildvcs=false keeps a build at a release tag a dev build: a stamped one opens its release notes over the Pane at its first start.
  (cd "$repo" && go build -buildvcs=false -o "$bin_dir/tern-kata" ./cmd/tern-kata)
  releases="$bin_dir/releases"
  mkdir -p "$releases/tmp"
  slow=(62-job-card.sh 81-install-from-release.sh 82-update-from-release.sh)
  # The rest is cut at steps that start from the freshly launched Pane (each shard has its own seeded Project), so the
  # four groups run side by side: steps 01-21, 22-31, 32-57 and 58 on.
  groups=("" "" "" "")
  for step in "$repo"/smoke/steps/*; do
    name=$(basename "$step")
    [[ " ${slow[*]} " != *" $name "* ]] || continue
    number=$((10#${name:0:2}))
    index=0
    (( number < 22 )) || index=1
    (( number < 32 )) || index=2
    (( number < 58 )) || index=3
    groups[index]+="$step "
  done
  jobs=()
  # The slowest job sets the suite's time: each records "<seconds> <name>" here, and a passing run names the slowest three.
  durations="$bin_dir/durations"
  # Each job gets its own fail log, where its shard appends "<step>; artifacts: <folder>"; a job that fails without a
  # line there (killed, or a script) is named by this function, so the last line always names every failure.
  load_now() { cut -d' ' -f1-3 /proc/loadavg 2>/dev/null || uptime; }
  timed() { # timed <name> <command...>
    local start=$SECONDS status=0 log
    log=$(mktemp "$bin_dir/failure.XXXXXX")
    # The command this job runs, exactly as run below, so a failed job reruns as a whole by running the same words again.
    printf '%s\n' "${@:2}" >"$log.args"
    SMOKE_FAIL_LOG=$log "${@:2}" || status=$?
    printf '%s %s\n' "$((SECONDS - start))" "$1" >>"$durations"
    if (( status )) && [[ ! -s $log ]]; then load_now >"$log.load"; printf '%s; failed without naming a step (see its output above)\n' "$1" >"$log"; fi
    return "$status"
  }
  export SMOKE_RUN_ID=$$ SMOKE_SHARD=1 SMOKE_BIN="$bin_dir/tern-kata" SMOKE_RELEASES="$releases" SMOKE_STEP_TIMES="$bin_dir/step-times"
  # The jobs start a moment apart, longest first (groupN is groups[N]), so that a loaded machine does not start a dozen Tern
  # servers at once. A shard or script the list misses still runs, last.
  start_order=(supervision.sh pane-links.sh group3 62-job-card.sh group1 release-check.sh worker-card.sh sidebar-create.sh group2
    81-install-from-release.sh 82-update-from-release.sh group0 install-update.sh parked-agent.sh team-drive.sh crunch-run.sh plugin-scenarios.sh)
  for name in group0 group1 group2 group3 "${slow[@]}" "${extra_scripts[@]}"; do
    [[ " ${start_order[*]} " == *" $name "* ]] || start_order+=("$name")
  done
  for name in "${start_order[@]}"; do
    case $name in
      group*)
        set -- ${groups[${name#group}]}
        first=$(basename "$1") last=$(basename "${!#}")
        timed "steps ${first:0:2}-${last:0:2}" "$0" "$@" & ;;
      [0-9]*) timed "$name" "$0" "$repo/smoke/steps/$name" & ;;
      *) timed "$name" "$repo/smoke/$name" "$SMOKE_BIN" & ;;
    esac
    jobs+=($!)
    sleep 0.2
  done
  # Steps 81 and 82 and supervision.sh serve a release built at the current version, and the last two update from a build older than
  # any release. One build of each serves all three, made beside the jobs (six cross-builds: a minute after a Go change):
  # release_dist and old_release (smoke/ctl.sh) wait for the status file. The build starts once every shard has its Pane up
  # (each leaves a shard-up file; a shard that failed before that holds the build back a minute at most) and runs at a lower
  # priority, so it is not one more load while the shards' servers start. Its temporary files stay in the run's folder.
  shards_up() { local up=("$releases"/shard-up.*); [[ -e ${up[0]} ]] && (( ${#up[@]} >= $1 )); }
  # Monitor mode for this one start gives the build its own process group. It reads no stdin, and ignores TTOU: a background
  # group that read the terminal, or wrote to one set to `stty tostop`, would be stopped. The group's leader ends the whole group
  # release_limit seconds (smoke/ctl.sh) after its start, whatever the jobs are doing. A signal to the run ends it through stop_jobs,
  # except a SIGKILL to the run's process group without bwrap: the build then runs until it finishes or that limit ends it.
  set -m
  (
    trap '' TTOU
    started=$SECONDS
    export TMPDIR="$releases/tmp"
    {
      wait_for -t 60 shards_up "$(( ${#groups[@]} + ${#slow[@]} ))" 2>/dev/null || echo "smoke: a shard is not up after 60 s; the release build starts without it" >&2
      renice -n 10 -p "$BASHPID" >/dev/null 2>&1 || true
      build_release_dist "$releases/dist" && build_old_release "$releases/tern-kata.old"
    } &
    building=$!
    while jobs -pr | grep -qx "$building" && (( SECONDS - started < release_limit )); do sleep 0.2; done
    status=hung
    jobs -pr | grep -qx "$building" || { status=0; wait "$building" || status=$?; }
    echo "$status" >"$releases/status.new" && mv "$releases/status.new" "$releases/status"
    [[ $status != hung ]] || kill -KILL -- "-$BASHPID"
  ) </dev/null &
  releases_pid=$!
  set +m
  failed=0
  for job in "${jobs[@]}"; do wait "$job" || failed=1; done
  wait "$releases_pid" 2>/dev/null || true
  # A release build that failed fails the run here: a rerun of the jobs that wait for it would read the same status.
  status=$(cat "$releases/status" 2>/dev/null || true)
  if [[ $status != 0 ]]; then
    hung=
    [[ $status != hung ]] || hung=": it did not finish within $release_limit s"
    for log in "$bin_dir"/failure.*; do
      [[ $log != *.args && $log != *.load && $log != *.running && -s $log ]] || continue
      printf 'Smoke failed at %s\n' "$(head -n1 "$log")" >&2
    done
    printf 'Smoke failed at the release build (scripts/release.sh, or the build of the old release)%s; see its output above\n' "$hung" >&2
    exit 1
  fi
  # A failed job (a shard of steps, or one script) reruns once as a whole, from its first step, on a fresh server, after everything
  # else has ended and the load has dropped: a step that fails because an earlier step of its shard left state fails again.
  # A job that passes the second time is reported as FLAKY with the load average and this run's servers from the moment it
  # failed (recorded by the failing shard's cleanup), and does not fail the run; one that fails again at any step fails it, as before.
  rerun_failures() { # leaves the failure lines still standing in $bin_dir/final
    local log line name rerun load args file status
    : >"$bin_dir/final"
    for log in "$bin_dir"/failure.*; do
      [[ $log == *.args || $log == *.load || $log == *.running ]] && continue
      [[ -s $log ]] || continue
      line=$(head -n1 "$log")
      name=${line%%;*}
      load=$(cat "$log.load" 2>/dev/null || echo unknown)
      args=()
      while IFS= read -r file; do args+=("$file"); done <"$log.args"
      rerun=$(mktemp "$bin_dir/rerun.XXXXXX")
      printf '\nRerunning the whole job that failed at %s\n' "$name"
      status=0
      # In the background, so a TERM to this script is handled at once and stop_jobs reaches the rerun's children.
      ( SMOKE_FAIL_LOG=$rerun "${args[@]}"; exit $? ) &
      wait $! || status=$?
      if (( status == 0 )); then
        printf '\nFLAKY %s (failed in the full run, passed on a rerun of its whole job; first failure: %s)\n' "$name" "$line"
        printf '  load average when it failed: %s\n' "$load"
        printf '  this run'"'"'s servers running when it failed:\n'
        if [[ -s $log.running ]]; then sed 's/^/    /' "$log.running"; else echo '    none recorded'; fi
      elif [[ -s $rerun ]]; then
        cat "$rerun" >>"$bin_dir/final"
      else
        printf '%s; failed again on rerun without naming a step (see its output above)\n' "$name" >>"$bin_dir/final"
      fi
    done
  }
  if (( failed )); then
    rerun_failures
    if [[ -s $bin_dir/final ]]; then
      printf 'Smoke failed at %s\n' "$(paste -sd, "$bin_dir/final" | sed 's/,/, /g')" >&2
      exit 1
    fi
  fi
  # slowest_of <count> <file of "<seconds> <name>" lines>: a rerun records its steps again, so each name counts once.
  slowest_of() {
    sort -rn "$2" | awk -v count="$1" '{ s = $1; $1 = ""; name = substr($0, 2) }
      !seen[name]++ && n++ < count { printf "%s%s %d s", sep, name, s; sep = ", " }'
  }
  [[ ! -s $SMOKE_STEP_TIMES ]] || printf '\nSlowest steps: %s\n' "$(slowest_of 10 "$SMOKE_STEP_TIMES")"
  printf '\nSmoke passed in %d s; slowest: %s\n' "$SECONDS" "$(slowest_of 3 "$durations")"
  exit 0
fi

# The arguments are step files, plus the scripts the fan-out runs beside them when named.
steps=()
extras=()
for arg in "$@"; do
  if [[ " ${extra_scripts[*]} " == *" $(basename "$arg") "* ]]; then extras+=("$arg"); else steps+=("$arg"); fi
done
(( $# )) || steps=("$repo"/smoke/steps/*)

if (( ${#steps[@]} == 0 )); then
  export CGO_ENABLED=0
  bin_dir=$(mktemp -d)
  "$repo/smoke/daemons.sh" own "$bin_dir"
  trap 'rm -rf "$bin_dir"' EXIT
  if [[ -n ${SMOKE_BIN:-} ]]; then
    cp "$SMOKE_BIN" "$bin_dir/tern-kata"
  else
    (cd "$repo" && go build -buildvcs=false -o "$bin_dir/tern-kata" ./cmd/tern-kata)
  fi
  current=
  for extra in "${extras[@]}"; do
    current=$(basename "$extra")
    "$extra" "$bin_dir/tern-kata" || { printf '\nSmoke failed at %s; its artifacts are named above\n' "$current" >&2; exit 1; }
  done
  printf '\nSmoke passed\n'
  exit 0
fi

tmp=$(mktemp -d)
"$repo/smoke/daemons.sh" own "$tmp"
echo setup >"$tmp/smoke-running" # what a stopped run names: the outer run.sh reads it
current=
in_extra=
server_pid=
proxy_pid=
# HTTP servers the steps start (release dist/ served from a local port): stopped on every exit.
http_pids=()
export CGO_ENABLED=0
export KATA_HOME="$tmp/kata"
export TERN_CONFIG_DIR="$tmp/config"
# SMOKE_TERN_SETTINGS=<file> runs Tern with that settings.json (a user's material, themes and widgets) instead of an empty
# config, to reproduce what the headless run does not show.
if [[ -n ${SMOKE_TERN_SETTINGS:-} ]]; then mkdir -p "$TERN_CONFIG_DIR" && cp "$SMOKE_TERN_SETTINGS" "$TERN_CONFIG_DIR/settings.json"; fi
export XDG_CONFIG_HOME="$tmp/xdg-config"
export XDG_STATE_HOME="$tmp/xdg-state"
# tern-kata downloads Attachments into os.UserCacheDir: keep them in $tmp, not the user's ~/.cache.
export XDG_CACHE_HOME="$tmp/xdg-cache"
export TERN_DAEMON_SOCKET="$tmp/tern-daemon.sock"
export STENCIL_LOG_DIR="$tmp/logs"
# The Pane's hourly `kata update --check` asks GitHub: the steps run without the network.
export TERN_KATA_NO_UPDATE_CHECK=1
# kata starts Docbank in DOCBANK_HOME, else ~/.docbank: every process of the run, the kata daemon started below included, has
# this one, so a Docbank a step sets up lives in $tmp and never serves the user's own store. Setting the home configures nothing.
export DOCBANK_HOME="$tmp/docbank" DOCBANK_TELEMETRY_ENABLED=0
unset KATA_SERVER KATA_AUTH_TOKEN KATA_AUTHOR TMUX STY ZELLIJ TERN_TSP

cleanup() {
  status=$?
  trap - EXIT
  # What the machine was doing at the failure, before this run stops its own servers: a rerun that passes reports it as FLAKY.
  if [[ $status -ne 0 && -n ${SMOKE_FAIL_LOG:-} ]]; then
    cut -d' ' -f1-3 /proc/loadavg >"$SMOKE_FAIL_LOG.load" 2>/dev/null || true
    [[ -z ${SMOKE_RUN_ID:-} ]] || "$repo/smoke/daemons.sh" run-processes "$SMOKE_RUN_ID" >"$SMOKE_FAIL_LOG.running" 2>/dev/null || true
  fi
  for http_pid in ${http_pids[@]+"${http_pids[@]}"}; do
    kill "$http_pid" 2>/dev/null || true
    wait "$http_pid" 2>/dev/null || true
  done
  if [[ -n "$proxy_pid" ]]; then
    kill "$proxy_pid" 2>/dev/null || true
    wait "$proxy_pid" 2>/dev/null || true
  fi
  if [[ -n "$server_pid" ]]; then
    if [[ $status -ne 0 && -z $in_extra ]]; then
      tern ctl --control "$tmp/control.sock" tree >"$tmp/tree.json" 2>/dev/null || true
      tern ctl --control "$tmp/control.sock" shot failure >/dev/null 2>&1 || true
    fi
    tern ctl --control "$tmp/control.sock" quit >/dev/null 2>&1 || true
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  kata daemon stop >/dev/null 2>&1 || true
  "$repo/smoke/daemons.sh" stop "$tmp"
  if [[ $status -ne 0 ]]; then
    if [[ -n $in_extra ]]; then
      rm -rf "$tmp" # the steps passed; the failed script keeps its own folder
      printf 'Smoke failed at %s; its artifacts are named above\n' "$current" >&2
    else
      [[ ! -f "$tmp/tern.log" ]] || cat "$tmp/tern.log" >&2
      # A step that knows why it failed writes the reason to $tmp/failure-reason: tern.log above buries what it printed.
      reason=$(head -c 400 "$tmp/failure-reason" 2>/dev/null | tr '\n' ' ' | sed 's/ $//') || reason=
      printf 'Smoke failed at %s; artifacts: %s%s\n' "${current:-setup}" "$tmp" "${reason:+; reason: $reason}" >&2
    fi
    if [[ -n ${SMOKE_FAIL_LOG:-} ]]; then
      printf '%s; artifacts: %s%s\n' "${current:-setup}" "$tmp" "${reason:+; reason: $reason}" >>"$SMOKE_FAIL_LOG"
    fi
  else
    rm -rf "$tmp"
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir -p "$tmp/workspace" "$KATA_HOME"
# q asks "Quit tern-kata?" unless kata's [tui] confirm_quit is false: the steps quit with one key, and the quit step turns it on.
printf '[tui]\nconfirm_quit = false\n' >"$KATA_HOME/config.toml"
source "$repo/smoke/ctl.sh"
kata_daemon_start
kata --workspace "$tmp/workspace" init --project smoke --json
kata --workspace "$tmp/workspace" create "Smoke first Issue" --body "First seeded body" --json
kata --workspace "$tmp/workspace" create "Smoke second Issue" --body "Second seeded body" --json
kata --workspace "$tmp/workspace" create "Smoke third Issue" --body "Third seeded body" --json
if [[ -n ${SMOKE_BIN:-} ]]; then
  cp "$SMOKE_BIN" "$tmp/tern-kata"
else
  (cd "$repo" && go build -buildvcs=false -o "$tmp/tern-kata" ./cmd/tern-kata)
fi

pass_env_to_shells
SHELL="$smoke_shell" tern serve --control "$tmp/control.sock" --out "$tmp/shots" --dir "$tmp/workspace" >"$tmp/tern.log" 2>&1 &
server_pid=$!
wait_for socket_ready "$server_pid" "$tmp/control.sock"

# Tern 0.7 lays out only the part of a long scroller near the screen, and `ctl tree` lists only laid-out nodes, so
# steps could not find rows or tabs below the fold. This sheet lays everything out, as Tern 0.6 did.
printf '* { content-visibility: visible !important; }\n' >"$tmp/visible.css"
tern ctl --control "$tmp/control.sock" css smoke-visible "$tmp/visible.css"

ctl() {
  if [[ ${1:-} == --file && $# -eq 2 ]]; then
    # A scenario's own `ready` line has the same 20 s limit: wait for the prompt here first, so the line returns at once.
    if grep -q '^ready' "$2"; then ctl_waiting ready >/dev/null; fi
    if grep -q '^run .*tern-kata' "$2"; then ctl_typed "$2"; return; fi
  fi
  ctl_call "$@"
}
# Tern's `run` types the line and then waits a fixed 1.2 s for it to print, whether or not it has. A launch file's `run`
# lines that start tern-kata are typed and entered instead, and the wait ends when the program has drawn its columns or
# an error, which is what the steps' next clicks and keys need. Any other program (kata tui) draws neither and keeps
# Tern's own wait.
ctl_typed() {
  local deadline=$((SECONDS + wait_limit))
  sed -E 's/^run (.*)$/type \1\nkey Enter/' "$1" >"$tmp/typed.ctl"
  tern ctl --control "$tmp/control.sock" --file "$tmp/typed.ctl"
  while (( SECONDS < deadline )); do
    tern ctl --control "$tmp/control.sock" tree "[data-id^='main.columns.'], [data-id='main.error']" | jq -e '.count > 0' >/dev/null && return 0
    sleep 0.05
  done
  printf 'tern-kata drew no columns or error within %s s of %s\n' "$wait_limit" "$1" >&2
  return 1
}
# VISUAL wins over EDITOR in tern-kata, so one inherited from the shell would replace the editor fixture.
printf 'ready\nrun "env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP -u VISUAL EDITOR=%s/smoke/editor.sh KATA_HOME=%s %s/tern-kata"\n' "$repo" "$KATA_HOME" "$tmp" >"$tmp/launch.ctl"
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke # a key typed before the Pane draws is dropped

expect_tree() {
  local deadline=$((SECONDS + wait_limit))
  while (( SECONDS < deadline )); do
    ctl tree "$1" >"$tmp/assert-tree.json"
    if jq -e "$2" "$tmp/assert-tree.json" >/dev/null; then return; fi
    sleep 0.02
  done
  cat "$tmp/assert-tree.json" >&2
  printf 'Native tree assertion failed: %s\n' "$2" >&2
  printf 'Native tree assertion failed on %s: %s\n' "$1" "$2" >"$tmp/failure-reason"
  return 1
}
# The footer is one line (Esc, a keys chip, the position counter) at every width; the chip unfolds the full legend and a key or a
# mode change folds it again. legend_open unfolds it when folded, and expect_legend is expect_tree that unfolds it on every poll,
# so a step reads the hints of a mode it has just entered.
legend_open() {
  local hints
  hints=$(ctl tree "[data-id^='dock.hints.grid.']" | jq '.count')
  (( hints > 1 )) && return 0
  ctl click "[data-id='dock.hints.keys']" >/dev/null 2>&1 || return 0
  wait_for -i 0.02 legend_unfolded || ctl click "[data-id='dock.hints.keys']" >/dev/null 2>&1
  rm -f "$tmp/failure-reason" # the miss above is tolerated
  return 0
}
legend_unfolded() { ctl tree "[data-id^='dock.hints.grid.']" | jq -e '.count > 1' >/dev/null; }
expect_legend() {
  local deadline=$((SECONDS + wait_limit))
  while (( SECONDS < deadline )); do
    legend_open
    ctl tree "$1" >"$tmp/assert-tree.json"
    if jq -e "$2" "$tmp/assert-tree.json" >/dev/null; then return; fi
    sleep 0.02
  done
  cat "$tmp/assert-tree.json" >&2
  printf 'Native tree assertion failed: %s\n' "$2" >&2
  printf 'Native tree assertion failed on %s: %s\n' "$1" "$2" >"$tmp/failure-reason"
  return 1
}
# The mode the footer's keys are in: collections, detail, list or other, read from the footer's role (tern-kata.keys.<mode>), so
# it takes no click on the keys chip: the last click before an Esc stays the one under test.
hint_mode() {
  local mode
  for mode in collections detail list; do
    if ctl tree "[data-id='dock.hints'][data-role~='tern-kata.keys.$mode']" | jq -e '.count == 1' >/dev/null; then
      echo "$mode"
      return 0
    fi
  done
  echo other
}
hint_in_mode() { [[ $(hint_mode) == "$1" ]]; }
hint_expect_mode() {
  wait_for -i 0.02 hint_in_mode "$1" || { printf 'Expected keys in %s, found %s\n' "$1" "$(hint_mode)" >&2; return 1; }
}
# pick_option <field data-id> <nth>: picks a popup card's select option with clicks, each acknowledged by the Pane before the
# next: the button click, until the footer offers "pick choice" (the Pane has the menu open; a card's footer shows its hints unfolded), then the option click, until it
# no longer does. A step then reads the Pane's state, not only Tern's, before its next click.
pick_option() {
  ctl click "[data-id='$1.control'] .sf-select-btn"
  expect_tree "[data-id='dock.hints']" '.ok and (.nodes[0].text | contains("pick choice"))'
  ctl click "[data-id='$1.control'] .sf-select-opt:nth-child($2)"
  expect_tree "[data-id='dock.hints']" '.ok and (.nodes[0].text | contains("pick choice") | not)'
}
quit_app() {
  ctl key q
  expect_tree "[data-id^='main.']" '.ok and .count == 0'
  wait_for -i 0.05 shell_idle
}
shell_idle() {
  ctl state >"$tmp/state.json" 2>/dev/null || true
  jq -e '.focused.prompt == true and .focused.running == null and .focused.busy == false' "$tmp/state.json" >/dev/null 2>&1
}


# kata v0.24 exits 7 (daemon_unavailable) when no daemon runs, still printing the status JSON on stdout; the empty list is the answer, not the exit status.
kata_daemon_gone() { local status; status=$(kata daemon status --json 2>/dev/null || true); jq -e '.daemons | length == 0' <<<"$status" >/dev/null; }
stop_live_daemon() {
  kata daemon stop
  wait_for kata_daemon_gone
}

# The full run starts its release build once its shards have come this far.
[[ -z ${SMOKE_RELEASES:-} ]] || : >"$SMOKE_RELEASES/shard-up.$$"
for step in "${steps[@]}"; do
  current=$(basename "$step")
  echo "$current" >"$tmp/smoke-running"
  rm -f "$tmp/failure-reason" # a reason a tolerated wait wrote in an earlier step is not this step's
  printf '\nRunning %s\n' "$(basename "$step")"
  step_start=$SECONDS
  case "$step" in
    *.ctl) ctl --file "$step" ;;
    *.sh) source "$step" ;;
    *) printf 'Unknown step %s: a step is a .ctl or .sh file under smoke/steps\n' "$step" >&2; exit 1 ;;
  esac
  printf 'Step passed %s\n' "$(basename "$step")"
  [[ -z ${SMOKE_STEP_TIMES:-} ]] || printf '%s %s\n' "$((SECONDS - step_start))" "${current%.*}" >>"$SMOKE_STEP_TIMES"
done
current=quit_app
echo "$current" >"$tmp/smoke-running"
quit_app
current=
rm -f "$tmp/smoke-running"
[[ -z ${SMOKE_SHARD:-} ]] || exit 0
in_extra=1
for extra in ${extras[@]+"${extras[@]}"}; do
  current=$(basename "$extra")
  "$extra" "$tmp/tern-kata"
done
in_extra=
current=
printf '\nSmoke passed\n'
