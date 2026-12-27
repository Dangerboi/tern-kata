# Fixture: a second Project to switch to. The bound Project sorts before it, so pinning is visible only against Inbox.
kata projects create picker-alpha --json >"$tmp/picker-alpha.json"
picker_alpha_uid=$(jq -er '.project.uid' "$tmp/picker-alpha.json")
kata --workspace "$tmp/workspace" create "Picker alpha Issue" --project picker-alpha --json >"$tmp/picker-alpha-issue.json"
picker_items="[data-id^='layer.collections.list.']"
picker_heading="[data-id='main.topbar.left.heading']"

# A bound directory opens on its Project with no Menu sidebar.
expect_tree "$picker_heading" '.ok and .count == 1 and .nodes[0].text == "smoke"'
expect_tree "[data-id='main.columns.collections']" '.ok and .count == 0'
expect_tree "[data-id='main.columns.detail']" '.ok and .count == 1'
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'

# enter switches to the filtered Collection; reopening shows it as current while the bound Project stays first.
picker_projects_entry="[data-id='layer.collections.list.projects']"
ctl click "[data-id='main.topbar.right.menu']"
for letter in a l p h a; do ctl key "$letter"; done
ctl key enter
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'
expect_tree "$picker_heading" '.ok and .nodes[0].text == "picker-alpha"'
expect_tree "[data-id^='main.columns.list.issues.01']" '.ok and .count == 1 and (.nodes[0].text | contains("Picker alpha Issue"))'
ctl click "[data-id='main.topbar.right.menu']"
expect_tree "$picker_items" '.ok and .nodes[0].text == "smoke" and .nodes[0]["aria-selected"] == "true"'
expect_tree "[data-id='layer.collections.list.project.$picker_alpha_uid']" '.ok and .count == 0'
ctl key Home
ctl key enter
expect_tree "$picker_heading" '.ok and .nodes[0].text == "smoke"'
expect_tree "[data-id^='main.columns.list.issues.01']" '.ok and .count == 3'

# A click on a row switches like enter; the Menu button opens the Menu; esc closes it, also after a click inside it.
ctl click "[data-id='main.topbar.right.menu']"
expect_tree "[data-id='layer.collections']" '.ok and .count == 1'
ctl click "$picker_projects_entry"
expect_tree "[data-id='layer.collections.list.project.$picker_alpha_uid']" '.ok and .count == 1'
ctl click "[data-id='layer.collections.list.project.$picker_alpha_uid']"
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'
expect_tree "$picker_heading" '.ok and .nodes[0].text == "picker-alpha"'
ctl click "[data-id='main.topbar.right.menu']"
expect_tree "[data-id='layer.collections']" '.ok and .count == 1'
ctl click "[data-id='layer.collections.input']"
ctl key esc
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'
expect_tree "$picker_heading" '.ok and .nodes[0].text == "picker-alpha"'
ctl click "[data-id='main.topbar.right.menu']"
ctl key enter
expect_tree "$picker_heading" '.ok and .nodes[0].text == "smoke"'
expect_tree "[data-id^='main.columns.list.issues.01']" '.ok and .count == 3'

# Remove this step's fixture.
kata projects remove picker-alpha --force --json
