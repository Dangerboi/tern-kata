# Clicks move the keys where they land: a parent row clicked from the sidebar takes
# them to the list, and a field clicked in the Close card is the one they edit, with
# esc backing out of each. Fixtures are this step's own.
kata --workspace "$tmp/workspace" create "Esc parent" --json >"$tmp/esc-parent.json"
esc_parent=$(jq -r '.issue.uid' "$tmp/esc-parent.json")
kata --workspace "$tmp/workspace" create "Esc child" --parent "$esc_parent" --json >"$tmp/esc-child.json"
esc_child=$(jq -r '.issue.uid' "$tmp/esc-child.json")
# An unbound directory keeps the sidebar, so every scenario below can leave it and return.
mkdir -p "$tmp/esc-unbound"
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$tmp/esc-unbound" "$KATA_HOME" "$tmp" >"$tmp/esc-launch.ctl"
ctl plugins expect smoke
ctl key q
expect_tree ".sf-list" '.ok and .count == 0'
ctl --file "$tmp/esc-launch.ctl"
expect_tree "[data-id='main.columns.collections.all-open']" '.ok and .count == 1'
ctl click "[data-id='main.columns.collections.all-open']"
expect_tree "[data-id$='.$esc_parent']" '.ok and .count == 1'
expect_tree "[data-id$='.$esc_child']" '.ok and .count == 0'

# A parent row clicked while the keys are in the sidebar takes them to the list, selects, expands.
ctl key esc
hint_expect_mode collections
ctl click "[data-id$='.$esc_parent']"
hint_expect_mode list
expect_tree "[data-id$='.$esc_parent']" '.ok and .nodes[0]["aria-selected"] == "true"'
expect_tree "[data-id$='.$esc_child']" '.ok and .count == 1'
ctl key esc
hint_expect_mode collections

# A field clicked in a card takes the keys.
ctl click "[data-id$='.$esc_parent']"
hint_expect_mode list
ctl key x
expect_tree "[data-id='layer.close']" '.ok and .count == 1'
ctl click "[data-id='layer.close.commit']"
# The click makes Commit the field the keys edit, not just where Tern's caret is.
ctl key z
expect_tree "[data-id='layer.close.commit']" '.ok and (.nodes[0] | tostring | contains("z"))'
expect_tree "[data-id='layer.close.reason']" '.ok and (.nodes[0] | tostring | contains("z") | not)'
ctl key esc
expect_tree "[data-id='layer.close']" '.ok and .count == 0'
hint_expect_mode list

for fixture in esc-child esc-parent; do
  uid=$(jq -r '.issue.uid' "$tmp/$fixture.json")
  short=$(jq -r '.issue.short_id' "$tmp/$fixture.json")
  kata --workspace "$tmp/workspace" delete "$uid" --force --confirm "DELETE smoke#$short" --json
done
ctl key q
expect_tree ".sf-list" '.ok and .count == 0'
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
