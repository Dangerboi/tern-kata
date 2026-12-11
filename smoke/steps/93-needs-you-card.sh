# The Pane puts the Attention Page's Issues that wait on a person on Tern's needs-you card (an OSC 7501 blocked report, kind
# question): a request for its Inbox address shows as a question card naming the Issue updated last, also while the Pane is in
# another tab; marking the request handled takes it off the card, an Issue that only needs review never shows, and quitting
# the Pane removes its card. Earlier steps can leave stuck or needs-human Issues on this daemon, which count too, so each check
# looks for this step's own words on the Pane's card, not for the card's absence. The Pane runs as its own actor so the
# address is known.
quit_app
nd_dir="$tmp/workspace"
kata --workspace "$nd_dir" create "Smoke needs-you Issue" --body "Issue with a request" --json >"$tmp/needs-issue.json"
nd_short=$(jq -r '.issue.short_id' "$tmp/needs-issue.json")
printf 'ready\nrun "env -u KATA_SERVER -u KATA_AUTH_TOKEN -u KATA_INBOX_USER -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata --as smoke-needs"\n' "$KATA_HOME" "$tmp" >"$tmp/needs-launch.ctl"
ctl --file "$tmp/needs-launch.ctl"
nd_pane=$(ctl state | jq -r '.focused.id')
# nd_card <jq test> polls ctl state until the test holds for the Pane's card, null when the Pane has none.
nd_card_is() {
  ctl state | jq -e --argjson pane "$nd_pane" "[.needs.items[] | select(.pane == \$pane)] | (if length == 0 then null else .[0] end) | $1" >/dev/null
}
nd_card() { wait_for nd_card_is "$1"; }
kata --as smoke-asker --workspace "$nd_dir" notify "$nd_short" --to smoke-needs --message "Approve the nightly deploy" --json >/dev/null
nd_card '. != null and .type == "questions" and (.title | contains("Approve the nightly deploy"))'
# In another tab the card stays, out of sight.
ctl tab new >/dev/null
nd_card '. != null and .in_sight == false and (.title | contains("Approve the nightly deploy"))'
ctl tab close >/dev/null
expect_tree "[data-id^='main.columns.']" '.ok and .count > 0'
# Marking it handled on the Attention Page takes it off the card.
nd_row="[data-id='main.columns.list.attention.$(jq -r '.issue.uid' "$tmp/needs-issue.json")']"
ctl key 6
expect_tree "$nd_row" '.ok and .count == 1'
ctl click "$nd_row"
expect_tree "$nd_row" '.ok and (.nodes[0].class | contains("selected"))'
ctl key c
nd_card '. == null or (.title | contains("Approve the nightly deploy") | not)'
# An Issue that only needs review is on the Page but never on the card, though it is the newest.
kata --workspace "$nd_dir" create "Smoke needs-you review" --body "A result to check" --label needs-review --json >"$tmp/needs-review.json"
nd_review=$(jq -r '.issue.uid' "$tmp/needs-review.json")
expect_tree "[data-id='main.columns.list.attention.$nd_review']" '.ok and .count == 1'
nd_card '. == null or (.title | contains("Smoke needs-you review") | not)'
# A second request brings the card back; quitting the Pane removes it.
kata --as smoke-asker --workspace "$nd_dir" notify "$nd_short" --to smoke-needs --message "One more question" --json >/dev/null
nd_card '. != null and (.title | contains("One more question"))'
kata --workspace "$nd_dir" close "$nd_short" --wontfix --message "The needs-you card smoke step closes its own Issue once its checks are done." --json >/dev/null
kata --workspace "$nd_dir" close "$(jq -r '.issue.short_id' "$tmp/needs-review.json")" --wontfix --message "The needs-you card smoke step closes its own Issue once its checks are done." --json >/dev/null
ctl key 1
quit_app
nd_card '. == null'
ctl --file "$tmp/launch.ctl"
