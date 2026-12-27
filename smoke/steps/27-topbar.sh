# Top bar, measured in a real Pane: one row with the title left, the counts in the
# middle and the Daemon then the Menu button right-aligned. Its own Project, with a
# long name, which makes the title cell the one most likely to wrap.
bar_name="topbar-a-rather-long-project-name-for-the-bar"
bar_dir="$tmp/topbar-workspace"
mkdir -p "$bar_dir"
kata --workspace "$bar_dir" init --project "$bar_name" --json >/dev/null
kata --workspace "$bar_dir" create "Top bar Issue" --json >/dev/null
quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$bar_dir" "$KATA_HOME" "$tmp" >"$tmp/topbar-launch.ctl"
ctl --file "$tmp/topbar-launch.ctl"
expect_tree "[data-id='main.topbar.left.heading']" ".ok and .count == 1 and .nodes[0].text == \"$bar_name\""
bar_cells="[data-id='main.topbar'],[data-id='main.topbar.left'],[data-id='main.topbar.right'],[data-id='main.topbar.right.menu']"

# Wide: the cells share one line (the bar is no taller than its tallest single-line cell, so a wrapped title or button label
# makes it taller; the Menu button is shorter than 1.75 lines of the facts cell), each cell lies inside the bar's vertical
# range and the left cell and the button are centred on it, the Menu button ends where the bar does, and the left cell ends
# before the right one begins.
expect_tree "$bar_cells" '.ok and .count == 4
  and (.nodes[0].rect as $bar | .nodes[1].rect as $h | .nodes[2].rect as $r | .nodes[3].rect as $d
    | ($bar[1] + $bar[3] / 2) as $mid
    | $bar[3] <= ([$h[3], $d[3]] | max) + 1
      and ([.nodes[1:][].rect | .[1] >= $bar[1] - 1 and .[1] + .[3] <= $bar[1] + $bar[3] + 1] | all)
      and ([$h, $d | (.[1] + .[3] / 2 - $mid) | fabs <= 1] | all)
      and (($d[0] + $d[2] - $bar[0] - $bar[2]) | fabs) <= 1 and $h[0] + $h[2] <= $r[0])
'

quit_app
kata projects remove "$bar_name" --force --json >/dev/null
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
expect_tree "[data-id='main.columns.list']" '.ok and .count == 1'
