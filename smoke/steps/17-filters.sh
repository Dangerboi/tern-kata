# The filter card's status, owner, label and relationship filters against a real kata, then c clears them.
kata --workspace "$tmp/workspace" create "Search target Alpha" --owner filter-owner --label filter-label --json >"$tmp/search-alpha.json"
search_alpha=$(jq -r '.issue.uid' "$tmp/search-alpha.json")
kata --workspace "$tmp/workspace" create "Search target Beta" --owner filter-owner --label filter-label --json >"$tmp/search-beta.json"
search_beta=$(jq -r '.issue.uid' "$tmp/search-beta.json")
kata --workspace "$tmp/workspace" create "Search target Gamma" --owner filter-owner --label filter-label --parent "$search_alpha" --json >"$tmp/search-gamma.json"
search_gamma=$(jq -r '.issue.uid' "$tmp/search-gamma.json")
expect_tree "[data-id$='.$search_beta']" '.count == 1'

ctl key f
expect_tree "[data-id='layer.filters']" '.count == 1 and (.nodes[0].text | contains("Filter") and contains("smoke"))'
ctl key Right
ctl click "[data-id='layer.filters.status.control'] .sf-tab:nth-child(2)"
ctl key tab
for letter in f i l t e r - o w n e r; do ctl key "$letter"; done
ctl key tab
for letter in f i l t e r - l a b e l; do ctl key "$letter"; done
ctl key tab
ctl key Right
ctl click "[data-id='layer.filters.foot.apply']"
expect_tree "[data-id='layer.filters']" '.count == 0'
expect_tree "[data-id^='main.filters.']" '["Project smoke", "Status open", "Owner filter-owner", "Label filter-label", "Relationship Has parent"] - [.nodes[].text] == []'
expect_tree "[data-id$='.$search_gamma']" '.count == 1'
expect_tree "[data-id$='.$search_alpha']" '.count == 0'

ctl key c
expect_tree "[data-id='main.topbar.left.heading']" '.nodes[0].text == "smoke"'
expect_tree "[data-id='main.filters.icon']" '.ok and .count == 0'
expect_tree "[data-id^='main.columns.list.issues.']" '[.nodes[] | .. | objects | .text? // empty] | any(contains("Smoke first Issue"))'

# Keep later slices within the native list viewport, without retaining search fixtures.
for fixture in gamma beta alpha; do
  uid=$(jq -r '.issue.uid' "$tmp/search-$fixture.json")
  short=$(jq -r '.issue.short_id' "$tmp/search-$fixture.json")
  kata --workspace "$tmp/workspace" delete "$uid" --force --confirm "DELETE smoke#$short" --json
done
