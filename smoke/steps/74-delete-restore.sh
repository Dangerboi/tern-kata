# X on the selected Issue opens the Delete card: it refuses until the qualified id is typed, then deletes the Issue with kata's
# confirmation and a reason; u right after restores it; deleting it again and choosing "Restore a deleted Issue" in the Menu
# brings it back by project#id. Own Issue and Project; it leaves the Issue restored and then deletes it.
dl_dir="$tmp/workspace"
kata --workspace "$dl_dir" create "Smoke delete Issue" --json >"$tmp/delete-issue.json"
dl_uid=$(jq -r '.issue.uid' "$tmp/delete-issue.json")
dl_short=$(jq -r '.issue.short_id' "$tmp/delete-issue.json")
dl_ref="smoke#$dl_short"
dl_row="[data-id='main.columns.list.issues.$dl_uid']"
dl_notice="[data-id='main.notice']"
expect_tree "$dl_row" '.ok and .count == 1'
ctl click "$dl_row"
expect_tree "$dl_row" '.ok and .nodes[0]["aria-selected"] == "true"'

# The card names the Issue and says it can be restored. A wrong id is refused and nothing is deleted.
ctl key X
expect_tree "[data-id='layer.delete.issue']" ".ok and .count == 1 and (.nodes[0].text == \"Smoke delete Issue\")"
expect_tree "[data-id='layer.delete.note']" '.ok and .count == 1 and (.nodes[0].text | startswith("Restore it with"))'
ctl type '"smoke#wrong"'
ctl key enter
expect_tree "[data-id='layer.delete.foot.error']" ".ok and .count == 1 and (.nodes[0].text | startswith(\"Cannot delete \") and endswith(\"type its id to confirm.\"))"
kata --workspace "$dl_dir" show "$dl_uid" --json | jq -e '.issue.deleted_at == null' >/dev/null
expect_tree "$dl_row" '.ok and .count == 1'

# The exact id, and a reason in the second field, delete it.
for _ in {1..11}; do ctl key Backspace; done
ctl type "\"$dl_ref\""
ctl key tab
ctl type '"smoke duplicate"'
ctl key enter
expect_tree "[data-id='layer.delete']" '.ok and .count == 0'
# The delete is a toast with an Undo button, not a Notice line: the toast node has no data-id, so it is found by class,
# and its text is the message followed by the button label.
expect_tree ".toast" ".ok and .count == 1 and (.nodes[0].text | test(\"^Deleted (smoke)?#$dl_short\\\\.\") and contains(\"Undo\"))"
expect_tree "$dl_notice" '.ok and .count == 0'
expect_tree "$dl_row" '.ok and .count == 0'
if kata --workspace "$dl_dir" show "$dl_uid" --json >/dev/null 2>&1; then
  echo "the Issue is still shown after the delete" >&2
  exit 1
fi

# u right after restores it.
ctl key u
expect_tree "$dl_notice" ".ok and .count == 1 and (.nodes[0].text | startswith(\"Undid the delete on \"))"
expect_tree "$dl_row" '.ok and .count == 1'
kata --workspace "$dl_dir" show "$dl_uid" --json | jq -e '.issue.deleted_at == null' >/dev/null

# Delete it again, then restore it from the Menu by project#id.
ctl click "$dl_row"
ctl key X
ctl type "\"$dl_ref\""
ctl key tab
ctl type '"smoke second delete"'
ctl key enter
expect_tree "[data-id='layer.delete']" '.ok and .count == 0'
expect_tree "$dl_row" '.ok and .count == 0'

ctl key escape
expect_tree "[data-id='layer.collections']" '.ok and .count == 1'
ctl click "[data-id='layer.collections.list.restore']"
expect_tree "[data-id='layer.fields']" '.ok and .count == 1'
ctl type "\"$dl_ref\""
ctl key enter
expect_tree "[data-id='layer.fields.found']" '.ok and .count == 1 and (.nodes[0].text | contains("Smoke delete Issue"))'
expect_tree "[data-id='layer.fields.found-state']" '.ok and .count == 1 and (.nodes[0].text | contains("is deleted"))'
# kata v0.24 reads a deleted Issue's history (who and when, the reason from the comment); v0.25 records the reason itself.
dl_kata=$(kata version 2>/dev/null | sed -n 's/^kata v\{0,1\}\([0-9][0-9.]*\).*/\1/p' | head -n1)
if [[ -n $dl_kata && $(printf '%s\n%s\n' "$dl_kata" 0.24.0 | sort -V | sed -n 1p) == 0.24.0 ]]; then
  expect_tree "[data-id='layer.fields.found-who']" '.ok and .count == 1 and (.nodes[0].text | startswith("Deleted by "))'
  expect_tree "[data-id='layer.fields.found-reason']" '.ok and .count == 1 and (.nodes[0].text == "Why: smoke second delete")'
fi
ctl key enter
expect_tree "[data-id='layer.fields']" '.ok and .count == 0'
expect_tree "$dl_notice" ".ok and .count == 1 and (.nodes[0].text == \"Restored #$dl_short.\")"
expect_tree "$dl_row" '.ok and .count == 1'
kata --workspace "$dl_dir" show "$dl_uid" --json | jq -e '.issue.deleted_at == null' >/dev/null

kata --workspace "$dl_dir" delete "$dl_ref" --force --confirm "DELETE $dl_ref" --json >/dev/null
expect_tree "$dl_row" '.ok and .count == 0'
