# Shift+B turns kata's unblock notice (`notify_on_unblock`) on and off for an open Issue, and the detail's "When unblocked" fact
# follows: it is shown for an Issue with a blocked-by link, "Off" at first, "Tell <author>" once on. The write stores a JSON true, and
# turning it off removes the key. With it on, closing the last blocker makes kata's daemon send the author an inbox request.
# Own Issues; both stay in the Project.
quit_app
ub_dir="$tmp/workspace"
kata --as smoke-unblock --workspace "$ub_dir" create "Smoke unblock blocker" --body "Blocks the waiting Issue" --json >"$tmp/ub-blocker.json"
kata --as smoke-unblock --workspace "$ub_dir" create "Smoke unblock waiting" --body "Waits for the blocker" --json >"$tmp/ub-waiting.json"
ub_blocker=$(jq -r '.issue.short_id' "$tmp/ub-blocker.json")
ub_waiting=$(jq -r '.issue.uid' "$tmp/ub-waiting.json")
ub_waiting_short=$(jq -r '.issue.short_id' "$tmp/ub-waiting.json")
kata --as smoke-unblock --workspace "$ub_dir" edit "$ub_waiting_short" --blocked-by "$ub_blocker" --json >/dev/null
ub_fact="[data-id='main.columns.detail.viewport.content.properties.facts.right.when-unblocked.v']"
ub_flag() { kata --workspace "$ub_dir" show "$ub_waiting_short" --json | jq -r '.issue.metadata.notify_on_unblock // "absent"'; }
ub_inbox() { kata --workspace "$ub_dir" inbox --for smoke-unblock --json | jq -e --arg uid "$ub_waiting" '[.. | objects | select(.message? == "No open blockers remain.")] | length > 0' >/dev/null; }
printf 'ready\nrun "env -u KATA_SERVER -u KATA_AUTH_TOKEN -u KATA_INBOX_USER -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata --as smoke-unblock"\n' "$KATA_HOME" "$tmp" >"$tmp/ub-launch.ctl"
ctl --file "$tmp/ub-launch.ctl"
expect_tree "[data-id='main.columns.list.issues.$ub_waiting']" '.ok and .count == 1'
ctl click "[data-id='main.columns.list.issues.$ub_waiting']"
ctl key enter
expect_tree "$ub_fact" '.ok and .count == 1 and .nodes[0].text == "Off"'
[ "$(ub_flag)" = absent ]

ctl key B
expect_tree "$ub_fact" '.ok and .count == 1 and .nodes[0].text == "Tell smoke-unblock"'
[ "$(ub_flag)" = true ]

# Closing the blocker leaves the Issue with no open blocker: kata's due-notification sweep (every 30 s) sends the request.
kata --as smoke-unblock --workspace "$ub_dir" close "$ub_blocker" --done --message "Finished the blocker fixture and verified it by hand" --commit abc1234def56 --json >/dev/null
wait_for -t 40 ub_inbox

ctl key B
expect_tree "$ub_fact" '.ok and .count == 1 and .nodes[0].text == "Off"'
[ "$(ub_flag)" = absent ]
ctl key escape

# Later steps run the plain Pane, not the one started with --as smoke-unblock.
quit_app
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
