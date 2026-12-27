# ctrl+d in the Filter card saves the filters as the Project's default; a Pane started afterwards has them applied and its
# filter line ends with the note "default". The step removes the default file again so later steps start unfiltered.
df_workspace="$tmp/workspace"
expect_tree "[data-id='main.filters.icon']" '.ok and .count == 0'

ctl key f
expect_tree "[data-id='layer.filters']" '.count == 1'
ctl key tab
ctl key Right
expect_tree "[data-id='layer.filters.status.control'] .sf-tab[aria-selected='true']" '.ok and .count == 1 and .nodes[0].text == "open"'
ctl key Ctrl+d
expect_tree "[data-id='layer.filters']" '.count == 0'
expect_tree "[data-id='main.filters.status'], [data-id='main.filters.note']" '.ok and ([.nodes[].text] == ["Status open", "Default filter"])'
[[ -f "$XDG_CONFIG_HOME/tern-kata/filters.toml" ]]
grep -q 'status = "open"' "$XDG_CONFIG_HOME/tern-kata/filters.toml"

quit_app
ctl --file "$tmp/launch.ctl"
expect_tree "[data-id='main.filters.status'], [data-id='main.filters.note']" '.ok and ([.nodes[].text] == ["Status open", "Default filter"])'

# c clears the filters for this Pane only.
ctl key c
expect_tree "[data-id='main.filters.icon']" '.ok and .count == 0'

rm -f "$XDG_CONFIG_HOME/tern-kata/filters.toml"
