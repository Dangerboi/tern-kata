# n creates an Issue from the list and N a child of the one shown; each opens in the detail.
ctl key n
expect_tree "[data-id='layer.create.title']" '.count == 1'
ctl type '"Smoke key-created parent"'
ctl key Tab
expect_tree "[data-id='layer.create.body']" '.nodes[0].class | contains("focused")'
ctl type '"Created body by keys"'
ctl key Ctrl+o
expect_tree "[data-id='layer.create']" '.count == 0'
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" '.nodes[0].text | contains("Smoke key-created parent")'
ctl key N
expect_tree "[data-id='layer.create.title']" '.count == 1'
ctl type '"Smoke key-created child"'
ctl key Ctrl+o
expect_tree "[data-id='layer.create']" '.count == 0'
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" '.nodes[0].text | contains("Smoke key-created child")'
expect_tree "[data-id^='main.columns.list.issues.']" '[.nodes[] | .. | objects | .text? // empty] | any(startswith("▾") and contains("Smoke key-created"))'

# Remove only this step's fixtures so later native lists stay within the viewport.
kata --workspace "$tmp/workspace" list --json >"$tmp/create-fixtures.json"
for title in "Smoke key-created child" "Smoke key-created parent"; do
  uid=$(jq -er --arg title "$title" '.issues[] | select(.title == $title) | .uid' "$tmp/create-fixtures.json")
  short=$(jq -er --arg title "$title" '.issues[] | select(.title == $title) | .short_id' "$tmp/create-fixtures.json")
  kata --workspace "$tmp/workspace" delete "$uid" --force --confirm "DELETE smoke#$short" --json
done
expect_tree "[data-id^='main.columns.list.issues.']" '[.nodes[] | .. | objects | .text? // empty] | any(contains("Smoke key-created")) | not'
