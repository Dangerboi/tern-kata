---
name: tern-kata
description: "The tern-kata command line, for what kata alone doesn't do: recurring Issues in words (`recur`), saved views (`views`), the agents tern-kata started (`start`, `stop`, `agents`, `message`, `team`, `worktree remove`), a run through a Project's ready Issues (`crunch`), the user's worker (`run`, `worker status`, held runs, setup when asked), migrating old tern-kata attachments, and `update`. Never stop, edit or reconfigure the user's worker unasked."
---

`tern-kata --help` lists every subcommand and flag. Issue work itself (create, claim, comment, close, attachments, job definitions) is kata's: see the `kata` skill.

- The commands need the `tern-kata` binary on `PATH` (`command -v tern-kata`; PowerShell: `Get-Command tern-kata`). When it is missing, tell the user and point them to https://github.com/Dangerboi/tern-kata#install; for recurrences kata's own `kata schedule <ref> <date> --repeat '<RRULE>'` works without it.
- A refusal exits 1 with the reason on stderr.
- `--as` defaults to `$KATA_AUTHOR`, `$USER`, then `git config user.name`. An empty `--as` is refused, so never pass `--as "$VAR"` when the variable may be unset.
- Leave the Pane's cards (Recurrence `Shift+O`, View, Job, Worker, Crunch) and `kata ui` to people.

## Recur

```bash
tern-kata recur <ref>                                   # the schedule in words and the next Occurrence, or that it doesn't recur
tern-kata recur <ref> --frequency weekly --on mon,thu   # make it recur, or change its schedule
tern-kata recur <ref> --rule 'FREQ=WEEKLY;BYDAY=MO'     # a raw RRULE instead
tern-kata recur <ref> --stop                            # existing Occurrences stay
```

- Run it from a checkout of the Issue's own Project.
- Start defaults to the Issue's scheduled date, else today; the zone to this machine's, else UTC; weekly without `--on` falls on the start date's weekday.
- Closing an Occurrence `--done` creates the next; any other close stalls the series.
- A schedule someone changed meanwhile is not overwritten: it prints the current one and exits 1. A stopped Recurrence can't be restarted on the same Issue.

## Views

```bash
tern-kata views                                   # Collections by key, then saved views
tern-kata views show today --json                 # the Issues of a Collection or saved view, grouped as the Pane groups them
tern-kata views add "Work bugs" --base project:Work --status open --label bug   # --replace saves over a name
tern-kata views rm "Work bugs"                    # deletes without asking
```

- Prefer `--json` when you read the result: an array of groups `{id, title, issues: [...]}`; unset fields are `null`, dates `YYYY-MM-DD` in this machine's zone.
- `@me` as owner means the `--as` actor. Names match ignoring case; a name that is no view exits 2 and lists the names.
- Saved views live in `views.toml` on this machine only. Add or remove them only when the user asks.

## Agents and teams

```bash
tern-kata agents [--issue <ref>]                     # running agents on every host: Issue, name, host, daemon, state, address, BRANCH
tern-kata message <address|ref> -m <text>            # one agent, or every agent on that Issue
tern-kata message <address|ref> -m <text> --re c:abc123   # ask it to answer that comment
tern-kata team <ref> [--json]                        # the team on a parent Issue (this host's agents only)
tern-kata team start <ref> [--limit N] [--no-worktrees] [--background|--split|--tab] [--json]   # start a team: coordinator, then its children
tern-kata team pause <ref> [--json]                  # stop starting children; running ones go on
tern-kata team resume <ref> [--json]                 # start children again, at once
tern-kata team drive [--daemon <name>]                # one drive of every team with no Pane: start next children, end, clean up
tern-kata snapshot --json [<folder>...]                # each folder's Binding, its Project's ready Issues (at most 20, with the total) and this host's running agents with their Issue refs, as JSON; the Kata sidebar reads it
tern-kata start <ref> [--background|--split|--tab] [--worktree] [--daemon <name>] [--json]   # start an agent on an Issue
tern-kata stop <ref|block> [--hand-off] [--json]     # stop an agent of this host, by Issue or block
tern-kata worktree remove <ref> [--json]             # remove the Issue's worktree on this host
```

