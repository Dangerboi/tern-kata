# Shift+Z opens the Crunch card over the Project shown. With no run it holds the options, at their defaults, and a preview of what
# a run would work; Background starts a run, and the card then shows its state and pauses, continues and stops it.
# A stand-in script named omp (a Crunch lead must be omp) only waits, and the Pane's blocks live on a session daemon of the
# step's own, as in the Background agent step (77) (its header says why). The run itself is driven in smoke/crunch-run.sh.
cr_repo="$tmp/crunch-card"
cr_config="$tmp/cr-config"
cr_state="$tmp/cr-state"
cr_sock="$tmp/cr-daemon.sock"
cr_standin="$tmp/cr-bin/omp"
mkdir -p "$cr_repo" "$cr_config/tern-kata" "$cr_state" "$tmp/cr-bin"
printf 'name = "omp"\ncommand = ["%s"]\n' "$cr_standin" >"$cr_config/tern-kata/agent.toml"
printf '#!/bin/sh\ntrap "kill \\$!" TERM\nsleep 600 &\nwait\n' >"$cr_standin"
chmod +x "$cr_standin"
cr_tern() { TERN_DAEMON_SOCKET="$cr_sock" tern "$@"; }
cr_daemon_pid=
# The stand-in ends with the daemon that holds its block.
cr_stop() {
  [[ -z "$cr_daemon_pid" ]] || { kill "$cr_daemon_pid" 2>/dev/null || true; wait "$cr_daemon_pid" 2>/dev/null || true; }
  cr_daemon_pid=
}
trap 'cr_status=$?; cr_stop; set +e; (exit $cr_status); cleanup' EXIT
git -C "$cr_repo" init -q -b main
git -C "$cr_repo" -c user.name=Smoke -c user.email=smoke@example.invalid -c commit.gpgsign=false commit -q --allow-empty -m first
kata --workspace "$cr_repo" init --project smokecr --json >/dev/null
kata --workspace "$cr_repo" create "Smoke crunch card ready" --priority 2 --label smoke-crunch --json >"$tmp/cr-issue.json"
cr_uid=$(jq -r '.issue.uid' "$tmp/cr-issue.json")
cr_short=$(jq -r '.issue.short_id' "$tmp/cr-issue.json")
kata --workspace "$cr_repo" create "Smoke crunch card later" --priority 3 --force-new --json >/dev/null

tern daemon --socket "$cr_sock" >"$tmp/cr-daemon.log" 2>&1 &
cr_daemon_pid=$!
wait_for socket_ready "$cr_daemon_pid" "$cr_sock"
# The daemon exits once idle: the block the Pane stands in keeps it up.
cr_pane=$(cr_tern new session cr-pane --json -- sleep 600 | jq -r '.block')

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP TERN_DAEMON_SOCKET=%s TERN_PANE=%s XDG_CONFIG_HOME=%s XDG_STATE_HOME=%s KATA_HOME=%s %s/tern-kata)"\n' "$cr_repo" "$cr_sock" "$cr_pane" "$cr_config" "$cr_state" "$KATA_HOME" "$tmp" >"$tmp/cr-launch.ctl"
ctl --file "$tmp/cr-launch.ctl"
expect_tree "[data-id='main.columns.list.issues.$cr_uid']" '.ok and .count == 1'

cr_card="[data-id^='layer.crunch']"
# The card's nodes: the field or line <name>, and its button or choice.
cr_at() { printf "[data-id='layer.crunch.%s']" "$1"; }
cr_button() { printf "[data-id^='layer.crunch'][title^='%s']" "$1"; }
cr_says() { printf '.ok and .count == 1 and (.nodes[0].text | contains("%s"))' "$1"; }
cr_chosen="[data-id='layer.crunch.priority.control'] [aria-selected='true']"
cr_record="$cr_state/tern-kata/crunch.json"
cr_runs() { jq -e "(.runs | length) == $1" "$cr_record" >/dev/null 2>&1; }

# The options start at their defaults: P3 as the lowest priority, no label and no cap.
ctl key Z
expect_tree "$(cr_at priority)" "$(cr_says 'Lowest priority')"
expect_tree "$cr_chosen" "$(cr_says P3)"
for cr_field in label limit parallel; do
  expect_tree "$(cr_at "$cr_field").empty" '.ok and .count == 1'
done

