# The Jobs Page says this machine's worker serves the Project, and R runs an adapter job on it now. The Runs Page then follows the run:
# the agent's output tail shows while it runs and it ends succeeded. A run held after the worker and its agent were killed shows its
# reason, and u resumes it from the Pane. Own worker (temp XDG config and state, the worker test stub as the agent), jobs and Pane; it
# cleans up. `o` opens a Tern tab in the live Tern, which the headless harness does not have, so the driver tests cover its command.
rd_dir="$tmp/workspace"
rd_bin="$tmp/rd-bin"
rd_config="$tmp/rd-config"
rd_state="$tmp/rd-state"
rd_checkout="$tmp/rd-checkout"
rd_release="$tmp/rd-release" # the slow agent holds its turn open until this file exists
mkdir -p "$rd_bin" "$rd_config/tern-kata" "$rd_state" "$rd_checkout"
(cd "$repo" && go build -o "$rd_bin/omp" ./internal/worker/workertest/stub)
cat >"$rd_config/tern-kata/worker.toml" <<TOML
executor = "smoke-box"
actor = "smoke"
[[projects]]
name = "smoke"
[checkouts]
repo = "$rd_checkout"
[profiles.default]
command = "$rd_bin/omp"
[profiles.slow]
command = "$rd_bin/omp"
args = ["--stub-text", "stub says all checked", "--stub-wait-for", "$rd_release"]
[profiles.hang]
command = "$rd_bin/omp"
args = ["--stub-hang-first", "--stub-text", "resumed ok"]
TOML
rd_env=(env XDG_CONFIG_HOME="$rd_config" XDG_STATE_HOME="$rd_state")
rd_job() { # name profile
  cat >"$tmp/rd-job.json" <<JSON
{"name":"$1","definition":{"version":1,"kind":"job","enabled":true,"trigger":{"kind":"manual"},
 "action":{"kind":"execute","prompt":"say done"},"checkout_key":"repo","options":{"profile":"$2"},
 "issue":{"kind":"per-run","title":"Smoke run detail"},"overlap":"forbid","catchup":"skip","grace_seconds":60}}
JSON
  kata --workspace "$rd_dir" cron job create --file "$tmp/rd-job.json" --json | jq -r '.job.uid'
}
rd_slow=$(rd_job "Smoke slow run" slow)
rd_hang=$(rd_job "Smoke hang run" hang)

rd_worker_pid=
rd_hang_stub="$rd_bin/omp .*--stub-hang-first" # a regex for pgrep/pkill -f: the worker puts its own arguments between the binary and the profile's
rd_worker_admits() { "${rd_env[@]}" "$tmp/tern-kata" worker status 2>/dev/null | grep -q 'admitting'; }
rd_start_worker() {
  "${rd_env[@]}" "$tmp/tern-kata" worker >>"$tmp/rd-worker.log" 2>&1 &
  rd_worker_pid=$!
  wait_for rd_worker_admits || { cat "$tmp/rd-worker.log" >&2; return 1; }
}
rd_stop() {
  [[ -z "$rd_worker_pid" ]] || { kill "$rd_worker_pid" 2>/dev/null || true; wait "$rd_worker_pid" 2>/dev/null || true; }
  rd_worker_pid=
  pkill -9 -f -- "$rd_hang_stub" 2>/dev/null || true
}
trap 'rd_status=$?; rd_stop; set +e; (exit $rd_status); cleanup' EXIT
rd_start_worker

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u KATA_INBOX_USER -u TMUX -u STY -u ZELLIJ -u TERN_TSP XDG_CONFIG_HOME=%s XDG_STATE_HOME=%s KATA_HOME=%s %s/tern-kata --as smoke)"\n' "$rd_dir" "$rd_config" "$rd_state" "$KATA_HOME" "$tmp" >"$tmp/rd-launch.ctl"
ctl --file "$tmp/rd-launch.ctl"

# The Jobs Page says the worker runs and serves the Project.
ctl key 2
expect_tree "[data-id='main.columns.list.jobs.$rd_slow']" '.ok and .count == 1'
expect_tree "[data-id='main.columns.list.worker']" '.ok and .count == 1 and (.nodes[0].text | contains("Worker smoke-box") and contains("slots in use"))'

# R runs the selected job now; the Runs Page shows it running with the agent's words so far, then succeeded.
ctl click "[data-id='main.columns.list.jobs.$rd_slow']"
ctl key R
ctl key 3
expect_tree "[data-id^='main.columns.list.runs.']" '.ok and .count >= 1 and (.nodes[0].text | contains("running") and contains("Smoke slow run") and contains("smoke-box"))'
# The Runs Page keeps its selection across Pages, which earlier steps left on their own run: g selects the newest.
ctl key g
ctl key enter
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("stub says all checked")))'
touch "$rd_release" # the checks while it ran are done: let the agent end its turn
expect_tree "[data-id^='main.columns.list.runs.']" '.ok and (.nodes[0].text | contains("succeeded") and contains("Smoke slow run"))'
ctl key escape

