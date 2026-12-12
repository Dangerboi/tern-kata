# Width tiers: list and detail side by side from 140 columns, one column from 40
# with the Page bar and detail tabs narrowed below 80, one notice below 40, and
# the plugin lives at every width. `ctl resize` takes pixels; the headless Pane is
# about 8 pixels per column, so the pixel widths below are checked against the
# columns Tern reports. It makes its own Project.
width_cols() { ctl state | jq -r '.panes[0].cols'; }
expect_alive() {
  ctl state | jq -e '.focused.running != null' >/dev/null || { printf 'tern-kata exited at %s\n' "$1" >&2; return 1; }
}
# Resizes to $1 pixels, then expects $2 list and $3 detail nodes, and the notice
# when $4 is 1 (a sliver of a Pane keeps only part of its nodes) or none when 0.
expect_width() {
  ctl resize "$1" "$width_height"
  expect_tree "[data-id^='main.notice']" ".ok and (.count > 0) == ($4 == 1)"
  expect_tree "[data-id='main.columns.list']" ".ok and .count == $2"
  expect_tree "[data-id='main.columns.detail']" ".ok and .count == $3"
  expect_alive "$1 pixels"
}
read -r width_full width_height < <(ctl stats | jq -r '.viewport[0:2] | @tsv')

# Its own Project and Issues, so no earlier step's fixtures or selection matter.
width_dir="$tmp/width-workspace"
mkdir -p "$width_dir"
kata --workspace "$width_dir" init --project width-tiers --json >/dev/null
declare -A width_uid
for name in first second third; do
  width_uid[$name]=$(kata --workspace "$width_dir" create "Width $name" --body "Width $name body" --json | jq -r '.issue.uid')
done
quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$width_dir" "$KATA_HOME" "$tmp" >"$tmp/width-launch.ctl"
ctl --file "$tmp/width-launch.ctl"

# Open the second Issue's detail in a wide Pane; it is what every resize must bring back.
expect_tree "[data-id='main.columns.list.issues']" '.ok and .count == 1 and (.nodes[0].text | contains("Width third"))'
ctl key g
ctl key j
ctl key enter
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" '.ok and .count == 1 and (.nodes[0].text | contains("Width second") and (contains("loading") | not))'
width_title=$(ctl tree "[data-id='main.columns.detail.viewport.content.heading.title']" | jq -r '.nodes[0].text')
[[ -n $width_title ]]
expect_width 1200 1 1 0
(( $(width_cols) >= 140 ))

# From 80 to 139 columns one column shows; detail has the keys, so it is the one.
expect_width 1000 0 1 0
(( $(width_cols) >= 80 && $(width_cols) < 140 ))
expect_width 700 0 1 0
expect_tree "[data-id='dock.hints']" '.ok and .count == 1'
expect_tree "[data-id='dock.hints.keys']" '.ok and .count == 1'
# The footer wraps its hints onto more lines rather than running past the Pane's edge.
footer_right=$(ctl stats | jq -r '.viewport[0]')
expect_legend "[data-id^='dock.hints.grid.']" ".ok and .count > 1 and ([.nodes[] | .rect[0] + .rect[2]] | max <= $footer_right)"

# Moving through the list in that column loads each detail behind it; the
# detail column is not drawn, so nothing may be asked of it.
title_json=$(jq -Rn --arg t "$width_title" '$t')
ctl key esc
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
ctl key j
expect_tree "[data-id='dock.hints.position']" '.nodes[0].text | startswith("3 of")'
ctl key PageDown
ctl key enter
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" ".ok and .count == 1 and (.nodes[0].text != $title_json) and (.nodes[0].text | contains(\"loading\") | not)"
ctl key esc
ctl key k
ctl key enter
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" ".nodes[0].text == $title_json"

# j and tab in the detail column move its row cursor and reveal nothing.
ctl key j
ctl key tab
expect_alive "j and tab in the detail-only tier"

# From 40 to 79 columns the detail still shows; the legend is one line with a keys chip that unfolds it, as at every width.
expect_width 620 0 1 0
(( $(width_cols) >= 40 && $(width_cols) < 80 ))
expect_tree "[data-id='dock.hints.keys']" '.ok and .count == 1'
folded_hints=$(ctl tree "[data-id^='dock.hints.grid.']" | jq '.count')
ctl click "[data-id='dock.hints.keys']"
expect_tree "[data-id^='dock.hints.grid.']" ".ok and .count > $folded_hints"
ctl click "[data-id='dock.hints.keys']"
expect_tree "[data-id^='dock.hints.grid.']" ".ok and .count == $folded_hints"

# From 40 to 59 columns an Issue row is two lines, one node carrying the row's click; the selected one takes the role the
# row CSS paints. A tap selects the row and enter opens it, which is the phone's main gesture.
expect_width 376 0 1 0
(( $(width_cols) >= 40 && $(width_cols) < 60 ))
ctl key esc
width_row() { printf "[data-id='main.columns.list.issues.%s']" "${width_uid[$1]}"; }
expect_tree "$(width_row first)" '.ok and .count == 1 and (.nodes[0].text | contains("Width first"))'
ctl click "$(width_row first)"
expect_tree ".sf-col$(width_row first)[data-role~='tern-kata.row2sel']" '.ok and .count == 1'
expect_tree ".sf-col$(width_row second)[data-role~='tern-kata.row2sel']" '.ok and .count == 0'
ctl key enter
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" '.ok and .count == 1 and (.nodes[0].text | contains("Width first") and (contains("loading") | not))'
# Back to the second Issue's detail, which the rest of the step expects.
ctl key esc
expect_tree "$(width_row second)" '.ok and .count == 1'
ctl click "$(width_row second)"
expect_tree ".sf-col$(width_row second)[data-role~='tern-kata.row2sel']" '.ok and .count == 1'
ctl key enter
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" ".nodes[0].text == $(jq -Rn --arg t "$width_title" '$t')"

# Below 40 columns one centred notice replaces everything, down to a sliver.
expect_width 300 0 0 1
(( $(width_cols) < 40 ))
expect_tree "[data-id='main.notice.text']" '.nodes[0].text | contains("40 columns")'
# Keys below 40 columns must not end the Pane: j and tab with detail focus, then j with list focus.
ctl key j
ctl key tab
ctl key esc
ctl key j
ctl key k
ctl key enter
expect_alive "j and tab below 40 columns"
expect_tree "[data-id='dock.hints']" '.ok and .count == 0'
for width in 120 40 8; do
  expect_width "$width" 0 0 1
done

# The keys still act on the hidden screen without hurting the Pane: paging and a
# help sheet opened blind both come back when it widens.
ctl key PageDown
ctl key PageUp
ctl key '?'
expect_alive "keys below 40 columns"
expect_tree "[data-id='main.help']" '.ok and .count == 0'
ctl resize "$width_full" "$width_height"
expect_tree "[data-id='main.help']" '.ok and .count == 1'
expect_tree "[data-id='main.columns']" '.ok and .count == 0'
ctl key esc
expect_tree "[data-id='main.help']" '.ok and .count == 0'
expect_width 1200 1 1 0
expect_tree "[data-id='main.columns.detail.viewport.content.heading.title']" ".nodes[0].text == $title_json"
expect_tree "[data-id^='dock.hints.grid.'][data-id\$='.escape']" '.count == 1 and (.nodes[0].text | contains("Esc back"))'

# q still quits below 40 columns.
expect_width 300 0 0 1
quit_app
kata projects remove width-tiers --force --json >/dev/null
ctl resize "$width_full" "$width_height"
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
