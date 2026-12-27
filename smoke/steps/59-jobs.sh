# The Jobs Page lists a Cron job made with kata cron job create: its state, name, kind and schedule in words, and the inspector
# beside it shows the definition and the parent, which Enter opens on the Issues Page. Own Issue and job; it cleans up.
jb_dir="$tmp/workspace"
kata --workspace "$jb_dir" create "Smoke jobs parent" --body "Parent of a native job" --json >"$tmp/jobs-parent.json"
jb_uid=$(jq -r '.issue.uid' "$tmp/jobs-parent.json")
jb_short=$(jq -r '.issue.short_id' "$tmp/jobs-parent.json")
cat >"$tmp/jobs-job.json" <<'JSON'
{"name":"Smoke hourly report","definition":{"version":1,"kind":"job","enabled":true,
 "trigger":{"kind":"interval","interval_seconds":3600},
 "action":{"kind":"notify","recipient":"current-owner-or-author"},
 "issue":{"kind":"per-run","title":"Smoke tick"},"overlap":"allow","catchup":"all"}}
JSON
kata --workspace "$jb_dir" cron job create --parent "$jb_short" --file "$tmp/jobs-job.json" --json >"$tmp/jobs-created.json"
jb_job=$(jq -r '.job.uid' "$tmp/jobs-created.json")
jb_event=$(jq -r '.job.definition_event_uid' "$tmp/jobs-created.json")

ctl key 2
expect_tree "[data-id='main.columns.list.jobs.$jb_job']" '.ok and .count == 1 and (.nodes[0].text | contains("active") and contains("Smoke hourly report") and contains("Recurring Issue") and contains("every hour") and contains("Next run"))'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Smoke jobs parent")))'
# kata v0.27 explains the selected job: nothing is due for an hour, and delivery is caught up.
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | .. | objects | .text? // empty] | join(" ") | contains("Why") and contains("idle") and contains("no occurrence was due") and test("Delivery ?active") and contains("Next due"))'
ctl key enter
ctl key enter
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Smoke jobs parent")))'

# Archived jobs stay out of the list (the archived toggle is checked in 62-job-card.sh).
ctl key 2
kata --workspace "$jb_dir" cron job delete "$jb_job" --expected-event-uid "$jb_event" --json >/dev/null
expect_tree "[data-id='main.columns.list.jobs.$jb_job']" '.count == 0'
ctl key 1
kata --workspace "$jb_dir" delete "$jb_uid" --force --confirm "DELETE smoke#$jb_short" --json >/dev/null
