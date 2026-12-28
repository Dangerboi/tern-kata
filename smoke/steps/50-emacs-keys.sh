# Tern delivers ctrl+n, ctrl+p, ctrl+v and alt+v to the Pane: the Emacs keys move and page the list. Own Project and Issues.
ek_dir="$tmp/emacs-keys-workspace"
mkdir -p "$ek_dir"
kata --workspace "$ek_dir" init --project emacs-keys --json >/dev/null
for title in first second third; do kata --workspace "$ek_dir" create "Emacs keys $title" --json >/dev/null; done

quit_app
printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$ek_dir" "$KATA_HOME" "$tmp" >"$tmp/ek-launch.ctl"
ctl --file "$tmp/ek-launch.ctl"
ek_rows="[data-id^='main.columns.list.issues.']"
expect_tree "$ek_rows" '.ok and .count == 3'
ctl key Home
expect_tree "$ek_rows" '.nodes[0]["aria-selected"] == "true"'
ctl key Ctrl+n
expect_tree "$ek_rows" '.nodes[1]["aria-selected"] == "true"'
ctl key Ctrl+p
expect_tree "$ek_rows" '.nodes[0]["aria-selected"] == "true"'
ctl key Ctrl+v
expect_tree "$ek_rows" '.nodes[-1]["aria-selected"] == "true"'
ctl key Alt+v
expect_tree "$ek_rows" '.nodes[0]["aria-selected"] == "true"'

quit_app
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke # a key typed before the Pane draws is dropped