- `start` is the Agent card's `S`/`T`/`G` (Shift with `--worktree`) from a shell: the Gateway writes the prompt, makes or finds the Issue worktree, launches through `tern` and records the agent, so `agents`, `message` and every Pane see it. Use it instead of `tern split`, which launches an agent the mapping never hears of.
- The default is the background; `--split` needs `TERN_PANE` (it splits right of that block) and is refused without it. The agent runs in the checkout agent.toml names, not the working directory.
- `team start` is the card's **Start a team…**: the coordinator goes in the background by default (`--split` needs `TERN_PANE`), `--limit` is 1 to 8 (default 2), and children work in a worktree each unless `--no-worktrees`. It then drives the queue once and prints what it started, with a `Note: ` line for what went wrong in that drive, so the first child is already running when it returns. It is refused for a closed Issue, a team already on it, or no open child in its Project, with one line and exit 1. `pause` and `resume` write the state they name (a repeat is no error); a team that is stopping or ending is refused. `--json` prints the team as `team <ref> --json` does: `ParentRef`, `State`, `Limit`, `Coordinator`, `Worktree`, `Children[{Ref, State, Address, Branch}]`, and `Note` when something went wrong beside a write or no daemon answered.
- `team drive` is what the plugin's host half runs every poll; run it by hand to move a team now. It prints a line per agent started, a `Note: ` line for what went wrong beside it (a child Tern may put to sleep), nothing when idle, and exits 1 with one line on a failure. It starts children only under the team's recorded actor and in agent.toml's or worker.toml's checkout.
- A closed Issue, an Issue with no checkout and an unknown ref print one line and exit 1. A second `start` on the same Issue starts a second agent.
- `stop` is the card's `X`: it closes the agent's block and drops its entry. `<ref>` must have exactly one running agent here (several are refused with their blocks listed; stop one by block id, which `tern ls` lists (`tern ls --window` for another window)). It hands nothing off by default; `--hand-off` then sets `work.attention` and swaps `ready-for-agent` for `ready-for-human` on an open Issue. An agent of another host or one that exited is refused.
- `worktree remove` never forces a tree with changes and keeps an unmerged branch (the output says so); it is refused while an agent runs in the worktree or when the Issue has none here.

- The receiver clears a `--re` request by answering the comment with `kata comment <ref> --reply` (or `--confirm`, `--refute`, `--supersede`).
- `message` never overwrites an unread message: it names that agent and exits 1.
- A message to an agent on another host needs kata's identity mode (`[auth] require_token_identity`) and a sender the agent accepts; otherwise it is refused with the reason.
- BRANCH is the agent's Issue worktree branch, `-` in the shared checkout.

## Crunch

A Crunch run has a lead agent work through the ready Issues of the folder's Project, or the one `--project` names, each by a subagent on its own branch. Start, resume or stop one only when the user asks: it claims many Issues and spends model usage.

```bash
tern-kata crunch --dry-run [flags]       # order, what waits and what is left out, with reasons; starts nothing
tern-kata crunch [--project NAME] [--label L] [--priority P0-P4 | --all] [--limit N] [--parallel N] [--verify] [--full-agents] [--pr] [--merge] [--tab|--split|--background]
tern-kata crunch                         # on a paused run: resume it with its own flags
tern-kata crunch status [--json]         # {run, plan}: state, why it is paused, Issues by stage, what waits for what
tern-kata crunch pause                   # start nothing more; subagents at work finish
tern-kata crunch stop                    # the same, then end with a summary on the run's Issue
```

- `--pr` pushes each finished branch and opens its pull request; `--merge` does that too and merges them once their checks and reviews allow. Both write to GitHub: use them only when the user asks for it.
- `--full-agents` works each Issue with an agent in a terminal of its own, which uses more memory. A pi lead needs it.
- It takes P3 and more urgent by default. The lead opens in a new tab, because it asks the user questions there.
- Without `--pr`, finished work stays on its branch. Issues that depend on it start only once it is merged: into the remote's default branch as last fetched, or the checked-out branch without a remote.
- Before resuming, read the pause reason in `status` and have its cause fixed.
- Leave the Issues that `status` lists as working to the run, with their worktrees and branches.
- `--project NAME` works from any folder, also with `status`, `pause` and `stop`. When it says no checkout is known, pass on what it says to add; do not guess a folder. When it says kata has no such Project, look the name up with `kata projects list`, or pass on what it says to do. When it says no folder serves the Project, pass that on too; do not bind a folder yourself.
- `tern-kata crunch-lead` is for the run's lead only (`TERN_KATA_CRUNCH` is set in its session). If that is you, run `tern-kata crunch-lead next` and do what it says.
- Guide: https://github.com/Dangerboi/tern-kata/blob/main/docs/guide/crunch.md

