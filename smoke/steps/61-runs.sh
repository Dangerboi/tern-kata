# The Runs Page lists a run an executor observed with kata cron run observe: its status, job name, Issue, executor and summary.
# Enter shows the detail with the token counts. The since-you-last-looked mode (`n`) lists the runs ended since the mark above a
# Now line, `s` marks them seen, and the mode and mark survive a restart through seen.toml. Own Issue and job; it cleans up.
rn_dir="$tmp/workspace"
kata --workspace "$rn_dir" create "Smoke run Issue" --body "Issue of an observed run" --json >"$tmp/runs-issue.json"
rn_issue=$(jq -r '.issue.uid' "$tmp/runs-issue.json")
rn_short=$(jq -r '.issue.short_id' "$tmp/runs-issue.json")
cat >"$tmp/runs-job.json" <<'JSON'
{"name":"Smoke triage job","definition":{"version":1,"kind":"job","enabled":false,
 "trigger":{"kind":"manual"},"action":{"kind":"execute","prompt":"triage"},
 "issue":{"kind":"per-run","title":"Triage"},"overlap":"forbid","catchup":"skip","grace_seconds":60}}
JSON
kata --workspace "$rn_dir" cron job create --file "$tmp/runs-job.json" --json >"$tmp/runs-job-created.json"
rn_job=$(jq -r '.job.uid' "$tmp/runs-job-created.json")
rn_event=$(jq -r '.job.definition_event_uid' "$tmp/runs-job-created.json")
rn_run=01H5MK0000000000000000R001
cat >"$tmp/runs-observation.json" <<JSON
{"job_uid":"$rn_job","definition_event_uid":"$rn_event","issue_uid":"$rn_issue","executor_label":"smoke-laptop",
 "status":"succeeded","started_at":"2026-10-08T09:00:00Z","ended_at":"2026-10-08T09:01:35Z","expected_revision":0,
 "summary":{"version":1,"message":"triaged four items","input_tokens":1200,"output_tokens":340}}
JSON
kata --workspace "$rn_dir" cron run observe "$rn_run" --json-input "$tmp/runs-observation.json" --json >/dev/null

ctl key 3
expect_tree "[data-id='main.columns.list.runs.$rn_run']" '.ok and .count == 1 and (.nodes[0].text | contains("succeeded") and contains("Smoke triage job") and contains("Smoke run Issue") and contains("smoke-laptop") and contains("1m 35s") and contains("triaged four items"))'
ctl click "[data-id='main.columns.list.runs.$rn_run']"
ctl key enter
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Tokens in1200"))) and ([.nodes[].text] | any(. == "340"))'
ctl key escape

# The since-you-last-looked mode: never marked, so every ended run is new and sits above the Now line, newest first.
ctl key n
expect_tree "[data-id='main.columns.list.runs.now']" '.ok and .count == 1'
expect_tree "[data-id='main.columns.list.runs.$rn_run'], [data-id='main.columns.list.runs.now']" '.ok and .count == 2 and ([.nodes[] | select(.text == "Now")][0].rect[1]) > ([.nodes[] | select(.text != "Now")][0].rect[1])'
# s marks them seen: the mark is the newest end among the loaded runs.
ctl key s
expect_tree "[data-id='main.columns.list.runs.nothing-new']" '.ok and .count == 1 and (.nodes[0].text | contains("Nothing new since"))'
expect_tree "[data-id='main.columns.list.runs.$rn_run']" '.count == 0'
rn_seen="$XDG_CONFIG_HOME/tern-kata/seen.toml"
rn_seen_marked() { grep -qs 'timeline = true' "$rn_seen" && grep -qs '^ *seen = 2026-10-08T09:01:35Z' "$rn_seen"; }
wait_for rn_seen_marked
# A restart opens the Runs Page in the mode, with the mark kept.
ctl key q
expect_tree .sf-list '.count == 0'
ctl --file "$tmp/launch.ctl"
expect_tree "[data-id^='main.columns.list.issues.01']" '.ok and .count >= 3'
ctl key 3
expect_tree "[data-id='main.columns.list.runs.now']" '.ok and .count == 1'
expect_tree "[data-id='main.columns.list.runs.nothing-new']" '.ok and .count == 1 and (.nodes[0].text | contains("Nothing new since"))'
# n leaves the mode and the list of every run is back.
ctl key n
expect_tree "[data-id='main.columns.list.runs.now']" '.count == 0'
expect_tree "[data-id='main.columns.list.runs.$rn_run']" '.ok and .count == 1'
rm -f "$rn_seen"
ctl key 1
kata --workspace "$rn_dir" cron job delete "$rn_job" --expected-event-uid "$rn_event" --json >/dev/null
kata --workspace "$rn_dir" delete "$rn_issue" --force --confirm "DELETE smoke#$rn_short" --json >/dev/null