# A run whose worker and agent were killed is held; the Pane shows why, and u resumes it.
# The first run's slot frees a moment after kata shows it succeeded.
rd_run=
rd_run_started() { rd_run=$("${rd_env[@]}" "$tmp/tern-kata" run "$rd_hang" 2>/dev/null | awk '{print $2}') || true; [[ -n "$rd_run" ]]; }
wait_for rd_run_started
rd_hang_stub_running() { pgrep -f -- "$rd_hang_stub" >/dev/null; }
wait_for rd_hang_stub_running
# The process exists before the worker saves its start record; a kill in between leaves the run held as "Launch not confirmed",
# which is a different hold than the one this step shows. Kill once the journal says started.
rd_run_started_saved() { jq -e '.phase == "started"' "$rd_state/tern-kata/runs/$rd_run/run.json" >/dev/null 2>&1; }
wait_for rd_run_started_saved
kill -9 "$rd_worker_pid"
wait "$rd_worker_pid" 2>/dev/null || true
rd_worker_pid=
pkill -9 -f -- "$rd_hang_stub" || true
rd_start_worker
rd_worker_holds() { "${rd_env[@]}" "$tmp/tern-kata" worker status | grep -q "held"; }
wait_for rd_worker_holds
ctl key ctrl+r
expect_tree "[data-id='main.columns.list.runs.$rd_run']" '.ok and .count == 1 and (.nodes[0].text | contains("held") and contains("Interrupted"))'
ctl click "[data-id='main.columns.list.runs.$rd_run']"
ctl key enter
rd_detail_continues() {
  ctl key ctrl+r
  ctl tree "[data-id^='main.columns.detail']" | jq -e '[.nodes[].text] | any(contains("Why"))' >/dev/null
}
wait_for rd_detail_continues
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Interrupted"))) and ([.nodes[].text] | any(contains("Why")))'
# u is refused until the worker would resume the run (mayResume), which its status says as Resumable.
rd_resumable() { "${rd_env[@]}" "$tmp/tern-kata" worker status --json 2>/dev/null | jq -e --arg u "$rd_run" '.Runs[] | select(.UID == $u) | .Resumable' >/dev/null; }
wait_for rd_resumable
# Resume still reads the Issue and renews the lease at kata after that check, so under load a press can be refused for a reason
# that clears with time (resume.go: the Issue "could not be read", the lease "is not held", the Project "admits nothing" or is "at
# capacity"). Press u again only for those; any other refusal ends the step at once with its text.
rd_row_succeeded() { ctl tree "[data-id='main.columns.list.runs.$rd_run']" | jq -e '.ok and .count == 1 and (.nodes[0].text | contains("succeeded"))' >/dev/null; }
rd_run_json() { "${rd_env[@]}" "$tmp/tern-kata" worker status --json 2>/dev/null | jq -c --arg u "$rd_run" '.Runs[] | select(.UID == $u)'; }
rd_fatal=
rd_resumed() {
  rd_row_succeeded && return 0
  local run state refusal notice
  run=$(rd_run_json) || true
  [[ -n $run ]] || return 1 # the status call failed (the worker's socket under load): ask again
  state=$(jq -r '.State // ""' <<<"$run")
  if [[ $state != held* ]]; then
    # Only an end other than success is fatal; every state on the way (admitted, launching, running, resuming, ...) keeps waiting,
    # and the Pane's row follows the worker a moment later.
    case $state in
      failed* | cancel* | skipped | unknown*)
        rd_fatal="the run is $state, not succeeded"
        return 0 ;;
    esac
    return 1
  fi
  refusal=$(jq -r '.ResumeRefusal // ""' <<<"$run")
  notice=$(ctl tree "[data-id^='main.notice']" | jq -r '[.nodes[]?.text] | join(" ")')
  if [[ -n $refusal || $notice == *"Cannot resume"* ]]; then
    case "$refusal $notice" in
      *"could not be read"* | *"lease is not held"* | *"admits nothing"* | *"at capacity"*) ;;
      *) rd_fatal="resume refused: ${refusal:-$notice}"; return 0 ;;
    esac
  fi
  ctl key u
  return 1
}
if ! wait_for rd_resumed || [[ -n $rd_fatal ]] || ! rd_row_succeeded; then
  echo "run $rd_run did not resume: ${rd_fatal:-timed out}" >&2
  echo "run $rd_run did not resume: ${rd_fatal:-timed out}; worker state: $(rd_run_json | jq -r ".State" || true)" >"$tmp/failure-reason"
  "${rd_env[@]}" "$tmp/tern-kata" worker status >&2 2>&1 || true
  ctl tree "[data-id='main.columns.list.runs.$rd_run']" >&2 || true
  ctl tree "[data-id^='main.notice']" >&2 || true
  exit 1
fi

# Clean up: end the worker, delete the jobs, and give the later steps the plain Pane back.
rd_stop
trap cleanup EXIT
quit_app
for job in "$rd_slow" "$rd_hang"; do
  event=$(kata --workspace "$rd_dir" cron job show "$job" --json | jq -r '.job.definition_event_uid')
  kata --workspace "$rd_dir" cron job delete "$job" --expected-event-uid "$event" --json >/dev/null
done
ctl --file "$tmp/launch.ctl"
expect_tree "[data-id^='main.columns.list.issues']" '.ok and .count >= 1'
