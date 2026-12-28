# The Attention Page (6) lists the open Issues that need attention, across Projects, in kata's groups: a request kata holds for
# the Pane's Inbox address (seeded with `kata notify --to`) shows as a row under Requests, and `c` marks it handled. The Page bar
# count follows the rows while the Pane is open. The Pane runs as its own actor so the address is known.
quit_app
at_dir="$tmp/workspace"
# Earlier steps may leave Issues that already count (a needs-review label, a stuck signal) in other Projects of this daemon, so
# every count below is the baseline read here plus what this step adds.
at_base=$( { kata list --all --label needs-review --json
  kata list --all --meta work.attention=stuck --json
  kata list --all --meta work.attention=needs-human --json; } | jq -rs '[.[] | (.issues // [])[] | .uid] | unique | length')
# at_count_is N waits for the Page bar badge to read N, and for no badge at 0.
at_count_is() {
  if [ "$1" -eq 0 ]; then
    expect_tree "$at_count" '.ok and .count == 0'
  else
    expect_tree "$at_count" ".ok and .count == 1 and .nodes[0].text == \"$1\""
  fi
}
kata --workspace "$at_dir" create "Smoke attention Issue" --body "Issue with a request" --json >"$tmp/attention-issue.json"
at_issue=$(jq -r '.issue.uid' "$tmp/attention-issue.json")
at_short=$(jq -r '.issue.short_id' "$tmp/attention-issue.json")
printf 'ready\nrun "env -u KATA_SERVER -u KATA_AUTH_TOKEN -u KATA_INBOX_USER -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata --as smoke-attention"\n' "$KATA_HOME" "$tmp" >"$tmp/attention-launch.ctl"
ctl --file "$tmp/attention-launch.ctl"
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
at_bar="[data-id='main.topbar.left.pages.attention.label']"
at_count="[data-id='main.topbar.left.pages.attention.count']"
expect_tree "$at_bar" '.ok and .count == 1 and (.nodes[0].text | contains("Attention"))'
at_count_is "$at_base"
kata --as smoke-asker --workspace "$at_dir" notify "$at_short" --to smoke-attention --message "Please look at this Issue" --json >/dev/null
at_count_is $((at_base + 1))
ctl key 6
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and .count == 1 and (.nodes[0].text | contains("Smoke attention Issue") and contains("smoke-asker") and contains("Please look at this Issue"))'
expect_tree "[data-id='main.columns.list.attention']" '.ok and .count == 1'
expect_tree "[data-id='main.columns.list.issues']" '.count == 0'
ctl key 6
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.attention.$at_issue']"
kata inbox --for smoke-attention --all | grep -q "Smoke attention Issue"
ctl key c
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and .count == 0'
if kata inbox --for smoke-attention --all | grep -q "Smoke attention Issue"; then
  printf 'The cleared request is still in kata inbox\n' >&2
  return 1
fi
at_count_is "$at_base"
ctl key 1
quit_app
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke # a key typed before the Pane draws is dropped
