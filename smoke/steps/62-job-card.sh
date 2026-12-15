# J on an Issue opens the Job card with that Issue as the parent; an every-60-seconds native job made from it makes a child
# Issue under the parent, pausing it with p makes none, resuming makes one again, and x archives it (on an archived job it restores).
# Own Issue and job; it cleans up. Kata's daemon delivers a due occurrence every 30 seconds at most, so this step waits.
jc_dir="$tmp/workspace"
kata --workspace "$jc_dir" create "Smoke job parent" --body "Parent of an every-minute job" --json >"$tmp/jobcard-parent.json"
jc_uid=$(jq -r '.issue.uid' "$tmp/jobcard-parent.json")
jc_short=$(jq -r '.issue.short_id' "$tmp/jobcard-parent.json")
jc_children() {
  kata --workspace "$jc_dir" list --json | jq '[.issues[] | select(.title | startswith("Smoke every minute tick"))] | length'
}
jc_children_satisfy() { [[ $(jc_children | jq "$1") == true ]]; }
jc_wait_children() { # wait until the child count satisfies a jq test on the count
  # An occurrence is due within about 90 seconds (the daemon delivers every 30 s at most), so wait at least 150 s.
  wait_for -t $(( wait_limit > 150 ? wait_limit : 150 )) -i 2 jc_children_satisfy "$1" && return 0
  printf 'Child count never satisfied %s: %s\n' "$1" "$(jc_children)" >&2
  return 1
}

expect_tree "[data-id='main.columns.list.issues.$jc_uid']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.issues.$jc_uid']"
expect_tree "[data-id='main.columns.list.issues.$jc_uid']" '.ok and .nodes[0]["aria-selected"] == "true"'
ctl key J
expect_tree "[data-id='layer.job']" '.ok and .count == 1 and (.nodes[0].text | contains("New job"))'
expect_tree "[data-id='layer.job.parent']" '.ok and .count == 1'
expect_tree "[data-id='layer.job.cron']" '.ok and .count == 1'
expect_tree "[data-id='layer.job.interval']" '.ok and .count == 0'
ctl type '"Smoke every minute"'
# The Preset writes its expression into the Cron expression field; the preview follows.
pick_option layer.job.preset 4
expect_tree "[data-id='layer.job.cron']" '.ok and .count == 1 and (.nodes[0].text | contains("0 9 * * 1-5"))'
expect_tree "[data-id='layer.job.preview']" '.ok and .count == 1 and (.nodes[0] | [.. | objects | .text? // empty] | join(" ") | contains("weekday"))'
# An interval under a minute is refused naming the field, and nothing is made.
pick_option layer.job.trigger 2
expect_tree "[data-id='layer.job.interval']" '.ok and .count == 1'
expect_tree "[data-id='layer.job.cron']" '.ok and .count == 0'
ctl click "[data-id='layer.job.interval']"
for _ in 1 2 3 4; do ctl key Backspace; done
ctl type '"30"'
expect_tree "[data-id='layer.job.preview']" '.ok and .count == 1 and (.nodes[0] | [.. | objects | .text? // empty] | join(" ") | contains("at least 60"))'
ctl click "[data-id='layer.job.title']"
ctl type '"Smoke every minute tick"'
ctl key Ctrl+o
expect_tree "[data-id='layer.job.foot.error']" '.ok and .count == 1 and (.nodes[0].text | contains("Interval:"))'
kata --workspace "$jc_dir" cron job list --json | jq -e '.jobs | length == 0' >/dev/null
# Sixty seconds reads in words and lists the next runs.
ctl click "[data-id='layer.job.interval']"
for _ in 1 2; do ctl key Backspace; done
ctl type '"60"'
expect_tree "[data-id='layer.job.preview']" '.ok and .count == 1 and (.nodes[0] | [.. | objects | .text? // empty] | join(" ") | contains("every minute") and contains("Next runs"))'
ctl key Ctrl+o
expect_tree "[data-id='layer.job']" '.ok and .count == 0'
jc_job=$(kata --workspace "$jc_dir" cron job list --json | jq -r '.jobs[0].uid')
kata --workspace "$jc_dir" cron job list --json | jq -e '.jobs | length == 1 and .[0].name == "Smoke every minute" and .[0].definition.enabled == true and .[0].definition.trigger.interval_seconds == 60 and .[0].definition.issue.parent_uid == "'"$jc_uid"'"' >/dev/null

# The Jobs Page lists it; a child appears under the parent.
ctl key 2
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("active") and contains("Smoke every minute") and contains("every minute"))'
jc_wait_children '. >= 1'

# p pauses: the row reads disabled and no further child is made.
ctl key p
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("disabled"))'
jc_paused=$(jc_children)
sleep 75 # proves a bound: no further child may be made in 75 s (more than a minute) while the job is paused
[[ $(jc_children) == "$jc_paused" ]]

# The inspector says why kata's gate is shut: the definition is disabled. Delivery reads paused once kata's next answer arrives (the write's own answer carries no delivery view, so the page keeps only what a write cannot change: the authority, the last child and a parent kata does not have).
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | .. | objects | .text? // empty] | join(" ") | contains("Why") and contains("disabled") and contains("The definition was disabled, deleted, or absent.") and test("Delivery ?paused"))'

# p resumes: the row reads active and the next sweep delivers again.
ctl key p
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("active"))'
jc_wait_children ". > $jc_paused"
# Delivery names the child kata made last, and the sweep that delivered it.
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | .. | objects | .text? // empty] | join(" ") | test("Delivery ?active") and test("Last child ?#") and test("Last sweep ?delivered"))'

# e opens the card prefilled; a rename saves.
ctl key e
expect_tree "[data-id='layer.job']" '.ok and .count == 1 and (.nodes[0].text | contains("Edit job"))'
expect_tree "[data-id='layer.job.parent']" '.ok and .count == 0'
expect_tree "[data-id='layer.job.name']" '.ok and .count == 1 and (.nodes[0].text | contains("Smoke every minute"))'
ctl type '" again"'
ctl key Ctrl+o
expect_tree "[data-id='layer.job']" '.ok and .count == 0'
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("Smoke every minute again"))'

# x archives it: it leaves the list, a shows it archived, x restores it, x archives it for good.
ctl key x
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 0'
kata --workspace "$jc_dir" cron job list --json | jq -e --arg uid "$jc_job" '[.jobs[] | select(.uid == $uid)] | length == 0' >/dev/null
ctl key a
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("archived"))'
ctl key x
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("active"))'
ctl key x
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("archived"))'
ctl key a
ctl key 1

# Remove only this step's fixtures.
kata --workspace "$jc_dir" list --json >"$tmp/jobcard-fixtures.json"
while read -r uid short; do
  kata --workspace "$jc_dir" delete "$uid" --force --confirm "DELETE smoke#$short" --json >/dev/null
done < <(jq -r '.issues[] | select(.title | startswith("Smoke every minute tick") or . == "Smoke job parent") | "\(.uid) \(.short_id)"' "$tmp/jobcard-fixtures.json")
