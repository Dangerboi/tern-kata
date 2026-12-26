#!/usr/bin/env bash
# The worker widget and its card, then the widget and links on a remote host's Pane.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/plugin-window.sh"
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
# A bound: the host half writes the worker into tern.kv before it sends it, so 4 s after the next event a widget that is on would show.
wait_for grep -q '"executor": "plugin-smoke"' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
push_state
pass_time 4
mount_gone || die "the worker mount showed before it was turned on"
printf 'palette "Toggle worker widget"\nkey Enter\n' >"$tmp/toggle-worker.ctl"
ctl --file "$tmp/toggle-worker.ctl"
expect_toast "The worker widget shows in the widget bar"
mount_idle_now() { push_state; mount_reads idle; }
wait_for -i 4 mount_idle_now
wait_for grep -q '"mounts.worker": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the worker widget toggle is not kept in tern.kv"
# A click opens the card above the widget: no held run, the worker's executor and its slots in the footer. A press outside closes
# it, and so does Escape while focus is in the card (a click in headless Tern does not move focus into a button, so the card is
# opened through the accessibility action, which keeps focus in the widget as a real click does).
ctl click .wk
wait_for card_open
[[ $(card_rows) == 0 ]]
[[ $(card_text .wk-foot-name) == plugin-smoke ]] || die "card footer names: $(card_text .wk-foot-name)"
[[ $(card_text .wk-foot-activity) == 'idle · 0 of '*' slots' ]] || die "card footer activity: $(card_text .wk-foot-activity)"
[[ $(ctl tree "$worker_mount .wk-spend.on" | jq '.count') == 0 ]] || die "a worker with no spend limit shows the Spend limits section"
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
jq -n --arg at "$held_at" '{Executor: "plugin-smoke", PID: 4242, Projects: [{Name: "smoke", Capacity: 3, InUse: 1, Spent: [{UID: "01H5MK0000000000000000J001", Name: "review", Windows: [
  {Condition: "spend_per_day", Per: "day", Limit: 2.5, Spent: 1.2, Unreported: 0},
  {Condition: "spend_per_week", Per: "week", Limit: 10, Spent: 10.5, Unreported: 2}]},
  (range(12) | {UID: "01H5MK0000000000000000K\(.)", Name: "limited \(.)", Windows: [{Condition: "spend_per_day", Per: "day", Limit: 1, Spent: 0, Unreported: 0}]})]}], Runs: [
  {UID: "01H5MK0000000000000000R001", Job: "review", Issue: "smoke#a1b2", IssueTitle: "Review open pull requests", Held: true, HoldLine: "agent_quota: out of tokens for this billing period; resume it once the quota resets at midnight, or switch the job to another agent", Resumable: true, Abandonable: false, EndedAt: $at},
  {UID: "01H5MK0000000000000000R002", Job: "triage", Issue: "smoke#c3d4", IssueTitle: "Triage incoming reports", Held: true, HoldLine: "interrupted", Resumable: false, Abandonable: true, EndedAt: $at},
  {UID: "01H5MK0000000000000000R003", Job: "digest", Issue: "smoke#e5f6", IssueTitle: "Send the weekly digest", Held: true, HoldLine: "launch_unproven", Resumable: false, Abandonable: false, EndedAt: $at},
  {UID: "01H5MK0000000000000000R004", Job: "nightly", Issue: "smoke#0a0b", IssueTitle: "Nightly sweep", Held: false, EndedAt: "0001-01-01T00:00:00Z"}]}' >"$worker_status_canned.new"
