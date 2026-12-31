# Sourced by scripts/release.sh, scripts/dev-install.sh and smoke/ctl.sh (POSIX sh): what the plugin folder carries, and its version.

# The plugin folder every release archive carries; `tern plugin install <dir>` installs it. A require("./name") in a plugin file
# needs name.luau beside it, or the installed plugin would fail to load.
plugin_files="plugin.toml icon-kata.svg window.luau host.luau placement.luau releases.luau panecommands.luau reopen.luau waitingtext.luau waitingagents.luau programstates.luau widgets.luau workersummary.luau workerhold.luau workercard.luau snapshot.luau mounts.luau statepush.luau workermount.luau ui-worker.luau ui-worker.css issuemenu.luau menumount.luau ui-menu.luau ui-menu.css attachmentview.luau promptfile.luau questions.luau teamdrive.luau focusproject.luau sidebarmodel.luau waitingmodel.luau sidebarmount.luau ui-sidebar.luau ui-sidebar.css readyquestion.luau quickcreate.luau createmount.luau ui-create.luau ui-create.css issueref.luau pushqueue.luau pushread.luau panewatch.luau faceid.luau heldnotice.luau statepull.luau startedagents.luau"

plugin_version() { # plugin_version <path to a plugin.toml>
	sed -n 's/^version *= *"\(.*\)"/\1/p' "$1"
}

set_plugin_version() { # set_plugin_version <path to a plugin.toml> <version>
	sed -i "s/^version *=.*/version = \"$2\"/" "$1"
}
