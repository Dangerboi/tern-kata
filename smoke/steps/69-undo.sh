# u undoes a close the Pane made and says so. Own Issue; it cleans up.
ud_dir="$tmp/workspace"
kata --workspace "$ud_dir" create "Smoke undo Issue" --json >"$tmp/undo-issue.json"
ud_uid=$(jq -r '.issue.uid' "$tmp/undo-issue.json")
ud_short=$(jq -r '.issue.short_id' "$tmp/undo-issue.json")
ud_notice="[data-id='main.notice']"
expect_tree "[data-id='main.columns.list.issues.$ud_uid']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.issues.$ud_uid']"
expect_tree "[data-id='main.columns.list.issues.$ud_uid']" '.ok and .nodes[0]["aria-selected"] == "true"'
ctl key enter

ctl key x
expect_tree "[data-id='layer.close.foot.quick']" '.ok and .count == 1'
ctl click "[data-id='layer.close.foot.quick']"
expect_tree "[data-id='layer.close']" '.ok and .count == 0'
kata --workspace "$ud_dir" show "$ud_uid" --json | jq -e '.issue.status == "closed"' >/dev/null

# u reopens it: kata is as it was before the change.
ctl key u
expect_tree "$ud_notice" '.ok and .count == 1 and (.nodes[0].text | startswith("Undid the close on "))'
kata --workspace "$ud_dir" show "$ud_uid" --json | jq -e '.issue.status == "open"' >/dev/null

kata --workspace "$ud_dir" delete "$ud_uid" --force --confirm "DELETE smoke#$ud_short" --json >/dev/null
expect_tree "[data-id='main.columns.list.issues.$ud_uid']" '.ok and .count == 0'