mv "$worker_status_canned.new" "$worker_status_canned"
# Runs newly held at a push are announced; headless Tern counts as in front, so the notice is a warning toast, not a notification.
# The toast leaves after a few seconds, so it is looked for right after each folder change, not after the widget's slower wait.
held_announced() { push_state; tree_has "$1"; }
wait_for -t 60 -i 1 held_announced "3 runs are held"
mount_held_now() { push_state; mount_reads "3 held"; }
wait_for -i 4 mount_held_now
ctl a11y focus .wk
ctl a11y click .wk
wait_for card_open
[[ $(card_rows) == 3 ]] || die "held rows: $(card_rows)"
[[ $(card_text .wk-chip) == 'smoke#a1b2|smoke#c3d4|smoke#e5f6' ]] || die "chips: $(card_text .wk-chip)"
[[ $(card_text .wk-title) == 'Review open pull requests|Triage incoming reports|Send the weekly digest' ]] || die "titles: $(card_text .wk-title)"
[[ $(card_text .wk-byt) == 'review · 2h|triage · 2h|digest · 2h' ]] || die "bylines: $(card_text .wk-byt)"
[[ $(card_text .wk-why) == 'Quota reached: out of tokens for this billing period; resume it once the quota resets at midnight, or switch the job to another agent|Interrupted|Launch not confirmed' ]] || die "reasons: $(card_text .wk-why)"
[[ $(card_text .wk-more) == 'and 1 more job with a spend limit' ]] || die "more: $(card_text .wk-more)"
[[ $(card_text .wk-foot-activity) == '1 running · 1 of 3 slots' ]] || die "footer: $(card_text .wk-foot-activity)"
# A job with a spend limit has a meter for each window under its name, the reached one full, in words and in the warning tone. The
# card holds the first 12 jobs and counts the thirteenth.
[[ $(card_text .wk-job-name) == 'review|limited 0|'*'|limited 10' ]] || die "spend jobs: $(card_text .wk-job-name)"
[[ $(card_text .wk-spent) == '$1.20 of $2.50 today|$10.50 of $10.00 this week · limit reached · partial: 2 runs reported no cost and count as $0|$0.00 of $1.00 today|'* ]] || die "spend lines: $(card_text .wk-spent)"
[[ $(ctl tree "$worker_mount .wk-meter" | jq '.count') == 13 && $(ctl tree "$worker_mount .wk-window[data-tone='warning'] .wk-meter[data-fill='20']" | jq '.count') == 1 ]] || die "the spend meters are not as the limits say"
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
wait_for -i 1 held_announced "2 runs are held"
mount_two_held() { push_state; mount_reads "2 held"; }
wait_for -i 4 mount_two_held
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
wait_for kv_lacks '"mounts.worker": true' # the toggle's own write, which would undo this edit of the file
jq 'del(.["mounts.worker.migrated"])' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" >"$tmp/kv.json"
mv "$tmp/kv.json" "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json"
ctl plugins fixtures
# The widget leaves the bar once the window has had a push from the host half: the folder change that makes it send.
bar_migrated() { push_state; [[ $(ctl state | jq -c '.widgets.ids') == '["clock","tern-kata/waiting"]' ]]; }
wait_for -i 4 bar_migrated
wait_for -i 4 mount_idle_now
wait_for grep -q '"mounts.worker": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the migration did not turn the worker widget on"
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
# push_state moved the shell between two folders, and the remote section below opens Panes in the focused Pane's folder: put it back in
# the bound workspace whichever folder the last push left it in.
run_in_shell "cd $tmp/workspace"
wait_for focused_cwd_is "$tmp/workspace"
: >"$XDG_CONFIG_HOME/tern-kata/worker.manual"
"$tmp/app/tern-kata" worker stop >/dev/null
wait_for worker_down
# A remote host's Pane ids carry its host tag above bit 44, which Tern 0.9.4 dropped for plugins, so they could not split
# or find such a Pane. A link there opens a kata split and selects its Issue; a second link reuses that Pane.
remote_loopback loop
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
  poll_sleep 0.5
done
# An idle remote host fills on focus: no shell changes folder, finishes a command or sets a title here, and the window asks the host
# for its state when its Pane takes focus, at most once every 5 s. A try the host half did not answer in time is followed by the
# focus of a later one.
idle_remote_filled() { mount_reads idle && return; ctl tab 1; ctl tab 2; return 1; }
wait_for -t 30 -i 6 idle_remote_filled
ctl tab 1
wait_for -i 4 mount_idle_now
# push_state left this tab's shell in whichever of its two folders the count of tries ends on: put it back in the bound workspace.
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
# Nothing registers a host widget any more (the worker widget is a window mount): Tern reports no failure for the plugin, and the
# plugin's registrations and commands raised nothing.
[[ $(tern plugin list --json | jq '[.problems[] | select(tostring | contains("tern-kata"))] | length') == 0 ]]
! grep -qE 'could not register (the worker )?widget|hook="command add-widgets"' "$tmp/tern.log" || die "tern-kata widget registration failed"
check_run_log
printf '%s passed: %s\n' "$part" "the worker widget card settling held runs and opening the Jobs Page through the kata Pane (keyboard included), the old widget id leaving the bar once, a remote host's Pane not drawing another host's state, links on a remote host's Pane, and F9 opening a tab on a remote host by the palette toggle"
