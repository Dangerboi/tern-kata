# O on a recurring Issue opens the Recurrence card as "Change recurrence"; saving changes the schedule and the Issue
# detail reads it. Stopping asks first and the detail then reads "stopped". Own Issue; it cleans up.
cs_dir="$tmp/workspace"
kata --workspace "$cs_dir" create "Smoke changing recurrence" --body "Recurs, then stops" --json >"$tmp/changing.json"
cs_uid=$(jq -r '.issue.uid' "$tmp/changing.json")
expect_tree "[data-id='main.columns.list.issues.$cs_uid']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.issues.$cs_uid']"
expect_tree "[data-id='main.columns.list.issues.$cs_uid']" '.ok and .nodes[0]["aria-selected"] == "true"'
ctl key O
expect_tree "[data-id='layer.recurrence.frequency']" '.ok and .count == 1'
ctl click "[data-id='layer.recurrence.foot.save']"
expect_tree "[data-id='layer.recurrence']" '.ok and .count == 0'
expect_tree "[data-id='main.columns.list.issues.$cs_uid']" '.ok and .count == 1 and (.nodes[0].text | contains("↻"))'

# Change to every 2 weeks.
ctl key O
expect_tree "[data-id='layer.recurrence']" '.ok and .count == 1 and (.nodes[0].text | contains("Change recurrence"))'
ctl key Tab
ctl key Backspace
ctl type '"2"'
ctl click "[data-id='layer.recurrence.foot.save']"
expect_tree "[data-id='layer.recurrence']" '.ok and .count == 0'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Every 2 weeks on")))'

# Stop: a y/n question first, y stops.
ctl key O
expect_tree "[data-id='layer.recurrence']" '.ok and .count == 1'
ctl key Ctrl+x
expect_tree "[data-id='layer.recurrence.foot.question']" '.ok and .count == 1'
ctl key y
expect_tree "[data-id='layer.recurrence']" '.ok and .count == 0'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("stopped")))'

kata --workspace "$cs_dir" list --status all --json >"$tmp/changing-list.json"
for uid in $(jq -r '.issues[] | select(.title == "Smoke changing recurrence") | .uid' "$tmp/changing-list.json"); do
  short=$(jq -r --arg uid "$uid" '.issues[] | select(.uid == $uid) | .short_id' "$tmp/changing-list.json")
  kata --workspace "$cs_dir" delete "$uid" --force --confirm "DELETE smoke#$short" --json >/dev/null
done
