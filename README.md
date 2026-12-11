# tern-kata

Browse and edit [kata](https://katatracker.com/) Issues in a native [Tern](https://docs.stencil.so/tern/) Pane.

[Quick start](#quick-start) · [Install](#install) · [Features](#features) · [Keys](docs/guide/keys.md) · [Guides](docs/guide/README.md) · [FAQ](docs/guide/faq.md) · [Changelog](CHANGELOG.md)


https://github.com/user-attachments/assets/8f1d84a8-5111-403b-a7a7-9ab37f210fef


![tern-kata on the acme-shop Project: the Issues list with coloured priorities and dates, and "Add Apple Pay to checkout" open with its facts panel and a comment thread](docs/images/tern-kata.png)

## What is kata?

kata ([source](https://github.com/kenn-io/kata)) is an issue tracker built for coding agents and the people steering them. Agents create, claim, comment on and close Issues from its CLI while they work. A daemon on your machine keeps the Issues in a local SQLite database, so there is no hosted service, and your repo holds only a small `.kata.toml`. People follow the same work in kata's terminal UI, `kata tui`, or its web UI.

tern-kata shows that work in a Tern Pane drawn with Tern's own widgets instead of terminal text: Issue bodies render as Markdown, priorities and labels show as chips, rows, tabs and links take mouse clicks, and changes an agent makes show up as they happen. It is most useful when your agents already file and close work in kata; without agents it still works as a keyboard-driven issue tracker.

## Quick start

1. Install kata: `brew install kata` on macOS, `curl -fsSL https://katatracker.com/install.sh | bash` on Linux, or `irm https://katatracker.com/install.ps1 | iex` in PowerShell on Windows.
2. Install tern-kata with the one-liner for your OS in [Install](#install). If your Tern window and your Panes' shells run on different machines, read that section first.
3. In your repo, run `kata init --with-agents`. It binds the folder to a kata Project by writing `.kata.toml`, and adds committed guidance that tells coding agents in the repo to use kata.
4. Press `F9`, or run **Open tern-kata** from Tern's palette. The Pane opens in a split on the right, on that Project's Issues. Typing `tern-kata` in a Pane does the same.
5. Press `N` to create the first Issue, or ask your coding agent to file one: it appears in the list as soon as kata has it.

The keys to start with:

| Key | Does |
|---|---|
| `J`/`K` or `↓`/`↑` | Move through the list |
| `Enter` | Open the selected Issue's detail |
| `Esc` | Go back; from the list, open the Menu (Projects, views, Inbox) |
| `N` | New Issue |
| `C` | New comment, in the detail |
| `X` | Close the Issue |
| `/` | Search |
| `1`-`6` | Switch Page: Issues, Jobs, Runs, Workflows, Board, Attention |
| `?` | Every key of the current Page |
| `Q` | Quit |

The full list is in [Keys](docs/guide/keys.md). Outside a folder with a `.kata.toml`, tern-kata opens your Inbox beside the Menu, where you can pick a Project.

## Requirements

- kata v0.21.0 or newer. kata v0.21 upgrades its database to schema 43 on first start, and older kata binaries cannot open it afterwards; kata keeps a backup from before the upgrade, and PostgreSQL stores need `kata storage postgres migrate` with the daemon stopped.
- Tern 0.9.39 or newer. On an older Tern, `tern-kata` opens `kata tui` instead and says so.
- For the worker: [omp](https://github.com/can1357/oh-my-pi) on `PATH`. On Windows also [Git for Windows](https://gitforwindows.org/), whose `sh` runs workflow command steps. The Pane itself needs no Git Bash.

Some features need a newer kata. On an older one the rest of tern-kata works, and the feature says what it needs or falls back as below.

| Feature | Needs |
|---|---|
| [Attachments](docs/guide/attachments.md) | kata v0.23.0 and Docbank 0.16.0 |
| Turning [search by meaning](docs/guide/pages-and-board.md#turning-search-by-meaning-on) on from the Pane | a kata v0.23.0 daemon |
| [Dates](docs/guide/dates.md) with a time zone | kata v0.24 on every daemon sharing the data |
| Who deleted an Issue, when and why, in **Restore a deleted Issue** | kata v0.24 |
| A delete's reason kept on the delete itself | kata v0.25; older kata gets a `Deleted: <reason>` comment |
| [Run now](docs/guide/jobs.md#run-now) from any machine, [pausing a Project's cron](docs/guide/jobs.md#project-cron-pause), the Board's paged Closed column | kata v0.25 |
| Marking a stale run unknown (`Shift+X` on the Runs Page), a run's trigger, steps and cost | kata v0.26 |

## Install with an agent

In a Pane on the session host, give your coding agent this prompt:

```text
Install tern-kata by following the "Install with an agent" section of https://raw.githubusercontent.com/Dangerboi/tern-kata/main/README.md
```

Agents: follow these steps only when the user has asked you to install tern-kata.

1. Check that `kata` is on `PATH`. If it isn't, stop and tell the user that tern-kata requires kata, which they install themselves: https://katatracker.com/.
2. Run the install one-liner from [Install](#install) step 1 for this machine's OS.
3. Run `tern-kata --version`. If it isn't found, pass on the `PATH` instructions the install script printed.
4. If the script reported that `tern` is not on `PATH`, tell the user to run the plugin-only one-liner from [Install](#install) step 2 for the OS of the machine that shows the Tern window. Without the plugin, the Open tern-kata command, `F9` and kata links don't work.
5. Ask the user whether to add the rule below to your global rules file, the one you load in every repo. The links only work when your chat is shown in Tern with the window plugin installed. Copy the rule block exactly, and skip it if the file already contains it. For OMP the file is `~/.omp/agent/RULES.md`.

   ```markdown
   In a repo with a `.kata.toml`, write kata ticket references in chat replies as `[<id>](https://kata.invalid/<project>/<id>)`, with `<project>` the name in `.kata.toml`. The tern-kata window plugin opens them in tern-kata; Tern draws `kata://` links in chat as plain text. Everywhere else (files, commit messages, kata Issue text) write the bare id; those links only work inside Tern.
   ```

6. Ask the user whether to install the agent skills (`kata`, and `tern-kata` for recurring Issues, saved views and the worker). Run `npx skills add Dangerboi/tern-kata -g` only if they agree; it needs Node.js, and with only Bun installed `bunx` replaces `npx`.

## Install

1. On the **session host** (the machine whose shells run in your Panes), install kata, then tern-kata. On Linux or macOS:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/Dangerboi/tern-kata/main/install.sh | sh
   ```

   On Windows, in PowerShell:

   ```powershell
   irm https://raw.githubusercontent.com/Dangerboi/tern-kata/main/install.ps1 | iex
   ```

   They install the latest release to `~/.local/bin` (`%LOCALAPPDATA%\Programs\tern-kata` on Windows, added to your user `PATH`), verify its checksum, and also install the window plugin from the same release when `tern` is on `PATH` (a plugin you linked with `tern plugin link` is left as it is). The new binary then checks this machine as `tern-kata update` does and prints a warning when the kata daemon is older than tern-kata needs or can't be reached, or `worker.toml` won't load; the install goes ahead either way. Run in a terminal with `npx` (or `bunx`) available, they then offer to install the [agent skills](docs/guide/agents.md#agent-skills). Once the plugin is installed, the **Install tern-kata** palette command runs the same one-liner in a new Pane. `tern-kata --help` lists every subcommand and flag, and `tern-kata completion bash|zsh|fish` prints a completion script (`source <(tern-kata completion bash)`, or `tern-kata completion fish | source`).

   On Windows, the kata Pane, **Update tern-kata** and the palette's **Install tern-kata** Windows choice start PowerShell with `-NoProfile`, so a new kata Pane does not wait for your PowerShell profile. Your own shells and other Panes still load it.

   Alternatively, with Go 1.27+:

   ```sh
   CGO_ENABLED=0 go install github.com/Dangerboi/tern-kata/cmd/tern-kata@latest
   ```

   Go puts the binary in `~/go/bin` (`%USERPROFILE%\go\bin` on Windows); it must be on your shell's `PATH`.

2. On the **machine showing the Tern window**, install the window plugin from the release (needs `tern` on `PATH`; no binary, `PATH` or skills step). On Linux or macOS:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/Dangerboi/tern-kata/main/install.sh | TERN_KATA_PLUGIN_ONLY=1 sh
   ```

   On Windows, in PowerShell:

   ```powershell
   $env:TERN_KATA_PLUGIN_ONLY = '1'; irm https://raw.githubusercontent.com/Dangerboi/tern-kata/main/install.ps1 | iex
   ```

   Run the same line again to update the plugin. It fails when `tern` is not on `PATH`, and leaves a plugin you linked with `tern plugin link` as it is, saying so.

The window machine needs only the window plugin; kata and tern-kata run on the session host. For example, with a Tern window on Windows 11 and Panes on an Ubuntu host, install the window plugin on Windows and kata and tern-kata on Ubuntu. If the session host and the window are the same machine, do both steps on it.

```mermaid
flowchart LR
  subgraph window["Machine showing the Tern window"]
    plugin["window plugin: F9, palette commands, kata links"]
  end
  subgraph host["Session host: where your Panes' shells run"]
    pane["tern-kata Pane"] --> daemon["kata daemon"]
    agents["coding agents"] --> daemon
  end
  plugin -- "opens" --> pane
```

[How it works](docs/guide/pages-and-board.md#how-it-works) explains the three parts of the plugin.

## Features

### Issue list and detail

A Project's Issues nested under their parents, with priority, status, child counts and age, beside the selected Issue's detail: its Markdown body, its properties and the Comments, Events, Links and Attachments tabs. You edit from the Pane, and changes made anywhere, by you or an agent, show up live. The Menu switches between Projects and Collections (Inbox, Today, Upcoming, Deadlines, All Open, Logbook) and your saved views. See [Pages and the Board](docs/guide/pages-and-board.md#issues-page).

### Board

`5` or `B` shows a Project's Issues as cards in kata's four columns: Open, In progress, Needs attention and Closed. `<` and `>` move a card between columns as kata's web Board does, claiming, releasing or reopening the Issue. See [Board Page](docs/guide/pages-and-board.md#board-page).

![The acme-shop Board in kata's four columns, with "Add Apple Pay to checkout" selected and its blocker, parent and related Issue named on its card](docs/images/board.png)

### Agents on an Issue

`W` on an Issue opens the Agent card, which starts an interactive `omp` agent on that Issue in a split, a tab or the background, in the Issue's checkout or in a worktree of its own. The Agent badge on the Issue shows whether its agent is working, waiting for you, idle or exited, and `Shift+F9` jumps to the agent that is waiting. See [Agents](docs/guide/agents.md).

![The Agent card on an Issue](docs/images/agent-card.png)

### Everything else

| Key | Feature | Guide |
|---|---|---|
| `/`, `F`, `Ctrl+T` | Search by words or by meaning, filters, saved views | [Pages and the Board](docs/guide/pages-and-board.md#filters) |
| `2` | Jobs: a Project's Cron jobs, made and edited in the Job card | [Jobs](docs/guide/jobs.md) |
| `3` | Runs: what jobs ran, held runs, their sessions | [Runs](docs/guide/runs.md) |
| `4` | Workflows: kata workflows and their steps, edited as a form | [Workflows](docs/guide/workflows.md) |
| `6` or `Shift+T` | Attention: the Issues that need you, in every Project | [Attention Page](docs/guide/pages-and-board.md#attention-page) |
| `Shift+W` on Jobs | The worker: runs kata's agent prompt jobs and workflows through omp on your machine | [The worker](docs/guide/worker.md) |
| `@` | Attachments: screenshots, logs and other files on an Issue | [Attachments](docs/guide/attachments.md) |
| `D` | Scheduled date and deadline | [Dates](docs/guide/dates.md) |
| `Shift+O` | Recurring Issues | [Recurring Issues](docs/guide/recur.md) |
| `Shift+M` | Move an Issue to another Project | [Moving an Issue](docs/guide/pages-and-board.md#moving-an-issue) |
| `Shift+X`, `U` | Delete an Issue, and restore it | [Deleting and restoring](docs/guide/pages-and-board.md#deleting-and-restoring-an-issue) |
| `U` | Undo the last 20 changes the Pane made | [Undo](docs/guide/kata-tui.md#undo) |
| `Shift+C`, `Shift+D`, `Shift+K`, `Shift+F` | API tokens, daemons, config files, federation | [Lettered Pages](docs/guide/pages-and-board.md#lettered-pages) |
| | kata links in agents' chat replies open the Issue in tern-kata | [Clickable ticket links](docs/guide/agents.md#clickable-ticket-links-from-agents) |

tern-kata also takes `kata tui`'s keys where the two overlap; see [Compared with `kata tui`](docs/guide/kata-tui.md).

## Updating

Run **Update tern-kata** from Tern's palette, or `tern-kata update` on the session host. Both install the latest release's binary and window plugin; the palette command also updates the plugin on the machine showing the Tern window when that is another machine. Reopen open Panes to run the new version. The window plugin checks for a new release every hour and says when one is out. See [Updating](docs/guide/updating.md) for what each step checks, the release check and the version notices in the Pane.

## Guides

The [guide index](docs/guide/README.md) lists every page:

- [Keys](docs/guide/keys.md), [Pages and the Board](docs/guide/pages-and-board.md), [Jobs](docs/guide/jobs.md), [Runs](docs/guide/runs.md), [Workflows](docs/guide/workflows.md)
- [The worker](docs/guide/worker.md) and its [reference](docs/guide/worker-reference.md)
- [Attachments](docs/guide/attachments.md), [Recurring Issues](docs/guide/recur.md), [Views from a shell](docs/guide/views.md), [Dates](docs/guide/dates.md)
- [Agents](docs/guide/agents.md), [Compared with `kata tui`](docs/guide/kata-tui.md), [Updating](docs/guide/updating.md), [FAQ](docs/guide/faq.md), [Development](docs/guide/development.md)

## Credits

- [herdr-kata](https://github.com/salmonumbrella/herdr-kata) inspired the worker. [ADRs 0002 to 0012](docs/adr) record which of its adapter decisions tern-kata adopted, adapted or rejected.
- [kata](https://github.com/kenn-io/kata) is the issue tracker, [Docbank](https://github.com/kenn-io/docbank) keeps its attachments, [Tern](https://docs.stencil.so/tern/) hosts the Pane, and [omp](https://github.com/can1357/oh-my-pi) runs the agents.

## License

MIT. See [LICENSE](LICENSE).
