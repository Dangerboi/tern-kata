# The Credentials Page (C) lists the daemon's API tokens as kata redacts them. n makes a token and x then y revokes it; esc returns.
# Own token; it revokes it.
ctl key C
# n opens the Token card: it makes a token whose secret goes to a new owner-only file and is never drawn; the card names the file and
# the token's id, and the list shows the token after it.
pane_token_file="$tmp/pane-token.secret"
ctl key n
expect_tree "[data-id='layer.token.file']" '.count == 1'
ctl key Tab
ctl type '"Smoke pane token"'
for _ in 1 2 3 4 5 6; do ctl key Tab; done
ctl type "$(jq -Rn --arg path "$pane_token_file" '$path')"
ctl key enter
expect_tree "[data-id='layer.token.file']" '.ok and (.nodes[0].text | startswith("The secret is in ") and contains("'"$pane_token_file"'") and (contains("kata_") | not))'
test -s "$pane_token_file"
[[ "$(stat -c %a "$pane_token_file")" == 600 ]]
pane_token_id=$(kata tokens list --json | jq -r '[.tokens[] | select(.name == "Smoke pane token")][0].id')
ctl key escape
expect_tree "[data-id='main.columns.list.credentials.$pane_token_id.properties.state.v']" '.ok and (.nodes[0].text == "live")'
expect_tree "[data-id='main.columns.list.credentials.$pane_token_id.properties.name.v']" '.ok and (.nodes[0].text == "Smoke pane token")'
ctl key x
expect_tree "[data-id='layer.revoke.foot.question']" '.ok and .nodes[0].text == "Revoke token '"$pane_token_id"'?"'
expect_tree "[data-id='layer.revoke.consequence']" '.ok and (.nodes[0].text | contains("Smoke pane token") and contains("This cannot be undone."))'
ctl key y
expect_tree "[data-id='layer.revoke']" '.count == 0'
expect_tree "[data-id='main.columns.list.credentials.$pane_token_id.properties.state.v']" '.ok and (.nodes[0].text == "revoked")'
ctl key escape
expect_tree "[data-id='main.columns.list.issues']" '.count == 1'
