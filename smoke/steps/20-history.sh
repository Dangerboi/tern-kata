# Events read as one card per event, the author and time in its head and one sentence in its body, never as JSON. The events all
# exist before the Pane starts, so no live refresh reflows the list under the click.
quit_app
kata --as dana --workspace "$tmp/workspace" create "Smoke history Issue" --body "History body" --json >"$tmp/history.json"
history_uid=$(jq -r '.issue.uid' "$tmp/history.json")
history_short=$(jq -r '.issue.short_id' "$tmp/history.json")
kata --as dana --workspace "$tmp/workspace" assign "$history_short" alice --json
kata --as dana --workspace "$tmp/workspace" edit "$history_short" --priority 1 --json
kata --as dana --workspace "$tmp/workspace" label add "$history_short" history --json
kata --as dana --workspace "$tmp/workspace" close "$history_short" --done --message "Finished the history fixture and verified it by hand" --commit abc1234def56 --json
kata --as dana --workspace "$tmp/workspace" reopen "$history_short" --json
ctl --file "$tmp/launch.ctl"
expect_tree "[data-id='main.columns.list.issues.$history_uid']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.issues.$history_uid']"
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" '.nodes[0].text | contains("Smoke history Issue") and (contains("loading") | not)'
ctl click "[data-id='main.columns.detail.viewport.content.activity.tabs.tab1']"
history_rows="[data-id^='main.columns.detail.viewport.content.activity.']"
history_text() { printf '[.nodes[] | .text? // empty] | join(" | ") | %s' "$1"; }
expect_tree "$history_rows" "$(history_text 'contains("assigned to alice") and contains("closed as done") and contains("reopened") and contains("set priority to P1") and contains("added label history") and contains("dana")')"
expect_tree "$history_rows" "$(history_text 'contains("Finished the history fixture") and contains("commit abc1234") and (contains("```") | not) and (contains("{\"") | not) and (contains("old_priority") | not)')"

quit_app
kata --workspace "$tmp/workspace" delete "$history_uid" --force --confirm "DELETE smoke#$history_short" --json
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke # a key typed before the Pane draws is dropped
