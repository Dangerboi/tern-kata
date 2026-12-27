# M on the selected Issue opens the Move card: the list of other Projects takes a typed filter, enter previews the move with
# kata's dry run (it names the Project, not the new id) and enter again moves. A toast then names the new project#id with an Open
# button, and clicking the button opens the Issue in its new Project. Own Issue and Project; it deletes the Issue. Move an Inbox Issue the same
# way by designating the Inbox Project first: that takes a raw project-metadata request, which the kata CLI does not send, so
# this step moves a Project Issue and leaves the Inbox Collection to the driver tests.
mv_dir="$tmp/workspace"
kata projects create move-target --json >"$tmp/move-target.json"
kata --workspace "$mv_dir" create "Smoke move Issue" --body "Moves to another Project" --json >"$tmp/move-issue.json"
mv_uid=$(jq -r '.issue.uid' "$tmp/move-issue.json")
mv_row="[data-id='main.columns.list.issues.$mv_uid']"
expect_tree "$mv_row" '.ok and .count == 1'
ctl click "$mv_row"
expect_tree "$mv_row" '.ok and .nodes[0]["aria-selected"] == "true"'

ctl key M
expect_tree "[data-id='layer.move']" '.ok and .count == 1'
ctl type '"move-t"'
ctl key enter
expect_tree "[data-id='layer.move.preview']" '.ok and .count == 1 and (.nodes[0].text | contains("moves to move-target and gets a new id there."))'

ctl key enter
expect_tree "[data-id='layer.move']" '.ok and .count == 0'
expect_tree ".toast" '.ok and .count == 1 and (.nodes[0].text | test("^Moved #[a-z0-9]+ to move-target#[a-z0-9]+\\.Open$"))'
expect_tree "[data-id\$='.notice']" '.ok and .count == 0'
expect_tree "$mv_row" '.ok and .count == 0'

# The toast's Open button opens the Issue in its new Project.
mv_ref=$(ctl tree ".toast" | jq -er '.nodes[0].text | capture("(?<ref>move-target#[a-z0-9]+)").ref')
ctl click "button.toast-act"
expect_tree "[data-id='main.topbar.left.heading']" '.ok and (.nodes[0].text | contains("move-target"))'
expect_tree "[data-id^='main.columns.detail']" '.ok and ([.nodes[].text] | any(contains("Smoke move Issue")))'

kata delete "$mv_ref" --force --confirm "DELETE $mv_ref" --json >/dev/null
quit_app
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
