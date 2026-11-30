# A press outside the popup card on top does what Esc does there, but never drops typed text. An untouched card closes; a card
# that asks before discarding asks (a second press stays, with the text); a card with typed text and no question stays as it is;
# an open calendar closes alone, leaving its card; the press that closes a select's menu does not also close the card, and the
# next one closes an untouched card; a card beneath another keeps what was typed in it while the other one was open. Needs Tern
# 0.9.38, which sends a modal's backdrop press as the outside action. Own Issue; it stays open.
if ! tern_at_least 0.9.38; then
  echo "skipped: this Tern does not send a press on a modal's backdrop"
else
  oc_dir="$tmp/workspace"
  kata --workspace "$oc_dir" create "Smoke outside click" --json >"$tmp/oc-issue.json"
  oc_uid=$(jq -r '.issue.uid' "$tmp/oc-issue.json")
  oc_card() { printf "[data-id='layer.%s']" "$1"; }
  # oc_press <card>: a press on the dimmed area just below the card.
  oc_press() {
    local x y w h
    read -r x y w h < <(rect "$(oc_card "$1")")
    ctl click $((x + w / 2)) $((y + h + 12))
  }
  oc_asking() { wait_for -i 0.02 tree_has "Discard what you wrote"; }
  oc_not_asking() { ! tree_has "Discard what you wrote"; }
  quit_app
  ctl --file "$tmp/launch.ctl"
  expect_tree "[data-id='main.columns.list.issues.$oc_uid']" '.ok and .count == 1'
  ctl click "[data-id='main.columns.list.issues.$oc_uid']"
  expect_tree "[data-id='main.columns.list.issues.$oc_uid']" '.ok and .nodes[0]["aria-selected"] == "true"'

  # No edits: the press closes the Create card.
  ctl key n
  expect_tree "$(oc_card create.title)" '.ok and .count == 1'
  oc_press create
  expect_tree "$(oc_card create)" '.ok and .count == 0'

  # Typed text: the press asks, the second keeps the card and its text, and an answer of y then drops it.
  ctl key n
  expect_tree "$(oc_card create.title)" '.ok and .count == 1'
  ctl click "$(oc_card create.title)"
  ctl type Outsidewords
  expect_tree "$(oc_card create.title)" '.ok and (.nodes[0].text | contains("Outsidewords"))'
  oc_press create
  oc_asking
  oc_press create
  wait_for -i 0.02 oc_not_asking
  expect_tree "$(oc_card create)" '.ok and .count == 1'
  expect_tree "$(oc_card create.title)" '.ok and (.nodes[0].text | contains("Outsidewords"))'
  oc_press create
  oc_asking
  ctl key y
  expect_tree "$(oc_card create)" '.ok and .count == 0'

  # A calendar beside the card: the press closes the calendar and the card stays.
  ctl key n
  expect_tree "$(oc_card create.title)" '.ok and .count == 1'
  for _ in 1 2 3 4 5; do ctl key tab; done
  ctl key ctrl+d
  if ! expect_tree "$(oc_card create-calendar.calendar)" '.count == 1' 2>/dev/null; then
    ctl key meta+d
  fi
  expect_tree "$(oc_card create-calendar.calendar)" '.count == 1'
  oc_press create
  expect_tree "$(oc_card create-calendar.calendar)" '.ok and .count == 0'
  expect_tree "$(oc_card create)" '.ok and .count == 1'
  ctl key Escape
  expect_tree "$(oc_card create)" '.ok and .count == 0'

  # A card with typed text that does not ask to discard: the press leaves it, with the text.
  ctl key d
  expect_tree "$(oc_card dates)" '.ok and .count == 1'
  ctl type 2031
  expect_tree "$(oc_card dates)" '.ok and (.. | strings | contains("2031"))'
  oc_press dates
  # A key typed after the press reaches the Pane after the press, so the text it makes shows the card the press left open.
  ctl type 7
  expect_tree "$(oc_card dates)" '.ok and (.. | strings | contains("20317"))'
  oc_not_asking
  ctl key Escape
  expect_tree "$(oc_card dates)" '.ok and .count == 0'

  # A select's open menu: the press closes the menu and keeps the card, the next press closes the card.
  ctl key O
  expect_tree "$(oc_card recurrence.frequency)" '.ok and .count == 1'
  ctl click "$(oc_card recurrence.frequency.control) .sf-select-btn"
  expect_tree "[data-id='dock.hints']" '.ok and (.nodes[0].text | contains("pick choice"))'
  oc_press recurrence
  expect_tree "[data-id='dock.hints']" '.ok and (.nodes[0].text | contains("pick choice") | not)'
  expect_tree "$(oc_card recurrence)" '.ok and .count == 1'
  oc_press recurrence
  expect_tree "$(oc_card recurrence)" '.ok and .count == 0'

  # A card beneath another: the Menu keeps its filter while the New Project card is open over it, so a press outside it, after the
  # card is gone, leaves it.
  ctl click "[data-id='main.topbar.right.menu']"
  expect_tree "$(oc_card collections)" '.ok and .count == 1'
  ctl type '"new p"'
  ctl key enter
  expect_tree "$(oc_card project)" '.ok and .count == 1'
  ctl key Escape
  expect_tree "$(oc_card project)" '.ok and .count == 0'
  expect_tree "$(oc_card collections)" '.ok and .count == 1'
  oc_press collections
  ctl type x
  expect_tree "$(oc_card collections)" '.ok and .count == 1 and (.. | strings | contains("new px"))'
  # Leave the Menu, since the run ends by quitting from the list: esc may take the filter first.
  for _ in 1 2; do
    ctl key Escape
    if expect_tree "$(oc_card collections)" '.count == 0' 2>/dev/null; then break; fi
  done
  expect_tree "$(oc_card collections)" '.ok and .count == 0'
fi
