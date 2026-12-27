# tern-kata recur from a shell makes an Issue recur weekly and stops it, and the open Pane's Issue detail agrees at each
# step. Own Issue; it cleans up.
rs_dir="$tmp/workspace"
kata --workspace "$rs_dir" create "Smoke shell recurrence" --body "Recurs from a shell" --json >"$tmp/shell-recurring.json"
rs_uid=$(jq -r '.issue.uid' "$tmp/shell-recurring.json")
rs_short=$(jq -r '.issue.short_id' "$tmp/shell-recurring.json")
expect_tree "[data-id='main.columns.list.issues.$rs_uid']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.issues.$rs_uid']"
expect_tree "[data-id='main.columns.list.issues.$rs_uid']" '.ok and .nodes[0]["aria-selected"] == "true"'

rs_recur() { (cd "$rs_dir" && "$tmp/tern-kata" recur "$rs_short" "$@" --as smoke-shell); }
[[ $(rs_recur) == *"does not recur"* ]]
[[ $(rs_recur --frequency weekly --on mon,thu --start 2026-11-02 --zone UTC) == *"recurs: Weekly on Mon, Thu"* ]]
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Weekly on Mon, Thu")))'
[[ $(rs_recur --stop) == *"no longer recurs"* ]]
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("stopped")))'

kata --workspace "$rs_dir" list --status all --json >"$tmp/shell-recurring-list.json"
for uid in $(jq -r '.issues[] | select(.title == "Smoke shell recurrence") | .uid' "$tmp/shell-recurring-list.json"); do
  short=$(jq -r --arg uid "$uid" '.issues[] | select(.uid == $uid) | .short_id' "$tmp/shell-recurring-list.json")
  kata --workspace "$rs_dir" delete "$uid" --force --confirm "DELETE smoke#$short" --json >/dev/null
done
