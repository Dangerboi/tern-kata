---
type: Reference
title: FAQ
description: Answers to common questions about installing and using tern-kata.
generated: { by: codex/gpt-6.1-terra, at: "2026-12-19T18:50:45Z" }
---

# FAQ

## Questions

### What do I need installed?

kata v0.21.0 or newer and Tern 0.9.55 or newer. For the worker, also omp, and on Windows Git for Windows. kata v0.21 upgrades its database to schema 43 on first start, and older kata binaries cannot open it afterwards; kata keeps a backup from before the upgrade, and PostgreSQL stores need `kata storage postgres migrate` with the daemon stopped. See [Install](../../README.md#install).

### Which machine gets which part?

kata and tern-kata go on the session host, the machine whose shells run in your Panes. The window machine, the one showing the Tern window, needs only the window plugin. If both are one machine, install everything there.

### What does tern-kata open in a directory with no `.kata.toml`?

Inbox beside the Menu sidebar. A directory is bound to a Project when it, or a parent up to the enclosing git root, contains a `.kata.toml`, which `kata init` creates. See [How it works](pages-and-board.md#how-it-works).

### Why does the Board, Jobs, Runs or Workflows Page say it needs a Project?

Those Pages act on the Pane's Project: the current Project Collection, else the workspace's Binding. With neither, the Page says so and opens the Menu's Projects list. See [The Page bar](pages-and-board.md#the-page-bar).

### The Pane says a Project "is not set up on this daemon". What now?

The folder is bound by its `.kata.toml` to a Project the daemon doesn't know. The message names that Project, or the alias kata matched (`Alias "…"`), and adds kata's hint. Follow the hint, or switch to the daemon that holds the Project on the Daemons Page (`Shift+D`).

### Why did moving a card claim or release my Issue?

The Board's columns are kata's own: In progress is an Issue with a live claim, so `>` from Open claims it for you and `<` back to Open releases it. Moving a card out of Needs attention also clears the signals that put it there. A card moved into Closed opens the Close card, and no card moves into Needs attention. See [Moving around and moving cards](pages-and-board.md#moving-around-and-moving-cards).

### What happened to the Lanes and the Lanes card?

The Board now uses kata's four columns (Open, In progress, Needs attention, Closed), so the Lane list, the Lanes card, `lanes.toml`, custom card order and Lane colours are gone. An existing `lanes.toml` or `tern.lanes` metadata is left where it is and no longer read; delete it when you like.

### Where does the worker's configuration live, and how do I create it?

In `worker.toml` in tern-kata's config folder. Press `Shift+W` on the Jobs Page and choose **Set up** (or **Serve this Project** for a further Project), or run `tern-kata worker init` in a directory bound to a Project and `tern-kata worker add` in each other Project's directory. See [Set it up](worker.md#set-it-up).

### I added a Project (or edited `worker.toml`) and nothing changed. Why?

A running worker reads `worker.toml` only at start. Answer the Worker card's restart choice, or run `tern-kata worker stop`; the plugin then starts a fresh worker. See [Restarting and stopping](worker.md#restarting-and-stopping).

### Is it safe to list a Project in `worker.toml`?

Only if you trust everyone who can write jobs in it. They can run prompts on your machine as your user, and commands too in a Project with `commands = true`, unattended, in the checkout the job names. A job can use only the secrets its Project lists in `secrets`. There is no sandbox. See [Trust](worker.md#trust).

### No worker runs. Why?

The host half starts the worker when `worker.toml` exists, inside Tern's session daemon. With Tern not running, no worker starts; a worker that was already running keeps running after `tern daemon stop`, until `tern-kata worker stop` stops it. A `worker.manual` file beside `worker.toml` turns supervision off; `S` on the Worker card (`Shift+W` on the Jobs Page) shows and changes that. `tern-kata worker doctor` checks the setup, and the Jobs Page says whether this machine's worker serves the Project. See [Supervision](worker.md#supervision).

### A run is stuck as `unknown` or `held`. What do I do?

The worker could not prove what the agent did, and never sends the prompt again by itself. `tern-kata worker status` shows the reason and how to settle it: resume it in its omp session, or abandon it. See [Recovery and held runs](worker-reference.md#recovery-and-held-runs).

### Why does `Shift+R` or `U` on the Jobs or Runs Page refuse?

The refusal's reason comes from the worker: no worker runs on this machine, it does not serve the Project, another machine holds the Project's lease, the Project has no free slot, or the run is not held. See [Run now](jobs.md#run-now) and [Runs of this machine](runs.md#runs-of-this-machine).

### Why do kata links show as plain text in chat?

Tern draws `kata://` links as plain text, so agents write `https://kata.invalid/...` links, which the window plugin intercepts. Add the rule from [Agents](agents.md#clickable-ticket-links-from-agents) to your agent's global rules.

### How do I update tern-kata?

Run **Update tern-kata** from the palette, or `tern-kata update` on the session host. Both swap in the latest release's binary, bring this machine's window plugin along and give a supervised Worker an idle stop; the palette command also reinstalls the plugin on the machine showing the Tern window. See [Updating](updating.md).

### Can an agent see an Attachment I added on another machine?

Yes. Attachments are stored by kata in Docbank, not on your machine, so any agent that can reach the daemon can download one with `kata docbank attachments get`. Only an old key (`tern-kata.attachment.<name>`, or from 0.3 `attachment.<name>`, holding `{host, path}`) still names a host and path; `tern-kata migrate-attachments` moves those. See [Attachments](attachments.md).

### The Pane cannot find my local kata daemon, and its storage is PostgreSQL. Why?

Check the storage DSN. When it uses routing options (the `host`, `port`, `dbname`, `service` or `servicefile` query options, or `PG*` environment variables filling in missing parts), discovery fails because the lean kata client cannot resolve them. Set `KATA_SERVER` to the address `kata daemon locate` prints.

### How do I point the Pane at a Unix socket?

`KATA_SERVER=unix:///abs/path`, or `[server].url` in `.kata.local.toml`, selects that Unix socket, and `KATA_AUTH_TOKEN_FILE` works with it. A socket that does not exist fails the connection: the Pane neither falls back to another daemon nor starts one.