## The worker

The tern-kata plugin supervises `tern-kata worker` once `worker.toml` exists: it runs kata's prompt jobs and workflows on this machine (prompts through omp, or any agent CLI in a terminal with an hc profile) and records each run in kata. Never start `tern-kata worker` yourself, and never `--takeover`: it would claim the Projects from another live worker. Defining jobs: the `kata` skill's `worker-jobs.md`.

```bash
tern-kata worker status [--json]              # what it serves and runs, jobs set aside and why, held runs with their next step
tern-kata worker doctor                       # check worker.toml
tern-kata run <job-uid>                       # run an adapter prompt job now; prints the run uid
```

- `run`, `status`, `stop`, `resume` and `abandon` say `no tern-kata worker is running on this machine` when it isn't; `init`, `add`, `edit` and `doctor` work without it.

**Never stop, edit, reconfigure or restart the user's worker, turn supervision on or off (`worker.manual`), or add a Project to `worker.toml` unless the user asked.** It may be running other runs for them, and anyone who can write jobs in a listed Project runs prompts on this machine as the user, and commands too where that Project has `commands = true`. If a change is needed, say what and let them decide.

When they ask, in a directory bound to the Project:
- `tern-kata worker init` writes a new `worker.toml` (refused when one exists); pass only the flags the user gave. `tern-kata worker add` adds this Project to an existing one. `tern-kata worker upgrade` adds missing `secrets` and `commands` keys and leaves the rest.
- `tern-kata worker edit` needs a person at the editor.
- A running worker reads `worker.toml` only at start: `tern-kata worker stop` lets its runs finish (`--now` interrupts them) and the plugin starts a fresh one, unless supervision is off (a `worker.manual` file beside `worker.toml`).
- `tern-kata worker service install` runs the worker as a systemd or launchd service on a machine where Tern doesn't supervise it.
- Guide: https://github.com/Dangerboi/tern-kata/blob/main/docs/guide/worker.md

### Held runs

A held run is `unknown` in kata with the reason first in its summary (`interrupted`, `agent_quota`, `secret_unavailable`, …). Nothing restarts it.

```bash
tern-kata worker resume <run-uid>     # a new attempt (an omp run continues its saved session)
tern-kata worker abandon <run-uid>    # kata records it cancelled; stops it if it is running
tern-kata worker resume <job>         # lift a pause after repeated failures (job uid or name)
kata cron job resume <uid>            # lifts the same pause: it is the job turned off in kata
```

- Read the reason and the run's Issue comments first. Resume or abandon only when the user asked: resuming spends model usage and lets the agent act again; abandoning ends the run for good.
- A refused resume or abandon names what blocks it; that is the answer. Never edit the journals under `~/.local/state/tern-kata` or delete a `quarantine/` folder to get past it.
- Lift a paused job only when the user asks, after its cause is fixed. The pause is the job turned off in kata: `worker resume`, `kata cron job resume` or `p` on the Jobs Page turn it back on and restart its failure count; what came due meanwhile is not caught up.
- Occurrences the worker skips or drops show in kata as `skipped` runs (condition skips: one per job, condition and UTC day), not as failures.

## Attachments

Attachments are kata's (`kata docbank attachments`, in the `kata` skill); `tern-kata attach` and `detach` are gone. Never run `tern-kata migrate-attachments` unasked: it uploads files, clears the old `{host, path}` keys and deletes local copies, once per machine.

Setting Docbank up is kata's `kata docbank setup`, with its traps (including the old loopback `url` an install set up by tern-kata 0.10 left) in the `kata` skill's Attachments section.

## Update

`tern-kata update` installs the latest release: it verifies the download, swaps the binary, updates the plugin copy and restarts a supervised worker once idle. Run it only when the user asks, and never with `--force` (it installs past a pre-flight refusal such as a kata daemon too old) unless they asked for that. `tern-kata --version --json` prints `build` (`release`, `go-install` or `development`) and `self_update`: whether update would replace this binary.
