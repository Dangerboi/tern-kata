#!/usr/bin/env bash
# The Kata sidebar with its Waiting on you section, and Quick-create.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/plugin-window.sh"
# Headless `tern serve` starts its plugins only once the fixtures are in, after the first Pane has spawned, and fills the host's
# `tern.pane.list` at the next spawn. Until then the host half reads no Pane folder and the sidebar stays on "reading…". The
# plugins of a window attached to a daemon run in that daemon, which lists every Pane it spawns (read in Tern's source): one split,
# closed again, gives the headless window that state.
ctl split right
ctl ready
ctl close
expect_panes 1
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
wait_for test -e "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" # the host half's first state, which it writes itself
! grep -q '"mounts.sidebar"' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "a refused toggle was kept in tern.kv"
ctl tabs vertical
wait_for no_toast_up
kata --workspace "$tmp/workspace" create 'Plugin third Issue' --body 'Plugin third body' --json >"$tmp/third.json"
third=$(jq -r '.issue.short_id' "$tmp/third.json")
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar lists the ready Issues"
wait_for grep -q '"mounts.sidebar": true' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "the Kata sidebar toggle is not kept in tern.kv"
# The window learns what the host read from the next host event of a pane (a folder change), as after a plugin reload, so the first
# folder is a change. A folder bound to the odd Project: its name and its one ready Issue.
sb_at "$tmp/odd"
wait_for sb_reads .sb-name "$odd_project"
wait_for sb_reads .sb-count 1
# The bound workspace: the Project's name, its ready count and a row for each ready Issue.
sb_at "$tmp/workspace"
wait_for sb_reads .sb-name smoke
wait_for sb_reads .sb-count 3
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
wait_for sb_reads .sb-count 2
if sb_has_title 'Plugin third Issue'; then die "a closed Issue stayed in the sidebar"; fi
# Turned off, the sidebar is gone and the choice with it; the tabs go back to the top.
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar is off."
wait_for sb_gone
wait_for kv_lacks '"mounts.sidebar": true' || die "the Kata sidebar toggle stayed in tern.kv"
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
wait_for kv_lacks '"mounts.sidebar": true' || die "the Kata sidebar toggle stayed in tern.kv after the Waiting on you check"
ctl tabs horizontal
wait_for focused_cwd_is "$tmp/workspace"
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
# A create sent again with the key it had makes no second Issue: the Pane toasts the first one's ref both times.
printf 'palette "Send the same create"\nkey Enter\n' >"$tmp/same-create.ctl"
wait_for no_toast_up
ctl --file "$tmp/same-create.ctl"
qc_again() { kata --workspace "$tmp/workspace" list --json | jq -r '.issues[] | select(.title == "Sent twice smoke Issue") | .short_id'; }
qc_again_made() { [[ -n $(qc_again) ]]; }
wait_for qc_again_made
qc_id=$(qc_again)
expect_toast "Created smoke#$qc_id"
wait_for no_toast_up
ctl --file "$tmp/same-create.ctl"
expect_toast "Created smoke#$qc_id"
[[ $(qc_again) == "$qc_id" ]] || die "the same key made another Issue: $(qc_again)"
qc_issues_before=$((qc_issues_before + 1))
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
# The Body starts from the selected text: a terminal's cells as a fenced block, a surface's text as a quote, sent as it is by
# Create. Only the focused pane's selection counts, a second opening with the same selection leaves the form as it is and says
# nothing, and the palette's Enter keeps the selection (a mouse press on its row clears a surface's).
qc_body() { ctl tree "$qc_mount .qc-field" | jq -r '.nodes[2].value'; }
qc_body_is() { [[ $(qc_body) == "$1" ]]; }
selected_word() {
  local x y
  run_in_shell "clear; printf 'qcsel%s\\n' word"
  ctl ready
  read -r x y < <(ctl tree '.tv-grid' | jq -r '.nodes[0].rect | "\(.[0] + 20) \(.[1] + 8)"')
  ctl dblclick "$x" "$y"
  wait_for word_is_selected
}
word_is_selected() { [[ $(ctl state | jq -r '.focused.selection') == qcselword ]]; }
qc_fence=$'```\nqcselword\n```'
wait_for no_toast_up
selected_word
ctl --file "$tmp/qc-open.ctl"
wait_for qc_open
wait_for qc_body_is "$qc_fence"
qc_field_focused 0 || die "a prefilled Body took the focus from the title"
ctl --file "$tmp/qc-open.ctl"
pass_time 1 # proves a bound: no toast within 1 s of the opening
expect_no_toast "The open form kept its text."
qc_body_is "$qc_fence" || die "the open form's Body changed: $(qc_body)"
[[ $(qc_count) == 1 ]] || die "a second opening with a selection made a second modal"
ctl type '"Selected smoke Issue"'
ctl key Enter
wait_for qc_gone
qc_selected_made() { [[ $(qc_issue_count) == $((qc_issues_before + 3)) ]]; }
wait_for qc_selected_made
qc_id=$(kata --workspace "$tmp/workspace" list --json | jq -r '.issues[] | select(.title == "Selected smoke Issue") | .short_id')
[[ $(kata --workspace "$tmp/workspace" show "$qc_id" --json | jq -r '.issue.body') == "$qc_fence" ]] || die "the sent Body is not the selection's"
expect_panes $((qc_panes + 1))
# The kata Pane is focused now: its heading is a surface's text.
read -r qc_x qc_y < <(ctl tree '.sf-text' | jq -r 'first(.nodes[] | select(.text | test("open · "))) | .rect | "\(.[0] + 32) \(.[1] + 9)"')
ctl dblclick "$qc_x" "$qc_y"
ctl --file "$tmp/qc-open.ctl"
wait_for qc_open
[[ $(qc_body) == '> '* ]] || die "a surface's selection is not quoted: $(qc_body)"
ctl key Escape
wait_for qc_gone
ctl key q
expect_panes "$qc_panes"
wait_for focused_cwd_is "$tmp/workspace"
# A selection left in another pane is not used: the new split is focused and has none.
selected_word
ctl split right
ctl ready
ctl --file "$tmp/qc-open.ctl"
wait_for qc_open
qc_body_is "" || die "another pane's selection filled the Body: $(qc_body)"
ctl key Escape
wait_for qc_gone
ctl close
expect_panes "$qc_panes"
# "New kata Issue…" on picked diff lines puts path:lines in the Body, for the Project of the repository the git block shows.
qc_repo="$tmp/diffrepo"
mkdir -p "$qc_repo"
git -C "$qc_repo" init -q
printf 'one\ntwo\nthree\nfour\n' >"$qc_repo/f.txt"
git -C "$qc_repo" add f.txt
git -C "$qc_repo" -c user.name=smoke -c user.email=smoke@example.invalid commit -qm seed
kata --workspace "$qc_repo" init --project smoke --json >/dev/null
printf 'one\nTWO\nTHREE\nfour\n' >"$qc_repo/f.txt"
sb_at "$qc_repo"
ctl git open "\"$qc_repo\""
ctl git wait
# Picks the first $1 changed rows and chooses the entry of their menu.
diff_form_asked() {
  local x y
  ctl git diff '"f.txt"'
  ctl git pick "$1"
  ctl git menu rows
  read -r x y < <(ctl tree '[role=menuitem]' | jq -r 'first(.nodes[] | select(.text == "New kata Issue…")) | .rect | "\(.[0] + 6) \(.[1] + 6)"')
  [[ -n ${x:-} ]] || die "no New kata Issue… entry in the menu of picked lines"
  ctl click "$x" "$y"
  wait_for qc_open
}
# The Project of the folder arrives within a host poll.
diff_form_shown() {
  diff_form_asked "$1"
  [[ $(qc_text .qc-project) == smoke ]] && return 0
  ctl key Escape
  wait_for qc_gone
  return 1
}
wait_for -i 1 diff_form_shown 4
# shellcheck disable=SC2016 # Markdown backticks, not a command
qc_body_is '`f.txt:2-3`' || die "Body of picked lines: $(qc_body)"
ctl key Escape
wait_for qc_gone
printf 'one\nfour\n' >"$qc_repo/f.txt"
ctl git wait
wait_for -i 1 diff_form_shown 2
# shellcheck disable=SC2016
qc_body_is '`f.txt:2-3` (removed lines)' || die "Body of picked removed lines: $(qc_body)"
ctl key Escape
wait_for qc_gone
ctl close
expect_panes "$qc_panes"
sb_at "$tmp/workspace"
# The host has not read a repository no terminal is in: the form asks for one there and does not take another pane's Project. A host
# poll that failed under load answers with another message, so the form is asked again until the host has read its folders.
cp -r "$qc_repo" "$tmp/unread-repo"
ctl git open "\"$tmp/unread-repo\""
ctl git wait
unread_form_shown() {
  diff_form_asked 2
  [[ $(qc_text .qc-msg) == "This repository's Project has not been read. Open a terminal in its top folder"* ]] && return 0
  ctl key Escape
  wait_for qc_gone
  return 1
}
wait_for -i 1 unread_form_shown || die "message for an unread repository: $(qc_text .qc-msg)"
ctl key Escape
wait_for qc_gone
ctl close
expect_panes "$qc_panes"
wait_for focused_cwd_is "$tmp/workspace"
(( $(qc_issue_count) == qc_issues_before + 3 )) || die "the selection checks made another Issue"
# The sidebar's plus opens the modal for the Project the sidebar shows, with an empty Body whatever is selected.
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
selected_word
wait_for qc_plus_opens
qc_body_is "" || die "the sidebar's plus took the selection: $(qc_body)"
# The command then has a selection the open form did not start from: the form stays as it is, and a toast says so.
wait_for no_toast_up
ctl --file "$tmp/qc-open.ctl"
expect_toast "The open form kept its text."
qc_body_is "" || die "the open form took the selection: $(qc_body)"
ctl key Escape
wait_for qc_gone
ctl --file "$tmp/toggle-sidebar.ctl"
expect_toast "The Kata sidebar is off."
wait_for sb_gone
ctl tabs horizontal
(( $(ctl state | jq '.tabs[0].panes') == qc_panes )) || die "the quick-create section left a Pane open"
focused_cwd_is "$tmp/workspace" || die "the quick-create section left the shell in $(ctl state | jq -r '.focused.cwd')"
expect_no_kata_toast
check_run_log
printf '%s passed: %s\n' "$part" "the Kata sidebar listing the ready Issues of the focused folder's Project, its Waiting on you section showing a waiting agent with its Issue ref, going to it on a click and dropping it when it stops waiting, and Quick-create from the palette, the shortcut, the sidebar, a selection and picked diff lines"
