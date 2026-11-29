---
name: tern-kata
description: Recurring Issues, saved views and the tern-kata worker, through tern-kata. Use to make an Issue recur, change or stop its schedule, or print it (`tern-kata recur`), to list or show the views (Today, All Open, a saved view) or save one (`tern-kata views`), to run a scheduled agent job now (`tern-kata run`), to check what the worker serves and runs (`tern-kata worker status`, `worker doctor`), to set the worker up when the user asks (`tern-kata worker init`, `worker add`, `worker edit`, `worker upgrade`), to list agents, message one (with `--re` to ask for an answer to a comment) or print a team (`tern-kata agents`, `message`, `team`), to resume or abandon a held worker run or lift a paused job (`tern-kata worker resume`, `worker abandon`), or to update tern-kata when the user asks (`tern-kata update`). Never stop, edit or reconfigure the user's worker unasked.
---

Attachments are kata's own now: bytes in Docbank, referenced by `attachment.<id>` meta keys. Read, add and unlink them with `kata docbank attachments` (see the `kata` skill), not with `tern-kata`. `tern-kata attach` and `detach` no longer exist.

An Issue may still carry old keys, `tern-kata.attachment.<name>` or, from 0.3, `attachment.<name>`, holding a `{"host", "path"}` pointer to a file that tern-kata kept under `.kata-attachments/` on one machine. Do not write them. To read one, take the file at `path` when `host` matches `hostname` (any case); for another host, tell the user the file is there. Never run `tern-kata migrate-attachments` unasked: it uploads files, clears keys and deletes local copies, and the user runs it once per machine.

## Docbank setup

When the user asks to set Attachments up, it is kata's command, not tern-kata's: `kata docbank setup` for Docbank on this machine (kata starts it when needed and follows its port and key), or `kata docbank setup --url <https url> --key-file <file>` for a Docbank someone else runs. It needs kata v0.23.0 and Docbank 0.16.0 or newer. It checks the key, adds `[docbank]` to the kata daemon's `config.toml` and restarts the daemon; `--folder <path>` picks the vault folder (default `/kata`). `--url` takes HTTPS, or plain HTTP on loopback; a Docbank on a trusted private network over plain HTTP needs kata v0.24's `trust_private_network = true` in that `[docbank]` section, which the user sets. Never put the key in a command line: `--key-file` names a file only the user can read. Do not use `--yes` unless the user agreed to a kata daemon restart, which interrupts their open Panes. The Config Page (`K`) shows what the `[docbank]` section means. An install set up by tern-kata 0.10 has a loopback `url` there that kata never starts: the user removes the `[docbank]` section and runs `kata docbank setup` (see docs/guide/attachments.md).

## Recur

`tern-kata recur` makes an Issue recur, changes or stops its schedule and prints it, with the Recurrence card's rules and messages, and lets you name a schedule with frequency flags instead of an RRULE. It needs the `tern-kata` binary on `PATH` (check with `command -v tern-kata`; PowerShell: `Get-Command tern-kata`). When it is missing, use kata's own `kata schedule <ref> <date> --repeat '<RRULE>'` (see the `kata` skill), and point the user to https://github.com/Dangerboi/tern-kata#install if they want tern-kata.

```bash
tern-kata recur <ref>                                   # prints the schedule in words and the next Occurrence's date, or says the Issue does not recur
tern-kata recur <ref> --frequency weekly --on mon,thu   # makes it recur, or changes its schedule when it already recurs
tern-kata recur <ref> --rule 'FREQ=WEEKLY;BYDAY=MO'     # a raw RRULE instead of the frequency flags
tern-kata recur <ref> --stop                            # stops the Recurrence; existing Occurrences stay
```

- Schedule flags: `--frequency daily|weekly|monthly|yearly`, `--every N`, `--on mon,thu` (weekly), `--day 15|last|"2nd tue"` (monthly, yearly; `last` monthly only), `--month 1-12` (yearly), `--until YYYY-MM-DD` or `--count N`, `--start YYYY-MM-DD`, `--zone <IANA zone>`. Start defaults to the Issue's scheduled date, else today (a recurring Issue keeps its start); the zone to this machine's IANA zone, else UTC; weekly with no `--on` falls on the start date's weekday.
- Closing an Occurrence `--done` creates the next one; `--wontfix` and the other closes do not, so the series stalls.
- `<ref>` is a short id in this checkout's Project, `<project>#<short id>` or a ULID. `--as` defaults to `$KATA_AUTHOR`, `$USER`, then `git config user.name`; an empty `--as` (`--as=` or `--as ""`) is refused with "--as must be non-empty", so never pass `--as "$VAR"` with a variable that may be unset. Run from a checkout of the Issue's own Project; one result line on success, the reason on stderr and exit 1 on failure. Invalid input is refused and nothing is sent.
- Changing a schedule someone else changed meanwhile writes nothing: it prints the current schedule and exits 1. Changing or stopping an Issue that never recurred or whose Recurrence was stopped is refused; kata won't make a stopped Issue recur again.
- Leave the `O` card and `kata ui` to people.

