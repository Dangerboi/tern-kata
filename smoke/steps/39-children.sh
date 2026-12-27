# A parent's children are a table below the body: reference, status, title, owner (when a child has one) and
# updated, each header cell over its column. The closed child sits behind an "N closed" row after the open
# ones; a click on that row lists it below. A child opens by click; esc comes back. Own Project and Issues;
# it cleans up.
ch_dir="$tmp/children-workspace"
mkdir -p "$ch_dir" "$tmp/children-unbound"
kata --workspace "$ch_dir" init --project children --json >/dev/null
ch_project=$(kata --workspace "$ch_dir" projects list --json | jq -er '.projects[] | select(.name == "children") | .uid')
kata --workspace "$ch_dir" create "Children parent" --body "Children parent body" --json >"$tmp/children-parent.json"
ch_parent=$(jq -r '.issue.uid' "$tmp/children-parent.json")
ch_shorts=()
for n in 1 2 3; do
  kata --workspace "$ch_dir" create "Children kid $n" --force-new --parent "$ch_parent" --json >"$tmp/children-kid.json"
  ch_shorts+=("$(jq -r '.issue.short_id' "$tmp/children-kid.json")")
done
kata --workspace "$ch_dir" close "${ch_shorts[0]}" --done --message "Closed by the children smoke step so one row folds behind the closed row" --commit abc1234def56 --json >/dev/null

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$tmp/children-unbound" "$KATA_HOME" "$tmp" >"$tmp/children-launch.ctl"
ctl --file "$tmp/children-launch.ctl"
ctl click "[data-id='main.columns.collections.back']"
expect_tree "[data-id='main.columns.collections.projects']" '.ok and .count == 1'
ctl click "[data-id='main.columns.collections.projects']"
expect_tree "[data-id='main.columns.collections.project.$ch_project']" '.ok and .count == 1'
ctl click "[data-id='main.columns.collections.project.$ch_project']"
expect_tree "[data-id^='main.columns.list.'][data-id\$='.$ch_parent']" '.ok and .count == 1'
ctl click "[data-id^='main.columns.list.'][data-id\$='.$ch_parent']"
ch_content="main.columns.detail.viewport.content"
expect_tree "[data-id='$ch_content.heading.title']" '.ok and (.nodes[0].text | contains("Children parent") and (contains("loading") | not))'

# Tern's own table: a header row, then one row per open child with its four cells (no Owner column while no child has
# an owner), then the row the closed child is folded behind.
ch_table="$ch_content.children.table"
ch_rows="[data-id='$ch_table'] .sf-tbl-body .sf-tbl-row"
ch_heads="[data-id='$ch_table'] .sf-tbl > .sf-tbl-row.head > .sf-tbl-h"
expect_tree "$ch_heads" '.ok and ([.nodes[].text] == ["Id", "Status", "Title", "Updated"])'
expect_tree "$ch_rows" '.ok and .count == 3'
expect_tree "$ch_rows > .sf-tbl-c" '.ok and .count == 12'
expect_tree "$ch_rows > .sf-tbl-c:nth-child(4)" '.ok and .count == 3 and ([.nodes[] | (.text // "") | select(test(" ago$"))] | length == 2)'
expect_tree "$ch_rows:nth-child(3)" '.ok and (.nodes[0].text | contains("▸") and contains("1 closed"))'
# The header cells sit over their columns: each header starts at the x of its column's cells and is as wide.
for ch_col in 1 2 3 4; do
  expect_tree "$ch_heads:nth-child($ch_col), $ch_rows > .sf-tbl-c:nth-child($ch_col)" '.ok and .count == 4 and ([.nodes[].rect[0]] | unique | length == 1) and ([.nodes[].rect[2]] | unique | length == 1)'
done
# A click on the closed row lists the closed child below it.
ctl click "$ch_rows:nth-child(3) > .sf-tbl-c:nth-child(3)"
expect_tree "$ch_rows" '.ok and .count == 4'

# A click on a child row opens it; esc comes back to the parent.
ch_second=$(ctl tree "$ch_rows > .sf-tbl-c:nth-child(3)" | jq -r '.nodes[1].text')
ctl click "$ch_rows:nth-child(2) > .sf-tbl-c:nth-child(3)"
expect_tree "[data-id='$ch_content.heading.title']" ".ok and (.nodes[0].text | contains(\"$ch_second\"))"
ctl key esc
expect_tree "[data-id='$ch_content.heading.title']" '.ok and (.nodes[0].text | contains("Children parent"))'

quit_app
kata projects remove children --force --json >/dev/null
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
