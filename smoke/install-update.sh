#!/usr/bin/env bash
# A tern-kata that fails to start, and Install and Update tern-kata.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/smoke/plugin-window.sh"
# A tern-kata that fails after its Pane drew its screen still closes the Pane, with no install toast. The stub runs the real
# tern-kata, which draws, and kills it and fails once `stub-fail` exists. The step waits until kata's screen shows (the workspace's
# name, asserted by `ctl plugins expect`) and the plugin's watch has had a look at it, then makes the stub fail, so a slow start
# cannot read as a failed one. By then kata has drawn, which keeps the close silent. Tern 0.9.57's `ctl focus` returns only when
# the stub has exited, hence it comes last.
cat >"$tmp/pane-bin/tern-kata" <<STUB
#!/bin/sh
exec 3<&0
env KATA_HOME=$KATA_HOME $tmp/app/tern-kata <&3 &
child=\$!
while [ ! -e "$tmp/stub-fail" ]; do sleep 0.2; done
kill -9 \$child
exit 1
STUB
ctl plugins run plugin.tern-kata.open
ctl plugins expect smoke
# The plugin learns that the Pane drew at one of its looks, which are timers, every 100 ms at first and every second once the
# Pane is 2 s old: a second and a half of its clock brings one. Nothing shows that it has looked, so no wait is possible; this
# is not a bound.
poll_sleep 0.1 1500
seen=0
failing_pane_closed() {
  panes=$(ctl state | jq -r '[.tabs[].panes] | add')
  if [[ $panes == 2 && $seen == 0 ]]; then
    seen=1
    touch "$tmp/stub-fail"
    ctl focus left
  fi
  [[ $seen == 1 && $panes == 1 ]]
}
wait_for failing_pane_closed || die "failing tern-kata Pane did not close (seen=$seen panes=$panes)"
expect_no_kata_toast
# A launch of tern-kata that fails before it draws closes its Pane and toasts by exit status: 2 (Go panic) and 3
# (the binary's own error) are a failed start; 1 can be either (PowerShell's not-found, and Windows reports every failing
# launch as 1); anything else, such as 127, is "not installed".
no_kata_toast() { motion_ends; ! tree_has "$failed_start_toast" && ! tree_has "$not_installed_toast" && ! tree_has "$didnt_start_toast"; }
expect_launch_toast() { # $1 the one startup-failure toast that must show, the rest text it must also carry
  wait_for no_kata_toast
  ctl plugins run plugin.tern-kata.open
  ctl focus left
  expect_toast "$1"
  for hint in "${@:2}"; do tree_has "$hint"; done
  for toast in "$failed_start_toast" "$not_installed_toast" "$didnt_start_toast"; do
    [[ $toast == "$1" ]] || toast_absent "$toast" # beside the one that shows
  done
  expect_panes 1
}
# The fallback: a tern-kata with TSP off hands its Pane to `kata tui`, titling it "kata tui" first. kata failing later is kata's
# quit, not a failed start: the Pane closes with no toast. The stand-in kata runs until released, which is once the focused
# Pane has that title. Only tern-kata's title write gives it (without the write the Pane keeps the name "tern-kata", whatever it
# runs; the tab's title follows the focused Pane), so Tern has read the write before kata fails.
printf '#!/bin/sh\ntouch %q\nwhile [ ! -e %q ]; do sleep 0.05; done\nexit 1\n' "$tmp/fallback-started" "$tmp/fallback-release" >"$tmp/pane-bin/kata"
chmod +x "$tmp/pane-bin/kata"
printf '#!/bin/sh\nexec env TERN_TSP=0 KATA_HOME=%q %q "$@"\n' "$KATA_HOME" "$tmp/app/tern-kata" >"$tmp/pane-bin/tern-kata"
wait_for no_kata_toast
ctl plugins run plugin.tern-kata.open
wait_for test -e "$tmp/fallback-started"
fallback_titled() { ctl state | jq -e '.focused.label == "kata tui"' >/dev/null; }
wait_for fallback_titled
touch "$tmp/fallback-release"
fallback_closed() { (( $(ctl state | jq '[.tabs[].panes] | add') == 1 )); }
wait_for fallback_closed
expect_no_kata_toast
rm "$tmp/pane-bin/kata"
printf '#!/bin/sh\nexit 3\n' >"$tmp/pane-bin/tern-kata"
expect_launch_toast "$failed_start_toast" "$update_hint"
printf '#!/bin/sh\nexit 1\n' >"$tmp/pane-bin/tern-kata"
expect_launch_toast "$didnt_start_toast" 'Install tern-kata' "$update_hint"
# The real binary failing before it connects exits 2, which reads as a failed start.
printf '#!/bin/sh\necho start\nexec %q --issue\n' "$tmp/app/tern-kata" >"$tmp/pane-bin/tern-kata"
expect_launch_toast "$failed_start_toast" "$update_hint"
rm "$tmp/pane-bin/tern-kata"
expect_launch_toast "$not_installed_toast" "$install_hint"
# The install command asks first: choosing a row of the picker opens a Pane running the install one-liner. A curl
# stand-in refuses the download: the real script would put the latest release over the user's own tern-kata, in their real HOME.
printf '#!/bin/sh\necho "$@" >>%q\necho "curl: smoke stand-in refuses" >&2\nexit 1\n' "$tmp/install-step.log" >"$tmp/bin/curl"
chmod +x "$tmp/bin/curl"
printf 'palette "Install tern-kata"\nkey Enter\n' >"$tmp/install.ctl"
ctl --file "$tmp/install.ctl"
ctl ready
tree_has 'Windows (PowerShell)'
tree_has 'Linux or macOS'
ctl key Enter
# The Pane may open only after this key returns: wait for it.
expect_panes 2
# The Pane waits for Enter after the script, then closes.
ctl expect Press
grep -q 'install\.sh' "$tmp/install-step.log" || die "the install Pane did not go through the curl stand-in"
ctl key Enter
expect_panes 1
# The stand-in ends only on an empty line (Enter): the plugin sends a link's Issue to a kata Pane it opened as a non-empty line.
# Update tern-kata on a local session host runs `tern-kata update --pause` in a Pane and no plugin-only step: the binary
# brings the plugin along itself.
# A blocking read that also ends on EOF.
printf '#!/bin/bash\necho "$@" >%q\nprintf "Press Enter to close "\nwhile IFS= read -r line && [[ -n $line ]]; do :; done\n' "$tmp/update-args.txt" >"$tmp/pane-bin/tern-kata"
chmod +x "$tmp/pane-bin/tern-kata"
# A curl stand-in on the PATH records any plugin-only step (`sh -c "curl … | sh"`), which a local session host never runs.
printf '#!/bin/sh\necho "$@" >>%q\necho "curl: smoke stand-in refuses" >&2\nexit 1\n' "$tmp/plugin-step.log" >"$tmp/bin/curl"
chmod +x "$tmp/bin/curl"
printf 'palette "Update tern-kata"\nkey Enter\n' >"$tmp/update.ctl"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
[[ $(cat "$tmp/update-args.txt") == "update --pause" ]]
settle "$tmp/update-state.json" '.tabs[0].panes == 2'
ctl expect Press
# The local update finishes first, so the checks below exercise the watcher with a local session host.
ctl key Enter
expect_panes 1
# The watcher polls once a second: 5 s let it act on the closed Pane.
pass_time 5 # proves a bound: the watcher (once a second) must not run a plugin step within 5 s of the closed Pane
[[ ! -e "$tmp/plugin-step.log" ]]
# Only a plugin step leaves the pending key that an "Updated" toast reports, so no key means no such toast.
! grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending set by a local update"
# A plugin reload while a second update Pane is open (a local update brings the plugin along) must not turn that Pane into a
# kata Pane: a link opens a new kata Pane instead of focusing the update Pane.
rm -f "$tmp/update-args.txt"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
ctl expect Press
# The plugin is linked, and a linked window plugin is left as it is: for the remote plugin step below it must look installed,
# so `tern plugin dir` names the fixtures folder it loads from. The reload below makes the plugin ask again.
real_tern=$(readlink "$tmp/bin/tern")
printf '#!/bin/sh\n[ "$1 $2" = "plugin dir" ] && { echo asked >>%q; echo %q; exit 0; }\nexec %q "$@"\n' "$tmp/plugin-dir-asks" "$fixtures_dir" "$real_tern" >"$tmp/stub-tern"
chmod +x "$tmp/stub-tern"
mv -f "$tmp/stub-tern" "$tmp/bin/tern"
load_plugins
ctl focus left
click_issue_link "kata://smoke/$first"
wait_for panes_are 3
# The new kata Pane is the stand-in too: Enter ends it, leaving the update Pane to the right.
ctl key Enter
expect_panes 2
ctl focus right
ctl key Enter
expect_panes 1
# On a remote session host the update also runs the plugin step on this machine; the curl stand-in makes it fail, which toasts
# the script's last stderr line and leaves no pending key behind.
rm -f "$tmp/plugin-step.log" "$tmp/update-args.txt"
remote_loopback loop
ctl ready
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
[[ $(cat "$tmp/update-args.txt") == "update --pause" ]]
ctl expect Press
ctl key Enter
expect_toast 'Cannot update the tern-kata plugin'
expect_toast 'curl: smoke stand-in refuses'
[[ -s "$tmp/plugin-step.log" ]]
wait_for kv_lacks 'update.pending' || die "update.pending left behind"
wait_for second_tab_has_one_pane
# A plugin reload while the plugin step still runs delivers the step's end to the reloaded window VM as a
# process_exit event: the toast then comes from the marker match, not from the old VM's callback. The curl stand-in records
# that it started and answers once `step-release` exists, which is written when the plugin has reloaded: each load of the
# window half asks `tern plugin dir` once, which the stand-in tern logs.
plugin_dir_asks() { wc -l <"$tmp/plugin-dir-asks"; }
asked_since() { (( $(plugin_dir_asks) > $1 )); }
reload_during_step() {
  local asks
  rm -f "$tmp/step-started" "$tmp/step-release" "$tmp/update-args.txt"
  printf '#!/bin/sh\n: >%q\nwhile [ ! -e %q ]; do sleep 0.05; done\n%s\n' "$tmp/step-started" "$tmp/step-release" "$1" >"$tmp/bin/curl"
  chmod +x "$tmp/bin/curl"
  ctl --file "$tmp/update.ctl"
  wait_for test -s "$tmp/update-args.txt"
  [[ $(cat "$tmp/update-args.txt") == "update --pause" ]]
  ctl expect Press
  ctl key Enter
  wait_for test -e "$tmp/step-started"
  wait_for grep -q 'update.pending' "$TERN_CONFIG_DIR/plugin-data/tern-kata/kv.json" || die "update.pending not set while the step runs"
  asks=$(plugin_dir_asks)
  load_plugins
  wait_for asked_since "$asks"
  # The stand-in has not answered yet, so only the reloaded VM can see the step end. The caller looks for its toast first, which
  # leaves after a few seconds, and then for the pending key to be gone.
  : >"$tmp/step-release"
}
wait_for no_toast_up
reload_during_step 'echo "exit 0"'
expect_toast 'Updated the tern-kata plugin to v9.9.9.'
wait_for kv_lacks 'update.pending' || die "update.pending left behind after a reloaded success"
wait_for second_tab_has_one_pane
reload_during_step 'echo "curl: smoke stand-in refuses after a reload" >&2; exit 1'
expect_toast 'curl: smoke stand-in refuses after a reload'
expect_toast 'Cannot update the tern-kata plugin'
wait_for kv_lacks 'update.pending' || die "update.pending left behind after a reloaded failure"
wait_for second_tab_has_one_pane
# The original refusing stand-in again, for the checks below.
printf '#!/bin/sh\necho "$@" >>%q\necho "curl: smoke stand-in refuses" >&2\nexit 1\n' "$tmp/plugin-step.log" >"$tmp/bin/curl"
chmod +x "$tmp/bin/curl"
# A window plugin already at the release's version is left alone: no plugin step, and the toast says it is up to date.
wait_for no_toast_up
own_version=$(plugin_version "$tmp/plugin/plugin.toml")
printf '%s\n' "$own_version" >"$tmp/dist/version.txt"
rm -f "$tmp/plugin-step.log" "$tmp/update-args.txt"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
ctl expect Press
ctl key Enter
expect_toast "The tern-kata plugin v$own_version is up to date."
[[ ! -e "$tmp/plugin-step.log" ]]
wait_for second_tab_has_one_pane
# A linked window plugin is left as it is, as the install script would: no plugin step, and the toast says so.
ln -sfn "$real_tern" "$tmp/bin/tern"
load_plugins
printf '9.9.9\n' >"$tmp/dist/version.txt"
rm -f "$tmp/plugin-step.log" "$tmp/update-args.txt"
ctl --file "$tmp/update.ctl"
wait_for test -s "$tmp/update-args.txt"
ctl expect Press
ctl key Enter
expect_toast 'The tern-kata plugin is linked, so it stays as it is.'
[[ ! -e "$tmp/plugin-step.log" ]]
wait_for second_tab_has_one_pane
check_run_log
printf '%s passed: %s\n' "$part" "startup-failure and not-installed toasts by exit status, Update tern-kata on a local session host running update --pause and no plugin step, the update Pane not a kata Pane after a plugin reload, a failed plugin step after Update tern-kata on a remote host toasting its last stderr line, no plugin step and an up-to-date toast when the window plugin is already at the release, no plugin step and a linked toast when the window plugin is linked, and a plugin step still running at a plugin reload ending as a process_exit in the reloaded window toasting its success with the pending key gone and its failure with the last stderr line"