## Agents and teams

Agents tern-kata started, on this host or another, can find and message each other. `tern-kata agents` lists the running ones; `tern-kata message` writes to one; `tern-kata team` prints a team (this host's agents only).

```bash
tern-kata agents [--issue <ref>]                 # Issue, agent name, host, state, Agent address and BRANCH (Issue worktree branch, - in the shared checkout) of each running agent, other hosts' included
tern-kata message <address|ref> -m <text>        # write to that address, or to every agent (any host) that can receive one on that Issue
tern-kata message <address|ref> -m <text> --re c:abc123   # ask the agent to answer that comment
tern-kata team <ref>                             # the team on that parent Issue: state, limit, coordinator, each child's ref, state, address and BRANCH (- in the shared checkout)
```

- `--re <comment>` takes the comment's handle (`c:abc123`). The receiver clears the request by answering that comment with `kata comment <ref> --reply` (or `--confirm`, `--refute`, `--supersede`); a plain `kata notify --clear` also clears it. It needs no team.
- `team` states for a child: its agent's own state, `starting`, `queued`, `ran: closed`, `ran: exited with the Issue open`, `skipped: other Project` or `not ready`. No team on `<ref>` prints that and exits 1. `<ref>` is `<project>#<short id>`, `<project>/<short id>`, a short id or a uid.
- `message` is never written over an unread message: that agent is named and the exit status is 1.
- Agents started on another machine are listed with their host (`-` is this machine) and state `-`, from their Agent records: on `--issue`'s Issue, else on the open Issues of `KATA_REF`'s Project or the workspace's bound Project. `message` reaches them by address or ref. A message to an agent on another host needs kata's identity mode (`[auth] require_token_identity`) and a sender that is the agent's actor or in its `message_from`; otherwise it is refused with the reason and nothing is written for that agent.

## Views

`tern-kata views` lists and shows the Collections and saved views of the Pane's Menu, and saves or removes saved views, without Tern. It needs the `tern-kata` binary on `PATH` (check with `command -v tern-kata`; PowerShell: `Get-Command tern-kata`); when it is missing, tell the user and point them to https://github.com/Dangerboi/tern-kata#install.

```bash
tern-kata views                                   # fixed Collections by key, then saved views with their base and filters
tern-kata views show today                        # the Issues of a Collection (key or title) or a saved view, grouped as the Pane groups them
tern-kata views show "Work bugs" --json           # one object per group: {id, title, issues: [...]}
tern-kata views add "Work bugs" --base project:Work --status open --label bug   # saves a view; --replace saves over a name
tern-kata views rm "Work bugs"                    # deletes a saved view without asking
```

- Text lines are `<project>#<id>  status  priority  [dates]  title`, under a heading per group. `--json` prints an array of groups, each `{"id", "title", "issues": [{"ref": "<project>#<id>", "uid", "title", "status", "priority", "owner", "labels", "scheduled_on", "deadline_on", "closed_on"}]}`; priority, owner and the dates are `null` when unset, labels is `[]`, dates are `YYYY-MM-DD` in this machine's time zone. Prefer `--json` when you will read the result.
- Names are matched ignoring case. `@me` in a view's owner means the `--as` actor, else `$KATA_AUTHOR`, `$USER`, `git config user.name`; an empty `--as` is refused, so never pass `--as "$VAR"` with a variable that may be unset.
- Views span Projects, so no Binding is needed; `show` needs the kata daemon.
- `add` flags: `--base <collection>|project:<name>` (default `all-open`), `--project <name>`, `--status open|closed|all`, `--owner <actor>|@me`, `--label`, `--relationship parent|child|blocks|blocked_by|related`, `--search`, `--replace`. Name checks are the View card's; an existing name is refused without `--replace`, and a `views.toml` changed meanwhile is refused.
- Exit 0 on success, 1 on a refusal or daemon failure (reason on stderr), 2 on a bad command line, including a name that is no view (the message lists the names).
- Saved views are in `views.toml` on this machine only. Add or remove views only when the user asks; leave the Menu's View card to people.

## Worker runs

The tern-kata plugin supervises the worker: once `worker.toml` exists, the plugin starts `tern-kata worker` inside Tern's session daemon and starts it again when it exits, so it is not a foreground process the user starts. It runs kata's agent prompt jobs and workflows through omp on their machine and records each run in kata. `run`, `status`, `stop`, `resume` and `abandon` need it running and say `no tern-kata worker is running on this machine` when it is not; `edit`, `init`, `add` and `doctor` do not. Any refusal exits 1 with the reason on stderr. Never start `tern-kata worker` yourself: the plugin runs it, and `tern-kata worker --takeover` would claim the Projects' leases from another live worker.

```bash
tern-kata run <job-uid>                       # run an adapter prompt job now; prints the run's uid
tern-kata worker status [--json]              # what the worker serves and runs, with each held run's reason and next step
tern-kata worker edit                         # edit worker.toml in $VISUAL/$EDITOR; a result that would not load reopens with the problem, unchanged or empty cancels
tern-kata worker stop [--now]                 # stop the worker: let its runs finish (default) or end at once; says whether the plugin starts a fresh one
tern-kata worker resume <run-uid> [--as me]   # continue a held run in its omp session
tern-kata worker resume <job>                 # lift the pause the worker put on a job after repeated failed runs (job uid or name)
tern-kata worker abandon <run-uid> [--as me]  # give up a held run: kata records it cancelled
```

### Setting the worker up

Only when the user asks. In a directory bound to the Project (a `.kata.toml`):

- `tern-kata worker init` writes a new `worker.toml` for this Project and its checkout. It refuses when one exists. Optional `--executor`, `--actor`, `--command`, `--model` and `--thinking` set those values; a value the loader refuses writes nothing. Pass the flags the user gave you, and no others.
- `tern-kata worker add` adds this Project and its checkout to an existing file (it refuses when there is none, or the Project is already listed). Neither calls the kata daemon.
- `tern-kata worker edit` changes the file by hand. The strict check must pass, else the editor reopens with the problem. It needs a person at the editor.
- `tern-kata worker doctor` checks the result.
- `tern-kata worker upgrade` adds `secrets = [...]` (the secrets its jobs use) and `commands = true` (one of its workflows has a command step) to each `[[projects]]` table that lacks the key, leaving every key the user wrote as it is, and says what it added.
- A running worker reads `worker.toml` only at start. `tern-kata worker stop` (default: its runs finish first; `--now` ends it and holds the runs it interrupts `interrupted`) makes the plugin start a fresh one, unless supervision is off (a `worker.manual` file beside `worker.toml`).
- The Pane does all of this from the Worker card (`W` on the Jobs Page): Set up, Serve this Project, Edit (`e`), the restart choice, and `s` for supervision. Leave the card to people.

Anyone who can write jobs in a listed Project can run prompts on the machine as the user, and commands too in a Project with `commands = true`, so listing a Project is the user's decision, with the trust note read.

**Never stop, edit, reconfigure or restart the user's worker, turn its supervision off or on (`worker.manual`), or list a Project in `worker.toml` unless the user asked you to.** It may be running other runs for them, and a stop ends or interrupts those. If a change is needed, say what and let them decide. Guide: https://github.com/Dangerboi/tern-kata/blob/main/docs/guide/worker.md

### Held runs

- A **held run** is `unknown` in kata with the reason first in its summary (`interrupted`, `launch_unproven`, `no_receipt`, `group_unproven`, `agent_login`, `agent_quota`, `secret_unavailable`, `invalid_prompt`, `execution_error`, or, before kata saw the run, `admission_rejected` and `create_rejected`). The worker never starts its prompt again and nothing restarts it; read the reason and the run's Issue comments, then resume or abandon.
- Resume starts a new headless omp attempt on the saved session; the agent is told its previous turn may have partly run. It is refused unless the run is held `unknown` with a saved omp session, its agent process group is gone, the Project's lease is held, the Issue is open and the Project has a free slot and the held attempt's output can be set aside; the refusal names which. Abandon of a held run is refused while a recorded process group is still present; abandoning a run that is running stops it. Resume kills nothing.
- Decide for the user only when they asked you to: resuming spends model usage and lets the agent act again, abandoning ends the run for good. The refusal text is the answer when neither is possible; do not edit `~/.local/state/tern-kata` journals or delete a `quarantine/` folder to get around it.
- A job the worker paused after repeated failed runs (`pause_after_failures` in `worker.toml`, 3 by default) is named in `worker status` and admits no run. `tern-kata worker resume <job>` lifts the pause and starts its failure count again; do it only when the user asks, after the cause is fixed.

## Update

`tern-kata update` brings this machine's tern-kata to the latest release: it checks the download's SHA-256, swaps the binary, updates the installed plugin copy and gives a supervised worker an idle stop so it comes back as the new binary. It never downgrades and exits 1 unless the binary ends at the latest version; a `go install` or source build says what to run instead. Run it only when the user asks, and never with `--force` (which installs over a pre-flight refusal such as a kata daemon too old) unless they asked for that.
