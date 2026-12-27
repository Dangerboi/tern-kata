# A saved view is made in the Menu's Views level with the View card, survives a restart, opens with its base and filters and is named
# on the filter line, and is deleted after a question. The step ends with no view in views.toml and no filters on.
sv_file="$XDG_CONFIG_HOME/tern-kata/views.toml"
sv_items="[data-id^='layer.collections.list.']"
expect_tree "[data-id='main.filters.icon']" '.ok and .count == 0'

# New view is the last row of the Views level; the card opens with the current Collection as its base.
ctl click "[data-id='main.topbar.right.menu']"
ctl key Down
ctl key enter
expect_tree "$sv_items" '.ok and .nodes[0].text == "Inbox" and .nodes[-1].text == "New view"'
ctl key End
ctl key enter
expect_tree "[data-id='layer.view']" '.ok and .count == 1'
for letter in o p e n b u g s; do ctl key "$letter"; done
ctl key Tab
ctl key Tab
ctl key Tab
ctl key Right
expect_tree "[data-id='layer.view.status.control'] .sf-tab[aria-selected='true']" '.ok and .count == 1 and .nodes[0].text == "open"'

ctl key Ctrl+o
expect_tree "[data-id='layer.view']" '.ok and .count == 0'
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'
expect_tree "[data-id='main.filters.status'], [data-id='main.filters.note']" '.ok and ([.nodes[].text] == ["Status open", "Saved view openbugs"])'
grep -q 'name = "openbugs"' "$sv_file"
grep -q 'status = "open"' "$sv_file"

# A new Pane reads the file: no filters until the view is opened from the Menu.
quit_app
ctl --file "$tmp/launch.ctl"
expect_tree "[data-id='main.filters.icon']" '.ok and .count == 0'
ctl click "[data-id='main.topbar.right.menu']"
for letter in o p e n b u g s; do ctl key "$letter"; done
expect_tree "$sv_items" '.ok and .count == 1 and .nodes[0].text == "openbugs"'
ctl key enter
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'
expect_tree "[data-id='main.filters.status'], [data-id='main.filters.note']" '.ok and ([.nodes[].text] == ["Status open", "Saved view openbugs"])'

# c clears the filters for this Pane only; the view stays in the file.
ctl key c
expect_tree "[data-id='main.filters.icon']" '.ok and .count == 0'
grep -q 'name = "openbugs"' "$sv_file"

# Delete asks first; n or the Keep button keeps the view, y removes it.
ctl click "[data-id='main.topbar.right.menu']"
for letter in o p e n b u g s; do ctl key "$letter"; done
ctl key Ctrl+d
expect_tree "[data-id='layer.collections.delete-view.text']" '.ok and (.nodes[0].text == "Delete view openbugs?")'
ctl key y
expect_tree "$sv_items" '.ok and .count == 0'
if grep -q '\[\[view\]\]' "$sv_file"; then printf 'views.toml still holds a view after the delete\n' >&2; return 1; fi
ctl key esc
expect_tree "[data-id='layer.collections']" '.ok and .count == 0'
