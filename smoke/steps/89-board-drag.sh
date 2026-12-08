# A Board card dragged onto another column moves its Issue there as `>` does (Open to In progress claims it), a drop on its own column's header changes nothing, a drop on Done opens the Close card and a drop on Needs attention changes nothing.
# The selected card's … button opens the card's menu. Own Issues; they stay open.
bdr_dir="$tmp/workspace"
kata --workspace "$bdr_dir" create "Smoke drag first" --json >"$tmp/bdr-first.json"
kata --workspace "$bdr_dir" create "Smoke drag second" --json >"$tmp/bdr-second.json"
bdr_first=$(jq -r '.issue.uid' "$tmp/bdr-first.json")
bdr_second=$(jq -r '.issue.uid' "$tmp/bdr-second.json")
bdr_lane() { printf "[data-id='main.columns.list.board.lane%s']" "$1"; }
bdr_card() { printf "[data-id='main.columns.list.board.lane%s.cards.%s']" "$1" "$2"; }
bdr_owned() { kata --workspace "$bdr_dir" show "$1" --json | jq -e '.issue.owner != null and .issue.owner != ""' >/dev/null; }
# bdr_drag <card selector> <lane selector> <top|bottom>: drags the card into the column, near its top or its bottom edge.
bdr_drag() {
  local lx ly lw lh
  read -r lx ly lw lh < <(rect "$2")
  if [[ $3 == top ]]; then drag "$1" $((lx + lw / 2)) $((ly + 60)); else drag "$1" $((lx + lw / 2)) $((ly + lh - 20)); fi
}

# Open is column 0, In progress 1, Needs attention 2 and Done 3.
ctl key 5
expect_tree "$(bdr_card 0 "$bdr_first")" '.ok and .count == 1'
expect_tree "$(bdr_card 0 "$bdr_second")" '.ok and .count == 1'
expect_tree "$(bdr_lane 1)" '.ok and .count == 1'

# A drop on another column moves the Issue there: from Open to In progress kata claims it.
bdr_drag "$(bdr_card 0 "$bdr_first")" "$(bdr_lane 1)" top
wait_for bdr_owned "$bdr_first"
expect_tree "$(bdr_card 1 "$bdr_first")" '.ok and .count == 1'
expect_tree "$(bdr_card 0 "$bdr_first")" '.ok and .count == 0'
expect_tree "$(bdr_card 0 "$bdr_second")" '.ok and .count == 1'

# A drop on its own column's header row (outside the card list, which fills the column) moves nothing. The card slides into its
# new column after a move, so the drag waits for its rect to settle: one read mid-slide pressed on the Open card below it.
bdr_first_rect() { rect "$(bdr_card 1 "$bdr_first")"; }
wait_settled bdr_first_rect
bdr_head="$(bdr_lane 1) [data-id='main.columns.list.board.lane1.head']"
read -r hx hy hw hh < <(rect "$bdr_head")
drag "$(bdr_card 1 "$bdr_first")" $((hx + hw / 2)) $((hy + hh / 2))
expect_tree "$(bdr_card 1 "$bdr_first")" '.ok and .count == 1'
expect_tree "$(bdr_card 0 "$bdr_second")" '.ok and .count == 1'
bdr_owned "$bdr_first"
! bdr_owned "$bdr_second"

# A drop on Needs attention changes nothing: no card goes into it.
wait_settled bdr_first_rect
bdr_drag "$(bdr_card 1 "$bdr_first")" "$(bdr_lane 2)" top
expect_tree "$(bdr_card 1 "$bdr_first")" '.ok and .count == 1'
expect_tree "$(bdr_card 2 "$bdr_first")" '.ok and .count == 0'
wait_settled bdr_first_rect

# A drop on Done (the last column) opens the Close card; Escape leaves the Issue open.
bdr_drag "$(bdr_card 1 "$bdr_first")" "$(bdr_lane 3)" top
expect_tree "[data-id='layer.close']" '.ok and .count == 1'
ctl key Escape
expect_tree "[data-id='layer.close']" '.ok and .count == 0'
expect_tree "$(bdr_card 1 "$bdr_first")" '.ok and .count == 1'

wait_settled bdr_first_rect

# The selected card's … button opens the menu a right-click does, floating over the columns: every row is drawn whole inside it.
ctl click "$(bdr_card 1 "$bdr_first")"
expect_tree "$(bdr_card 1 "$bdr_first")" '.ok and .count == 1 and (.nodes[0]["aria-selected"] == "true" or (.nodes[0].class | test("(^| )selected( |$)")))'
bdr_menu="[data-id='main.columns.list.board.lane1.cards.$bdr_first.id.more']"
expect_tree "$bdr_menu" '.ok and .count == 1'
bdr_trigger_rect() { ctl tree "$bdr_menu" | jq -c '.nodes[0].rect'; }
wait_settled bdr_trigger_rect
ctl click "$bdr_menu"
expect_tree "[data-id='layer.card-menu']" '.ok and .count == 1 and (.nodes[0].text | contains("Close…") and contains("New child…"))'
bdr_menu_rows() { ctl tree "[data-id^='layer.card-menu.row']" | jq -c '[.nodes[].rect]'; }
wait_settled bdr_menu_rows
ctl tree "[data-id='layer.card-menu']" | jq -e --argjson rows "$(bdr_menu_rows)" '.nodes[0].rect as [$x, $y, $w, $h] | all($rows[]; .[1] >= $y and .[1] + .[3] <= $y + $h + 1)' >/dev/null ||
  { echo "a card menu row is cut off: menu $(ctl tree "[data-id='layer.card-menu']" | jq -c '.nodes[0].rect'), rows $(bdr_menu_rows)" >&2; exit 1; }
# A press beside the menu closes it, and so does a second press on its … button.
ctl click "[data-id='main.columns.list.board.lane0.head']"
expect_tree "[data-id='layer.card-menu']" '.ok and .count == 0'
ctl click "$bdr_menu"
expect_tree "[data-id='layer.card-menu']" '.ok and .count == 1'
ctl click "$bdr_menu"
expect_tree "[data-id='layer.card-menu']" '.ok and .count == 0'
# Its Close row opens the Close card on the card.
ctl click "$bdr_menu"
expect_tree "[data-id='layer.card-menu']" '.ok and .count == 1'
# The tree lists the rows in order, row0 first, and names no ids.
bdr_close_row=$(ctl tree "[data-id^='layer.card-menu.row']" | jq -er '[.nodes[] | (.text // "") | startswith("Close")] | index(true)')
ctl click "[data-id='layer.card-menu.row$bdr_close_row']"
expect_tree "[data-id='layer.close']" '.ok and .count == 1'
expect_tree "[data-id='layer.card-menu']" '.ok and .count == 0'
ctl key Escape
expect_tree "[data-id='layer.close']" '.ok and .count == 0'

quit_app
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
