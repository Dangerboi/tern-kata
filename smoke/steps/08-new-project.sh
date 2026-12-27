# An unbound directory's sidebar ends with a New Project row that opens a one-field form, started with the directory's name.
np_heading="[data-id='main.topbar.left.heading']"
np_form="[data-id='layer.project']"
np_input="[data-id='layer.project.input']"
np_sidebar_rows="[data-id^='main.columns.collections.']"
np_issue_rows="[data-id^='main.columns.list.issues.01']"
np_launch() { # run kata in directory $1 from an idle shell
  printf 'ready\nrun "(cd %s && env -u KATA_SERVER -u KATA_AUTH_TOKEN -u TMUX -u STY -u ZELLIJ -u TERN_TSP KATA_HOME=%s %s/tern-kata)"\n' "$1" "$KATA_HOME" "$tmp" >"$tmp/np-launch.ctl"
  ctl --file "$tmp/np-launch.ctl"
}

# The click opens the form; enter on the directory's name makes kata create the Project, the directory is bound to it, and the sidebar goes.
quit_app
mkdir -p "$tmp/np-unbound"
np_launch "$tmp/np-unbound"
expect_tree "[data-id='main.columns.collections']" '.ok and .count == 1'
ctl click "[data-id='main.columns.collections.back']"
expect_tree "$np_sidebar_rows" '.ok and .nodes[-1].text == "New Project"'
ctl click "[data-id='main.columns.collections.new-project']"
expect_tree "$np_form" '.ok and .count == 1'
expect_tree "$np_input" '.ok and (.nodes[0].text | startswith("np-unbound"))'
ctl key enter
expect_tree "$np_heading" '.ok and .nodes[0].text == "np-unbound"'
expect_tree "[data-id='main.columns.collections']" '.ok and .count == 0'
expect_tree "$np_form" '.ok and .count == 0'
grep -qx 'name = "np-unbound"' "$tmp/np-unbound/.kata.toml"
grep -qx '.kata.local.toml' "$tmp/np-unbound/.gitignore"
kata --workspace "$tmp/np-unbound" create "Created after New Project" --json >/dev/null
expect_tree "$np_issue_rows" '.ok and .count == 1 and (.nodes[0].text | contains("Created after New Project"))'

# Restore the bound Project and remove this step's fixture.
quit_app
kata projects remove np-unbound --force --json >/dev/null
ctl --file "$tmp/launch.ctl"
ctl plugins expect smoke
