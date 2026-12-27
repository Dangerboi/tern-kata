# p sets the selected Issue's parent by id, as in kata's TUI. Own Project and Issues; it cleans up.
sp_dir="$tmp/set-parent-workspace"
mkdir -p "$sp_dir"
kata --workspace "$sp_dir" init --project set-parent --json >/dev/null
kata --workspace "$sp_dir" create "Set parent epic" --json >"$tmp/sp-epic.json"
kata --workspace "$sp_dir" create "Set parent task" --json >"$tmp/sp-task.json"
sp_epic=$(jq -r '.issue.uid' "$tmp/sp-epic.json")
sp_task=$(jq -r '.issue.uid' "$tmp/sp-task.json")

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$sp_dir" "$KATA_HOME" "$tmp" >"$tmp/sp-launch.ctl"
ctl --file "$tmp/sp-launch.ctl"
expect_tree "[data-id\$='.$sp_task']" '.ok and .count == 1'
ctl click "[data-id\$='.$sp_task']"
ctl key p
expect_tree "[data-id='layer.fields']" '.ok and .count == 1'
ctl type "\"#$(jq -r '.issue.short_id' "$tmp/sp-epic.json")\""
ctl key enter
expect_tree "[data-id='layer.fields']" '.ok and .count == 0'
# The task now sits under the epic: hidden while the epic is folded, indented under it once unfolded.
expect_tree "[data-id='main.columns.list.issues.$sp_task']" '.ok and .count == 0'
ctl click "[data-id='main.columns.list.issues.$sp_epic']"
ctl key Right
expect_tree "[data-id='main.columns.list.issues.$sp_task']" '.ok and .count == 1'
# The tree text drops leading spaces, so the indent is not asserted; the epic's open fold mark is.
expect_tree "[data-id='main.columns.list.issues.$sp_epic']" '.ok and .count == 1 and (.nodes[0].text | startswith("▾"))'

quit_app
kata projects remove set-parent --force --json >/dev/null
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
