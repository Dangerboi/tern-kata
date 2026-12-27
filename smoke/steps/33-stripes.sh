# Every other Issue row is shaded by the plugin's style sheet, through a role on the row: the first
# row bare, the second shaded, and so on. The selected row keeps its highlight, and the shade is the
# theme's own text colour at low opacity (never a fixed colour). The fixture is deleted afterwards.
kata --workspace "$tmp/workspace" create "Smoke stripe fourth Issue" --json >"$tmp/stripe-issue.json"
stripe_issue=$(jq -r '.issue.uid' "$tmp/stripe-issue.json")

# stripe_expect ROWS: ROWS Issue rows are drawn and their computed backgrounds alternate: bare on even
# positions, the theme's text colour at 5% on odd ones, the selected row (its own highlight) excepted.
stripe_expect() {
  ctl hover "[data-id='main.topbar']" >/dev/null
  local program='[.elements[] | select(.path | split(">") | last | test("^div\\.sf\\.sf-item")) | {sel: (.path | split(">") | last | contains(".sel")), bg: .backgroundColor, stripe: (.color | sub("rgb\\("; "rgba(") | sub("\\)$"; ", 0.05)"))}] as $r
    | ($r | length) == '"$1"'
    and all(range(0; $r | length); . as $i | $r[$i] | if .sel then .bg != "rgba(0, 0, 0, 0)" and .bg != .stripe elif $i % 2 == 1 then .bg == .stripe else .bg == "rgba(0, 0, 0, 0)" end)'
  stripe_alternates() {
    ctl dump "[data-id^='main.columns.list.issues.']" >"$tmp/stripe-dump.json"
    jq -e "$program" "$tmp/stripe-dump.json" >/dev/null
  }
  wait_for stripe_alternates && return
  jq -c '.elements[] | {path: (.path | split(">") | last), bg: .backgroundColor, color}' "$tmp/stripe-dump.json" >&2
  printf 'Row stripes are not alternating over %s rows\n' "$1" >&2
  return 1
}

expect_tree "[data-id\$='.$stripe_issue']" '.ok and .count == 1'
stripe_rows=$(ctl tree "[data-id^='main.columns.list.issues.']" | jq '.count')
((stripe_rows >= 4)) || { printf 'Expected at least four Issue rows, got %s\n' "$stripe_rows" >&2; return 1; }
stripe_expect "$stripe_rows"

# Moving the selection onto a shaded position keeps the highlight, not the shade: the rows stay alternating.
ctl key g
ctl key j
stripe_expect "$stripe_rows"
ctl key k

stripe_short=$(jq -r '.issue.short_id' "$tmp/stripe-issue.json")
kata --workspace "$tmp/workspace" delete "$stripe_issue" --force --confirm "DELETE smoke#$stripe_short" --json >/dev/null
expect_tree "[data-id\$='.$stripe_issue']" '.ok and .count == 0'
