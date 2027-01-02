# 7 opens the Crunch Page: with no run it says so, and a run can be started from it. While one is on, the lead records a question (`crunch-lead question`), which
# raises an Attention request; choosing an answer on the Page writes it on the Issue and clears the request, and once the run is
# stopped the Page lists it as an earlier one. `tern-kata crunch --project` reaches the run from any folder. The stand-in lead and the session daemon of the step's own are those of the Crunch card step (95).
cp_repo="$tmp/crunch-page"
cp_config="$tmp/cp-config"
cp_state="$tmp/cp-state"
cp_sock="$tmp/cp-daemon.sock"
cp_standin="$tmp/cp-bin/omp"
mkdir -p "$cp_repo" "$cp_config/tern-kata" "$cp_state" "$tmp/cp-bin"
printf 'name = "omp"\ncommand = ["%s"]\n' "$cp_standin" >"$cp_config/tern-kata/agent.toml"
printf '#!/bin/sh\ntrap "kill \\$!" TERM\nsleep 600 &\nwait\n' >"$cp_standin"
chmod +x "$cp_standin"
cp_tern() { TERN_DAEMON_SOCKET="$cp_sock" tern "$@"; }
cp_daemon_pid=
cp_stop() {
  [[ -z "$cp_daemon_pid" ]] || { kill "$cp_daemon_pid" 2>/dev/null || true; wait "$cp_daemon_pid" 2>/dev/null || true; }
  cp_daemon_pid=
}
trap 'cp_status=$?; cp_stop; set +e; (exit $cp_status); cleanup' EXIT
git -C "$cp_repo" init -q -b main
git -C "$cp_repo" -c user.name=Smoke -c user.email=smoke@example.invalid -c commit.gpgsign=false commit -q --allow-empty -m first
kata --workspace "$cp_repo" init --project smokecp --json >/dev/null
kata --workspace "$cp_repo" create "Smoke crunch page question" --priority 2 --json >"$tmp/cp-issue.json"
cp_uid=$(jq -r '.issue.uid' "$tmp/cp-issue.json")
cp_short=$(jq -r '.issue.short_id' "$tmp/cp-issue.json")

cp_says() { printf '.ok and .count == 1 and (.nodes[0].text | contains("%s"))' "$1"; }
cp_page="[data-id='main.columns.list.crunch']"

tern daemon --socket "$cp_sock" >"$tmp/cp-daemon.log" 2>&1 &
cp_daemon_pid=$!
wait_for socket_ready "$cp_daemon_pid" "$cp_sock"
cp_pane=$(cp_tern new session cp-pane --json -- sleep 600 | jq -r '.block')

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP TERN_DAEMON_SOCKET=%s TERN_PANE=%s XDG_CONFIG_HOME=%s XDG_STATE_HOME=%s KATA_HOME=%s %s/tern-kata)"\n' "$cp_repo" "$cp_sock" "$cp_pane" "$cp_config" "$cp_state" "$KATA_HOME" "$tmp" >"$tmp/cp-launch.ctl"
ctl --file "$tmp/cp-launch.ctl"
expect_tree "[data-id='main.columns.list.issues.$cp_uid']" '.ok and .count == 1'
ctl key 7
expect_tree "[data-id='main.columns.list']" "$(cp_says 'No Crunch run is on in smokecp.')"
expect_tree "$cp_page" "$(cp_says 'None yet.')"
ctl key n
expect_tree "[data-id='layer.crunch.project']" "$(cp_says smokecp)"
ctl key Escape
ctl key 1

cp_record="$cp_state/tern-kata/crunch.json"

ctl key Z
ctl click "[data-id^='layer.crunch'][title^='Background']"
expect_tree "[data-id\$='.notice']" "$(cp_says 'Started Crunch on smokecp.')"
cp_run=$(jq -r '.runs[0].issue_uid' "$cp_record")

# The lead records a question.
printf '{"text":"Left or right?","options":["Left","Right"],"recommendation":"Right"}\n' >"$tmp/cp-question.json"
(cd "$cp_repo" && env -u KATA_SERVER -u KATA_AUTH_TOKEN TERN_DAEMON_SOCKET="$cp_sock" XDG_CONFIG_HOME="$cp_config" XDG_STATE_HOME="$cp_state" \
  TERN_KATA_CRUNCH="$cp_run" "$tmp/tern-kata" crunch-lead question "smokecp#$cp_short" --file "$tmp/cp-question.json" >/dev/null)
cp_requested() { kata --workspace "$cp_repo" show "$cp_uid" --json | jq -e '[.issue.metadata | to_entries[] | select(.value.message? // "" | contains("Crunch has a question"))] | length == '"$1" >/dev/null; }
cp_requested 1 || die "the question raised no Attention request"

ctl key 7
expect_tree "$cp_page" "$(cp_says 'Left or right?')"
expect_tree "$cp_page" "$(cp_says 'Right (recommended)')"
ctl key Enter
expect_tree "[data-id\$='.notice']" "$(cp_says 'Answered Q1.')"
expect_tree "$cp_page" "$(cp_says 'No question is waiting.')"
jq -e '.runs[0].questions[0] | .state == "answered" and .answer == "Right"' "$cp_record" >/dev/null || die "not answered: $(<"$cp_record")"
kata --workspace "$cp_repo" show "$cp_uid" --json | jq -e '[.comments[].body | select(contains("tern-kata-answer"))] | length == 1' >/dev/null
cp_requested 0 || die "the request was not cleared"

# Another folder reaches the run by its Project's name, as the Pane noted where that is.
cp_cli() { (cd / && env -u KATA_SERVER -u KATA_AUTH_TOKEN XDG_CONFIG_HOME="$cp_config" XDG_STATE_HOME="$cp_state" "$tmp/tern-kata" crunch "$@"); }
cp_cli status --project smokecp >"$tmp/cp-status.txt" || die "status by name: $(<"$tmp/cp-status.txt")"
grep -q 'smokecp' "$tmp/cp-status.txt" || die "status by name: $(<"$tmp/cp-status.txt")"
! cp_cli status >"$tmp/cp-nowhere.txt" 2>&1 || die "a folder with no Project was taken: $(<"$tmp/cp-nowhere.txt")"

# Stopping the run ends it at once, and the Page then lists it.
ctl key Z
ctl click "[data-id^='layer.crunch'][title^='Stop']"
expect_tree "[data-id\$='.notice']" "$(cp_says 'it has ended')"
# The card holds the options again, its Project field among them; under it is the ended run.
expect_tree "[data-id='layer.crunch.project']" "$(cp_says smokecp)"
ctl key Escape
expect_tree "$cp_page" "$(cp_says 'Earlier runs')"
expect_tree "$cp_page" "$(cp_says 'nothing was worked')"
ctl key Enter
expect_tree "[data-id='main.columns.detail.viewport.content']" "$(cp_says 'Crunch run')"

quit_app
cp_stop
trap cleanup EXIT
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
