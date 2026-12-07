# The Attention Page (6) lists the open Issues that need attention, across Projects, in kata's groups: a request kata holds for
# the Pane's Inbox address (seeded with `kata notify --to`) shows as a row under Requests, an Issue with `work.attention stuck`
# under Stuck and one labelled needs-review under Needs review. Enter opens a row's Issue on the Issues Page, and `c` marks it
# handled. The Page bar count follows the rows while the Pane is open. The Pane runs as its own actor so the address is known.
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
# Earlier steps can leave other Issues needing attention: select this step's row before opening it.
ctl click "[data-id='main.columns.list.attention.$at_issue']"
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and (.nodes[0].class | contains("selected"))'
ctl key enter
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | (.text // "")] | any(contains("Smoke attention Issue")))'
# A double click on a request card that is not selected does what selecting it and pressing Enter does: its Issue opens on
# the Issues Page with the keys in its detail. Own second Issue and request.
kata --workspace "$at_dir" create "Zebra quartz lantern" --body "Unrelated second body" --json >"$tmp/attention-second.json"
at_second=$(jq -r '.issue.uid' "$tmp/attention-second.json")
at_second_short=$(jq -r '.issue.short_id' "$tmp/attention-second.json")
kata --as smoke-asker --workspace "$at_dir" notify "$at_second_short" --to smoke-attention --message "Second request" --json >/dev/null
ctl key 6
expect_tree "[data-id='main.columns.list.attention.$at_second']" '.ok and .count == 1'
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.attention.$at_issue']"
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and (.nodes[0].class | contains("selected"))'
expect_tree "[data-id='main.columns.list.issues']" '.count == 0'
ctl dblclick "[data-id='main.columns.list.attention.$at_second']"
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | (.text // "")] | any(contains("Zebra quartz lantern")))'
hint_expect_mode detail
ctl key 6
expect_tree "[data-id='main.columns.list.attention.$at_second']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.attention.$at_second']"
ctl key c
expect_tree "[data-id='main.columns.list.attention.$at_second']" '.ok and .count == 0'
kata --workspace "$at_dir" delete "$at_second" --force --confirm "DELETE smoke#$at_second_short" --json >/dev/null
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
# A request naming a comment opens the Issue on that comment, so R answers it and the answer clears the request.
at_comment=$(kata --as smoke-asker --workspace "$at_dir" comment "$at_short" -m "Which option do you pick?" --json | jq -r '.comment.uid')
at_handle=$(kata --workspace "$at_dir" show "$at_short" --json | jq -r --arg uid "$at_comment" '.comments[] | select(.uid == $uid) | .handle')
kata --as smoke-asker --workspace "$at_dir" notify "$at_short" --to smoke-attention --re "$at_handle" --message "Answer this comment" --json >/dev/null
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and .count == 1 and (.nodes[0].text | contains("Answer this comment") and contains("on a comment"))'
at_count_is $((at_base + 1))
ctl click "[data-id='main.columns.list.attention.$at_issue']"
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and (.nodes[0].class | contains("selected"))'
ctl key enter
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[] | (.text // "")] | any(contains("Which option do you pick?")))'
ctl key R
expect_tree "[data-id='layer.editor.input']" '.ok and .count == 1'
ctl type '"I pick the second option"'
ctl key Ctrl+o
expect_tree "[data-id='layer.editor']" '.ok and .count == 0'
ctl key 6
expect_tree "[data-id='main.columns.list.attention.$at_issue']" '.ok and .count == 0'
at_count_is "$at_base"
# An Issue with a stuck signal lists under Stuck with its message, and one labelled needs-review under Needs review; `c` clears
# the signal and the label, with no change to the owner.
kata --workspace "$at_dir" create "Smoke stuck Issue" --body "An agent stopped here" --json >"$tmp/attention-stuck.json"
at_stuck=$(jq -r '.issue.uid' "$tmp/attention-stuck.json")
at_stuck_short=$(jq -r '.issue.short_id' "$tmp/attention-stuck.json")
kata --workspace "$at_dir" meta set "$at_stuck_short" work.attention stuck --json >/dev/null
kata --workspace "$at_dir" meta set "$at_stuck_short" work.attention_msg "CI is red" --json >/dev/null
kata --workspace "$at_dir" create "Smoke review Issue" --body "A result to check" --label needs-review --json >"$tmp/attention-review.json"
at_review=$(jq -r '.issue.uid' "$tmp/attention-review.json")
at_count_is $((at_base + 2))
ctl key 6
expect_tree "[data-id='main.columns.list.attention.group-stuck']" '.ok and .count == 1 and (.nodes[0].text | contains("Stuck"))'
expect_tree "[data-id='main.columns.list.attention.group-needs-review']" '.ok and .count == 1 and (.nodes[0].text | contains("Needs review"))'
expect_tree "[data-id='main.columns.list.attention.$at_stuck']" '.ok and .count == 1 and (.nodes[0].text | contains("Smoke stuck Issue") and contains("Stuck: CI is red"))'
expect_tree "[data-id='main.columns.list.attention.$at_review']" '.ok and .count == 1 and (.nodes[0].text | contains("Smoke review Issue") and contains("Needs review"))'
ctl click "[data-id='main.columns.list.attention.$at_stuck']"
ctl key c
expect_tree "[data-id='main.columns.list.attention.$at_stuck']" '.ok and .count == 0'
kata --workspace "$at_dir" show "$at_stuck_short" --json | jq -e '(.issue.metadata["work.attention"] // null) == null and (.issue.metadata["work.attention_msg"] // null) == null' >/dev/null
ctl click "[data-id='main.columns.list.attention.$at_review']"
ctl key c
expect_tree "[data-id='main.columns.list.attention.$at_review']" '.ok and .count == 0'
kata --workspace "$at_dir" show "$at_review" --json | jq -e '.issue.labels | index("needs-review") | not' >/dev/null
at_count_is "$at_base"
ctl key 1
quit_app
ctl --file "$tmp/launch.ctl"