# The Label field suggests the Project's labels: one typed in part is filled in, and one that fits none is said at once.
expect_tree "$(cr_at completion)" "$(cr_says smoke-crunch)"
ctl type '"smo"'
ctl key Ctrl+Space
expect_tree "$(cr_at label)" "$(cr_says smoke-crunch)"
ctl key Escape
expect_tree "$cr_card" '.ok and .count == 0'
ctl key Z

# A label no Issue has starts nothing: the card opens again and says why.
ctl type '"crunch-trail"'
expect_tree "$(cr_at completion)" "$(cr_says 'No label of this Project starts with that.')"
ctl click "$(cr_button Background)"
expect_tree "[data-id\$='.notice']" "$(cr_says 'no open Issue has the label')"
expect_tree "$cr_card" '.ok and .count > 0'
[[ ! -e $cr_record ]] || die "a start with nothing to work on left a run record: $(<"$cr_record")"
ctl key Escape
expect_tree "$cr_card" '.ok and .count == 0'
ctl key Z

# P2 leaves the P3 Issue below the floor, which the preview says; it starts nothing.
ctl click "[data-id='layer.crunch.priority.control'] > :nth-child(3)"
expect_tree "$cr_chosen" "$(cr_says P2)"
ctl click "$(cr_button Preview)"
expect_tree "$(cr_at list)" "$(cr_says 'Would be worked (1)')"
expect_tree "$(cr_at list)" "$(cr_says "$cr_short")"
expect_tree "$(cr_at below)" "$(cr_says '1 Issue below P2 left out.')"
# The card scrolls to the preview, which the options would otherwise keep below the visible part.
cr_preview_shown() { # between the card's head and its buttons, from the list to the line below it
  local card list list_h below below_h foot
  card=$(rect "$cr_card") && list=$(rect "$(cr_at list)") && below=$(rect "$(cr_at below)") && foot=$(rect "$(cr_button Preview)") || return 1
  cr_seen="card $card, list $list, below $below, buttons $foot"
  read -r _ card _ <<<"$card"
  read -r _ list _ list_h <<<"$list"
  read -r _ below _ below_h <<<"$below"
  read -r _ foot _ <<<"$foot"
  ((list > card && list_h > 0 && list + list_h <= below && below + below_h <= foot))
}
for _ in {1..40}; do
  cr_preview_shown && break
  sleep 0.1
done
cr_preview_shown || die "the preview is not in the visible part of the card: ${cr_seen:-not drawn}"
[[ ! -e $cr_record ]] || die "the preview wrote a run record: $(<"$cr_record")"

# Starting closes the card; Shift+Z then shows the run.
ctl click "$(cr_button Background)"
expect_tree "$cr_card" '.ok and .count == 0'
expect_tree "[data-id\$='.notice']" "$(cr_says 'Started Crunch on smokecr.')"
ctl key Z
expect_tree "$(cr_at state)" "$(cr_says 'Running.')"
expect_tree "$(cr_at flags0)" "$(cr_says 'priority P2 or more urgent')"
expect_tree "$(cr_at nothing)" "$(cr_says 'the lead is preparing')"
cr_runs 1 || die "no run was recorded"
jq -e '.agents | length == 1 and .[0].background == true' "$cr_state/tern-kata/agents.json" >/dev/null
cr_run_uid=$(jq -r '.runs[0].issue_uid' "$cr_record")

ctl click "$(cr_button Pause)"
expect_tree "$(cr_at state)" "$(cr_says 'Paused: you paused it.')"
# Continuing closes the card as starting does.
ctl click "$(cr_button Continue)"
expect_tree "[data-id\$='.notice']" "$(cr_says 'Continued the Crunch run on smokecr.')"
ctl key Z
expect_tree "$(cr_at state)" "$(cr_says 'Running.')"

# With no Issue being worked a stop asks nothing and the run ends at once; the card holds the options again.
ctl click "$(cr_button Stop)"
expect_tree "$(cr_at priority)" "$(cr_says 'Lowest priority')"
expect_tree "[data-id\$='.notice']" "$(cr_says 'it has ended')"
cr_runs 0 || die "the run's record is left: $(<"$cr_record")"
[[ $(kata --workspace "$cr_repo" show "$cr_run_uid" --json | jq -r '.issue.status') == closed ]]
[[ $(kata --workspace "$cr_repo" show "$cr_uid" --json | jq -r '.issue.owner // ""') == "" ]]

ctl key Escape
expect_tree "$cr_card" '.ok and .count == 0'
quit_app
cr_stop
trap cleanup EXIT
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
