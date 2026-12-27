# J on an Issue opens the Job card with that Issue as the parent; an every-60-seconds native job made from it makes a child
# Issue under the parent. The child is marked in the list and its detail names the job, and the parent's detail lists the job.
# p disables the job in kata and p again enables it, and x archives it (on an archived job it restores).
# Own Issue and job; it cleans up. The first occurrence is due a minute after the job is saved, and this step waits for it once.
jc_dir="$tmp/workspace"
kata --workspace "$jc_dir" create "Smoke job parent" --body "Parent of an every-minute job" --json >"$tmp/jobcard-parent.json"
jc_uid=$(jq -r '.issue.uid' "$tmp/jobcard-parent.json")
jc_short=$(jq -r '.issue.short_id' "$tmp/jobcard-parent.json")
jc_children() {
  kata --workspace "$jc_dir" list --json | jq '[.issues[] | select(.title | startswith("Smoke every minute tick"))] | length'
}
jc_has_child() { (( $(jc_children) >= 1 )); }
# The first occurrence is due by the daemon's clock, which is this machine's; jc_due_ns is that moment, read once after the save
# (kata moves the job's next due time on when it delivers).
jc_due_or_child() { (( $(date +%s%N) >= jc_due_ns )) || jc_has_child; }
# The occurrence is a minute away, whatever the limit of the other waits.
jc_limit=$(( wait_limit > 150 ? wait_limit : 150 ))
jc_enabled_is() { kata --workspace "$jc_dir" cron job list --json | jq -e --arg uid "$jc_job" --argjson want "$1" '.jobs[] | select(.uid == $uid) | .definition.enabled == $want' >/dev/null; }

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
jc_due_at=$(kata --workspace "$jc_dir" cron job list --json | jq -r '.jobs[0].delivery.next_due_at // empty')
[[ -n $jc_due_at ]] || die "kata lists the new job with no next due time"
jc_due_ns=$(date -d "$jc_due_at" +%s%N)
kata --workspace "$jc_dir" cron job list --json | jq -e '.jobs | length == 1 and .[0].name == "Smoke every minute" and .[0].definition.enabled == true and .[0].definition.trigger.interval_seconds == 60 and .[0].definition.issue.parent_uid == "'"$jc_uid"'"' >/dev/null

# The Jobs Page lists it; a child appears under the parent.
ctl key 2
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("active") and contains("Smoke every minute") and contains("every minute"))'
# kata's daemon delivers what is due when it starts and every 30 s after that, so the child would come 60 to 90 s after the save.
# Starting the daemon again once the occurrence is due delivers it then, unless a sweep just has, and the Pane goes on with the
# new daemon. When kata refuses to start it again the old one stays, and its next sweep delivers: the step then says so and
# shows nothing about a restart.
wait_for -i 1 -t "$jc_limit" jc_due_or_child
jc_has_child || kata_daemon_restart >/dev/null || echo "smoke: kata's daemon did not start again; waiting for its own sweep" >&2
wait_for -t "$jc_limit" jc_has_child
# Delivery names the child kata made last, and the sweep that delivered it.
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | .. | objects | .text? // empty] | join(" ") | test("Delivery ?active") and test("Last child ?#") and test("Last sweep ?delivered"))'

# On the Issues Page the parent's detail lists the job; the child, nested under the parent, is marked in the list and its detail
# names the job, and Enter on that line goes to the job on the Jobs Page.
jc_child=$(kata --workspace "$jc_dir" list --json | jq -r '[.issues[] | select(.title | startswith("Smoke every minute tick"))][0].uid')
ctl key 1
expect_tree "[data-id$='.$jc_uid']" '.ok and .count == 1 and (.nodes[0].text | contains("◷") | not)'
ctl click "[data-id$='.$jc_uid']"
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Cron jobs") and contains("Smoke every minute") and contains("active")))'
ctl key Right
expect_tree "[data-id$='.$jc_child']" '.ok and .count == 1 and (.nodes[0].text | contains("◷"))'
ctl click "[data-id$='.$jc_child']"
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Cron job") and contains("Smoke every minute") and contains("scheduled")))'
ctl key Enter
ctl key Enter
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1'

# p pauses: the row reads disabled and kata holds the definition disabled, which is what stops its deliveries.
ctl key p
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("disabled"))'
jc_enabled_is false

# The inspector says why kata's gate is shut: the definition is disabled. Delivery reads paused once kata's next answer arrives (the write's own answer carries no delivery view, so the page keeps only what a write cannot change: the authority, the last child and a parent kata does not have).
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | .. | objects | .text? // empty] | join(" ") | contains("Why") and contains("disabled") and contains("The definition was disabled, deleted, or absent.") and test("Delivery ?paused"))'

# p resumes: the row reads active and kata holds the definition enabled again.
ctl key p
expect_tree "[data-id='main.columns.list.jobs.$jc_job']" '.ok and .count == 1 and (.nodes[0].text | contains("active"))'
jc_enabled_is true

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
