---
name: tern-kata
description: "The tern-kata command line, for what kata alone doesn't do: recurring Issues in words (`recur`), saved views (`views`), the agents tern-kata started (`agents`, `message`, `team`), the user's worker (`run`, `worker status`, held runs, setup when asked) and `update`. Never stop, edit or reconfigure the user's worker unasked."
---

`tern-kata --help` lists every subcommand and flag. Issue work itself (create, claim, comment, close, attachments, job definitions) is kata's: see the `kata` skill.

- The commands need the `tern-kata` binary on `PATH` (`command -v tern-kata`; PowerShell: `Get-Command tern-kata`). When it is missing, tell the user and point them to https://github.com/Dangerboi/tern-kata#install; for recurrences kata's own `kata schedule <ref> <date> --repeat '<RRULE>'` works without it.
- A refusal exits 1 with the reason on stderr.
- `--as` defaults to `$KATA_AUTHOR`, `$USER`, then `git config user.name`. An empty `--as` is refused, so never pass `--as "$VAR"` when the variable may be unset.
- Leave the Pane's cards (Recurrence `O`, View, Job, Worker) and `kata ui` to people.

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
tern-kata agents [--issue <ref>]                     # running agents on every host: Issue, name, host, state, address, BRANCH
tern-kata message <address|ref> -m <text>            # one agent, or every agent on that Issue
tern-kata message <address|ref> -m <text> --re c:abc123   # ask it to answer that comment
tern-kata team <ref>                                 # the team on a parent Issue (this host's agents only)
```

- The receiver clears a `--re` request by answering the comment with `kata comment <ref> --reply` (or `--confirm`, `--refute`, `--supersede`).
- `message` never overwrites an unread message: it names that agent and exits 1.
- A message to an agent on another host needs kata's identity mode (`[auth] require_token_identity`) and a sender the agent accepts; otherwise it is refused with the reason.
- BRANCH is the agent's Issue worktree branch, `-` in the shared checkout.

## The worker

The tern-kata plugin supervises `tern-kata worker` once `worker.toml` exists: it runs kata's prompt jobs and workflows through omp on this machine and records each run in kata. Never start `tern-kata worker` yourself, and never `--takeover`: it would claim the Projects from another live worker. Defining jobs: the `kata` skill's `worker-jobs.md`.

```bash
tern-kata worker status [--json]              # what it serves and runs, jobs set aside and why, held runs with their next step
tern-kata worker doctor                       # check worker.toml
tern-kata run <job-uid>                       # run an adapter prompt job now; prints the run uid
```

- `run`, `status`, `stop`, `resume` and `abandon` say `no tern-kata worker is running on this machine` when it isn't; `init`, `add`, `edit` and `doctor` work without it.

**Never stop, edit, reconfigure or restart the user's worker, turn supervision on or off (`worker.manual`), or add a Project to `worker.toml` unless the user asked.** It may be running other runs for them, and anyone who can write jobs in a listed Project runs prompts on this machine as the user. If a change is needed, say what and let them decide.

When they ask, in a directory bound to the Project:
- `tern-kata worker init` writes a new `worker.toml` (refused when one exists); pass only the flags the user gave. `tern-kata worker add` adds this Project to an existing one. `tern-kata worker upgrade` adds missing `secrets` and `commands` keys and leaves the rest.
- `tern-kata worker edit` needs a person at the editor.
- A running worker reads `worker.toml` only at start: `tern-kata worker stop` lets its runs finish (`--now` interrupts them) and the plugin starts a fresh one, unless supervision is off (a `worker.manual` file beside `worker.toml`).
- `tern-kata worker service install` runs the worker as a systemd or launchd service on a machine where Tern doesn't supervise it.
- Guide: https://github.com/Dangerboi/tern-kata/blob/main/docs/guide/worker.md

### Held runs

A held run is `unknown` in kata with the reason first in its summary (`interrupted`, `agent_quota`, `secret_unavailable`, …). Nothing restarts it.

```bash
tern-kata worker resume <run-uid>     # a new headless attempt on the saved omp session
tern-kata worker abandon <run-uid>    # kata records it cancelled; stops it if it is running
tern-kata worker resume <job>         # lift a pause after repeated failures (job uid or name)
```

- Read the reason and the run's Issue comments first. Resume or abandon only when the user asked: resuming spends model usage and lets the agent act again; abandoning ends the run for good.
- A refused resume or abandon names what blocks it; that is the answer. Never edit the journals under `~/.local/state/tern-kata` or delete a `quarantine/` folder to get past it.
- Lift a paused job only after its cause is fixed.

## Attachments

Attachments are kata's (`kata docbank attachments`, in the `kata` skill); `tern-kata attach` and `detach` are gone. Never run `tern-kata migrate-attachments` unasked: it uploads files, clears the old `{host, path}` keys and deletes local copies, once per machine.

When the user asks to set Attachments up, it is `kata docbank setup` (Docbank on this machine) or `kata docbank setup --url <https url> --key-file <file>` (someone else's); flags in `--help`.
- Never put the key on a command line: `--key-file` names a file only the user can read.
- It restarts the kata daemon, which interrupts the user's open Panes, and without `--yes` it asks y/N on a terminal. Ask the user to agree to the restart, then pass `--yes`.
- An install set up by tern-kata 0.10 has a loopback `url` in `[docbank]` that kata never starts: the user removes that section and runs `kata docbank setup`.

## Update

`tern-kata update` installs the latest release when the user asks: it verifies the download, swaps the binary, updates the plugin copy and restarts a supervised worker once idle. Never pass `--force` (it installs past a pre-flight refusal such as a kata daemon too old) unless they asked for it.
