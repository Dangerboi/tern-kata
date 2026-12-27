#!/usr/bin/env bash
# Opening the Pane and what opens in it: the palette, F9 and tab toggles, links, Issue actions, where agent tabs land, Panes
# started by hand and Attachments.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/plugin-window.sh"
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
pass_time 1 # proves a bound: no toast within 1 s of the quit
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
mkdir -p "$tmp/free"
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
ctl key Escape
wait_for menu_gone
# The picker lists what the host half last read (a poll every 10 s) and sent at a pane's event, here a finished command: an Issue
# shows once it is ready and leaves the list once it is closed.
picker_reads() { # picker_reads <has|lacks> <title>
  local found=lacks tree
  run_in_shell true
  open_issue_actions
  tree=$(ctl tree)
  ctl key Escape
  [[ $tree == *'Plugin first Issue'* ]] || return 1 # still reading the folder
  if [[ $tree == *"$2"* ]]; then found=has; fi
  [[ $found == "$1" ]]
}
kata --workspace "$tmp/workspace" create 'Plugin third Issue' --body 'Plugin third body' --json >"$tmp/third.json"
third=$(jq -r '.issue.short_id' "$tmp/third.json")
wait_for -i 1 picker_reads has 'Plugin third Issue' || die "the Issue picker lacks a new ready Issue"
kata --workspace "$tmp/workspace" close "$third" --done --message 'Closed by the plugin smoke so the Issue picker has one to leave out.' --evidence 'external:smoke' >/dev/null
wait_for -i 1 picker_reads lacks 'Plugin third Issue' || die "the Issue picker lists a closed Issue"
# Dismissing the picker opens nothing.
open_issue_actions
ctl key Escape
menu_gone || die "dismissing the Issue picker opened a menu"
expect_panes 1
ask_issue_actions 'Plugin first Issue'
wait_for menu_open
wait_for menu_is_for "smoke#$first"
[[ $(menu_rows) == 'Open in Kata Pane|Comment…|Claim|Close as done…|Copy ref|Copy link' ]] || die "menu rows: $(menu_rows)"
ctl key Escape
wait_for menu_gone
# A typed reference reaches any Issue, the claimed menu Issue included (kata's ready list keeps a claimed Issue, so the picker lists it).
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
rm -f "$tmp/failure-reason" # of a try that was retried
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
# kata Pane that shows the Issue, and the shell gets nothing. Tern's shell integration resets the title at the prompt, so the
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
pass_time 30 # proves a bound: the Pane stays unmade for kata for the pump's whole wait, so it is not shortened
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
check_run_log
printf '%s passed: %s\n' "$part" "consecutive palette/key splits without reload, F9 opening a tab in the focused Pane's directory by the palette toggle, real link open/focus/select, links reuse only the current tab's kata Pane, shell-syntax Project link, the Issue actions menu and picker, quick quit without toast, the go-to-waiting command toasting with no agent waiting and moving nothing, links into Panes started by full path, backslash path and title alone, a longer name not matched, an agent tab opened right of the Pane's tab and no other tab moved, and Attachments floating by default and in the side panel by choice"
