---
name: kata
description: "Kata issue tracker CLI. Use when a repo has `.kata.toml` or names Kata as its tracker: finding, creating, claiming, commenting, replying, labelling or closing issues (tickets), working a project's ready queue, making work recur, scheduling agent jobs, being run by a tern-kata worker, or coordinating subagents through issues."
---

Kata is a daemon-backed issue ledger shared by humans and agents. Written against kata v0.24; `kata <cmd> --help` is the source of truth for flags, `kata quickstart --format contract` for the policy kata injects into every agent session. Repo specifics (project name, extra labels, human gates) live in that repo's `AGENTS.md`.

## Output mode

- `--agent` on every ordinary read and mutation: one `OK <cmd> …` line plus `key=value` rows. Cheap and greppable.
- `--json` only when a later command consumes the result (e.g. capture `.issue.short_id` after `create`). Pipe through `jq`.
- Human output (no flag) is for the user's terminal, never for parsing.

## Refs

An issue ref is a short id (`m0h6`), a qualified short id (`myproject#m0h6`), or a full ULID. Qualify it when crossing projects. `kata status <ref> --agent` is the cheapest identity/hold check.

## Guardrails

- `delete` and `purge` demand `--force --confirm "DELETE <qualified-id>"` / `"PURGE <qualified-id>"`; `delete` is reversible with `kata restore`, `purge` is not.
- No practice, example, or scratch issues: the ledger is shared state.

## Find work

```bash
kata next --unowned --agent                      # single highest-priority ready issue
kata ready --unowned --label bug --no-label blocked --agent
kata list --agent                                # open issues, capped at 200 rows
kata list --status all --label needs-triage --max-priority 1 --agent
kata search "orphan" --agent                     # title/body/comments; --status open|closed
kata show <ref> --agent                          # issue + comments
kata labels --agent                              # label counts in project
```

- `ready`/`next` exclude issues with an open `blocked-by` predecessor, a future `scheduled_on`, or `someday=true`. `list` excludes none of these. To work through the queue, see Work a ready queue.
- Priority is `0..4`, **0 = highest**. `--label` repeats with AND logic; `--no-label` excludes.
- `--all` on `list`/`ready`/`next` spans every non-archived project.
- `list` stops at 200 rows (`--include-total` reports the full count; `--all` has no default limit). For every match, add `--sort created --json` and repeat with `--cursor <next_cursor>` until `complete` is true; `search --lexical` pages the same way. `--priority-unset` finds unprioritised issues; `--meta <key>` or `--meta <key>=<value>` (repeatable, AND) filters on metadata, e.g. `--meta work.attention=stuck`.
- A multi-word `kata search` matches only issues containing every word, so start with one or two distinctive words. With embeddings on, the default search also ranks by meaning; `--lexical`, `--hybrid` and `--semantic` pick one.

## Create

```bash
kata create "<title>" --body-file /tmp/body.md --label bug --priority 1 --agent
kata create "<title>" --body-stdin --agent <<'EOF'
## Problem
...
EOF
```

- Body via `--body`, `--body-file`, or `--body-stdin`. Use a file or stdin for anything multi-line or containing quotes/backticks.
- A title resembling an existing issue soft-blocks the create; check the suggested match, and pass `--force-new` only if it really is different work.
- `--meta key=value` (repeatable) stores the value as a JSON string.
- `--idempotency-key <key>` makes retries and fan-out creates safe; reusing a key returns the original issue. `comment` and `close` take one too.
- Relationships at creation: `--parent`, `--blocks`, `--blocked-by`, `--related` (see Relationships).
- `--priority none` leaves the priority unset whatever `[create].default_priority` says.

## Edit, comment, label

```bash
kata edit <ref> --title "<t>" --priority 2 --agent        # --priority - clears
kata edit <ref> --body-file /tmp/body.md --agent          # replaces the whole body; --body, --body-stdin too
kata comment <ref> --body-file /tmp/c.md --agent          # -m/--body, --body-stdin also work
kata comment edit <ref> <comment-uid-or-handle> --body-file /tmp/c.md
kata label add <ref> <label> --agent
kata label rm <ref> <label> --agent
```

Gotchas:
- `kata edit` has **no** `--label`. Labels go through `kata label add/rm`.
- `edit --body*` replaces the body; read it with `show` first and send the full new text. Empty `--body-file`/`--body-stdin` input is refused; `--body ""` clears it.
- `assign`, `claim`, `unassign`, `reopen`, `label add/rm`, `edit`, `close`, `move` accept `--comment "<text>"` to attach a comment in the same call. Prefer it over a second `comment` call.
- Concurrency: `close`, `meta set/unset`, `schedule` and `deadline` accept `--if-match <revision>` (`revision=` from `kata status <ref> --agent`); `edit` has none. The revision moves on owner and open/closed changes, not on title, body or label edits, so it catches another agent's claim or close, not a concurrent text edit.

## Reply to a comment

```bash
kata comment <ref> --reply c:kkkdm5 -m "<response>" --agent
kata comment <ref> --confirm c:kkkdm5 -m "<40+ chars: how you reproduced or verified it>" --agent
kata comment <ref> --refute c:kkkdm5 -m "<40+ chars of contrary evidence>" --agent
kata comment <ref> --supersede c:kkkdm5 -m "<the finding that replaces it>" --agent
kata show <ref> --thread c:kkkdm5 --agent     # that comment and its replies across the project, max 50
kata show <ref> --inbound=<actor> --agent     # replies to <actor>'s comments on this issue; bare --inbound = you
```

- Copy the handle from `handle=` on the comment's row in `kata show --agent`: `c:<suffix>` on this issue, `<issue>:<suffix>` for another issue in the project. Replies across projects are refused; use `--related`. The replying issue must be open.
- The kind is your assertion, not something kata checks: `reply` responds, `confirm` reproduced or verified it, `refute` contradicts it, `supersede` marks it outdated. Confirm and refute need 40+ characters after whitespace collapses.
- In `show --agent`, a `reply - kind=…` row under a comment names the comment it answers; `backlink - kind=…` rows name the replies it received.
- A second reply of the same kind to the same comment fails (exit 5) and names the existing one; `--force` only for a deliberate second assertion.
- `--inbound` takes its value with `=`; `--inbound alice` reads `alice` as a second argument and fails.
- A typed reply notifies the answered comment's author by itself, so don't send a second `kata notify` for it. To list answers to your findings, run `show --inbound`.

## Claim and live state

```bash
kata claim <ref> --if-unowned --agent              # fails if someone owns it; --force steals
kata claim <ref> --if-unowned --ttl 2h --agent     # timed: releases itself after 1m–24h
kata claim <ref> --ttl 2h --agent                  # renew your timed claim; --if-unowned would refuse it
kata unassign <ref> --expect-owner <you> --agent   # hand back only while it is still yours
kata meta set <ref> work.attention ok
kata meta set <ref> work.branch <branch>           # once, if work has its own branch
kata meta set <ref> work.attention stuck           # or needs-human
kata meta set <ref> work.attention_msg "<one-line why>"
kata meta get <ref> [key]
kata meta unset <ref> <key>
```

- `work.attention`: `ok` while working, `stuck` when you cannot proceed, `needs-human` when you want input (you may keep working). Reset to `ok` when unblocked. Always pair a non-ok value with `work.attention_msg`. kata refuses any other value.
- End every session with either a close or a truthful `work.attention`; stale `ok` on abandoned work misleads coordinators. kata catches some of it: an open issue whose timed claim expires while `work.attention` is `ok` turns `needs-human` with `work.attention_msg` "claim expired without hand-off", and kata's attention hook writes "session ended without hand-off" when a session ends that way. A later session started on the issue sets it back to `ok`.
- `meta set` values are strings; add `--json-value` for raw JSON (`kata meta set <ref> someday true --json-value`). Conditional writes: `--if-absent`, `--if-value <v>`. `meta get` on an unset key succeeds with an empty value (`count=0` in `--agent`, `value: null` in `--json`).
- Prefer `--ttl` for queue work: if the session dies, the issue returns to `ready`/`next` when the claim expires. `kata status <ref> --agent` shows `assignment_expires_on`; `kata assign <ref> <you>` makes the claim permanent.
- `kata whoami` shows the resolved actor (`$KATA_AUTHOR` > `$USER` > git); `kata status <ref>` shows the effective one, which a daemon with authenticated actors overrides. `--as <actor>` overrides per call; `--as ""` is refused (exit 3).

## Close

```bash
kata close <ref> --done --message "<scope and how it was verified>" \
  --commit <sha> --test "uv run pytest tests/test_x.py" --agent
kata close <ref> --done --message "<…>" --pr <url> --agent   # work that landed through a merged PR
kata close <ref> --wontfix --message "<why>" --agent
kata close <ref> --duplicate-of <ref> --message "<why>" --agent
kata close <ref> --superseded-by <ref> --message "<why>" --agent
kata close <ref> --audit-no-change --evidence "no-change-audit:<what was checked>" --message "<…>"
kata close <ref> --done ... --dry                    # validate without mutating
kata close <ref> --done --docbank <node-id|/abs/path> --message "<…>"   # link a Docbank node as evidence
```

- A close is a completion claim. `--message` must be issue-specific prose: what changed, how it was verified. Minimum length: 40 characters for `--done` and `--audit-no-change`, 20 for `--duplicate-of` and `--superseded-by`, 60 for `--wontfix`.
- Evidence is typed: `--commit <sha>`, `--pr <url>`, `--test <cmd>`, `--reviewed <path>`, `--docbank <node-id|/abs/path>`, or raw `--evidence commit:|pr:|test:|reviewed-paths:|external:|no-change-audit:|duplicate-of:|superseded-by:|attachment:<value>`. `--commit`, `--pr`, `--test`, `--reviewed`, `--docbank` and `--evidence` each repeat and every value is recorded (`--test "<cmd>"` once per test); an empty value is refused. `--docbank` and `--evidence attachment:<full-id>` are done-reason evidence only. `external:<account>` covers done work with no repo artifact. Non-wontfix closes without evidence show up in `kata audit closes --no-evidence`.
- A parent cannot close while it has open children. Closing its last open child prints a hint with the parent's `kata close` command (`parent_ready` in `--json` `hints`); the parent stays open until someone closes it.
- Only `--done` makes a recurring issue's next occurrence (see Recurring work).
- `needs-review` marks work waiting on a review or an unmerged PR. Close such an issue only after that review or merge, with its evidence; the close removes the label (a reopen does not bring it back).
- `kata reopen <ref> --comment "<why>"` undoes a close.

## Attachments

An Issue's files are native attachments: the bytes live in Docbank and the Issue holds one `attachment.<id>` meta key per file with `{name, media_type, size, docbank_version}`. They need the daemon to have a `[docbank]` section; without it every call below fails with `docbank_not_configured`, and you should tell the user that is what is missing rather than work around it. The user sets it up with `kata docbank setup` (Docbank on this machine: kata starts it and follows its port and key) or `kata docbank setup --url <url> --key-file <file>` (a Docbank elsewhere); run it only when the user asks. Likewise turning search by meaning on (the Pane's Search by meaning card, or `kata daemon local-embeddings`) is the user's call: it downloads a model or starts using their Ollama, so never start it yourself; tell the user instead.

```bash
kata docbank attachments ls <ref> --agent          # id, name, media type and size of each attachment
kata docbank attachments get <ref> <id> -o <path>  # download; <id> may be a unique suffix; --force replaces an existing file
kata docbank attachments add <ref> <file>...       # upload under each file's own name; prints each attachment id; --reuse-existing on a retry
kata docbank attachments rm <ref> <id>             # unlink: the bytes stay in Docbank
```

- Attach the evidence behind a bug report, a finding or a close, then cite the attachment's name and id in the comment or close message. `get` into a temporary file outside the repo to read one.
- Files up to 256 MiB. A name the Issue already has is a second attachment, not a replacement.
- Older Issues may also carry old keys `tern-kata.attachment.<name>` or, from 0.3, `attachment.<name>`, holding `{"host", "path"}`: files tern-kata kept on one machine. Read the file at `path` when `host` matches `hostname`; do not write those keys.

## Relationships

| Link | Flag | Meaning |
|---|---|---|
| parent | `--parent <ref>` (≤1; `edit --parent` replaces, `--remove-parent <current>` removes) | Containment and roll-up only. Does **not** gate `ready`. |
| blocks / blocked-by | `--blocks <dependent>`, `--blocked-by <prerequisite>` (`--remove-*` to drop) | Real prerequisite. Gates `ready`/`next` until the predecessor closes. |
| related | `--related <ref>` (`--remove-related`) | Symmetric context link, no ordering. |

Add blocking links only for genuine prerequisites; every one hides work from `ready`.

## Move to another project

```bash
kata move <ref> <project> --dry --agent     # preview: lists every issue that would move
kata move <ref> <project> --agent           # the Issue and its open descendants
kata move <ref> <project> --single --agent  # only this Issue
kata move <ref1> <ref2>... <project> --agent   # several, each moved alone (as with --single)
kata move --refs-from /tmp/refs.tsv --agent    # one <ref><TAB><project> row per issue
```

- The Issue keeps its UID, comments, history and links (parent, blocks, related; they may span projects afterwards) but gets a new short id in the target project. The output lists each moved descendant's new ref. Old project-qualified refs keep resolving while the move history is retained; use the new ref from then on.
- With several refs each Issue reports `moved`, `refused`, `unknown` or `unattempted`, so one refusal does not stop the rest.
- `--comment "<text>"` attaches a comment in the same call. Recurrence-pinned Issues (occurrences) are refused.

## Park and schedule

```bash
kata schedule <ref> 2026-11-01        # hidden from ready/next until then; '-' clears
kata meta set <ref> someday true --json-value   # undated parking; kata meta unset <ref> someday
kata deadline <ref> 2026-11-15        # sets deadline_on; never gates ready/next; '-' clears
```

- Dates take `YYYY-MM-DD`, local `YYYY-MM-DDTHH:MM`, or RFC 3339 ending in `Z`; relative words like `monday` are rejected. Append `[<IANA zone>]` to a date or local time (`2026-12-10T09:00[America/New_York]`) to keep it in that zone; without it kata uses the issue's timezone, the daemon's, then UTC. When the date arrives, the owner (or the author, if unowned) gets an inbox request.
- Rows in `--json` output (`list`, `show`, …) carry `scheduled_on_date` and `deadline_on_date`: the calendar dates in the issue's timezone. Read those instead of converting `scheduled_on` yourself.

## Recurring work

Two mechanisms; pick by what should happen:

| Want | Use |
|---|---|
| The same issue comes back after it is done, on a calendar rule | A **recurrence**: `kata schedule <ref> <date> --repeat '<RRULE>'`, or `tern-kata recur` (below). |
| A new child issue plus an inbox request every period, done or not | A **native cron job** bound to a parent (below). |

Recurrences:
- Start or change one: `kata schedule <ref> 2026-11-02 --repeat 'FREQ=WEEKLY;BYDAY=MO' --timezone Europe/Paris --agent`. The issue becomes the first occurrence and `scheduled_on` is rewritten to it, so a future date hides it from `ready` until then. `--timezone` takes an IANA zone (default: the recurrence's own zone, the issue's `timezone` metadata, then your own zone); `Local` is refused. The daemon validates the rule.
- Stop: `kata schedule <ref> --repeat - --agent`. Existing occurrences stay, and that issue can never start a new recurrence; start it from a new issue. An issue that parents a cron job is refused.
- `kata show <ref>` prints the rule, zone and next occurrence. `kata show --json` carries `.issue.recurrence_id` and `.issue.occurrence_key` on each occurrence.
- `tern-kata recur` makes, changes, stops or prints one too, with frequency flags so you need not write an RRULE; it needs the `tern-kata` binary on `PATH` (`command -v tern-kata`; PowerShell: `Get-Command tern-kata`). If it is missing, use `kata schedule --repeat` or point the user to https://github.com/Dangerboi/tern-kata#install. See the `tern-kata` skill for its flags. Leave tern-kata's `O` card and `kata ui` to people.
- Closing an occurrence `--done` creates the next one; `--wontfix`, `--duplicate-of` and `--superseded-by` create none, so the series stalls.
- Occurrences can't be `kata move`d.

Native cron job:
```bash
cat > /tmp/job.json <<'EOF'
{"name": "Weekly dependency review",
 "definition": {"version": 1, "kind": "job", "enabled": true,
  "trigger": {"kind": "cron", "cron": "0 9 * * 1", "timezone": "UTC"},
  "action": {"kind": "notify", "recipient": "current-owner-or-author"},
  "issue": {"kind": "per-run", "title": "Review dependencies", "body": "<what to do each time>"},
  "overlap": "allow", "catchup": "latest"}}
EOF
kata cron job create --parent <ref> --file /tmp/job.json --json   # prints the job uid; reuse it via --uid on retry
kata cron job create --parent <ref> --notify --recipient current-owner-or-author --name "Weekly dependency review" \
  --title "Review dependencies" --cron "0 9 * * 1" --timezone UTC --enabled --overlap allow --catchup latest --json   # the same job without a file
kata cron job list --json
kata cron job update <job-uid> --parent <ref> --expected-event-uid <uid> --file /tmp/job.json --json   # whole definition again; without --parent it fails
```
- The parent stays open as the standing commitment. Each run adds a child titled with a UTC timestamp and the parent's current owner, plus an inbox request to that owner (or the parent's author). Clear it with `kata notify <child> --to <addr> --clear`.
- Typed flags build the common per-run jobs without a file (`kata cron job create --help`); `update` always takes `--file`.
- Triggers: `cron` (5 fields or `@daily`, IANA `timezone`) or `interval` (`interval_seconds` ≥ 60). `overlap` must be `allow`. `catchup`: `all` backfills every missed run, including runs missed while paused; `latest` only the newest; `skip` needs `grace_seconds`.
- A child a job made is recognised by `.issue.metadata."cron.occurrence"` in `kata show --json` (`job_uid`, `definition_event_uid`, `scheduled_at`); its title ends in ` — <UTC timestamp>`. The parent carries `cron.progress.<job uid>` metadata. Don't treat these Issues as one-off work, and don't write either key (kata refuses).
- Closing the parent pauses all its jobs (kata says nothing), and so does deleting it, disabling the job or archiving the Project. A parent with open children can't be closed. Reopening the parent resumes the jobs: with `catchup: "all"` kata then creates every run missed meanwhile at once (about 30 for a daily job paused a month, at most 1000 per job per sweep), so before reopening a parent or re-enabling such a job, switch the job to `latest` or `skip` unless the backlog is wanted.
- The daemon delivers, so it must be running. Pause by setting `enabled` to false or closing the parent. `update`, `delete` and `restore` need the current `.job.definition_event_uid` from `kata cron job show <job-uid> --json`. Full format: https://www.katatracker.com/docs/reference/cron/#recurring-child-issues
- `kata cron job edit` and `kata cron workflow edit` open an editor and need a terminal: they are for people. Change a definition with `update --file`.

### Jobs the tern-kata worker runs

Any other job (`action.kind` `execute`, or `notify` on an existing Issue or an Issue date) is for an adapter; kata never runs it. The user's `tern-kata worker` (the tern-kata plugin supervises it once `worker.toml` exists; the user sets it up with `tern-kata worker init` for the first Project and `tern-kata worker add` for each further one, run in a directory bound to it) runs `execute` jobs with a prompt through omp, in a checkout, on the Projects listed in its `worker.toml`. Define one like this (`kata cron job create --file`, without `--parent`):
```json
{"name": "Review open PRs",
 "definition": {"version": 1, "kind": "job", "enabled": true,
  "trigger": {"kind": "cron", "cron": "0 9 * * 1-5", "timezone": "Europe/Oslo"},
  "action": {"kind": "execute", "prompt": "Review the open pull requests and record what needs a person."},
  "issue": {"kind": "per-run", "title": "PR review", "body": "<context for the run>"},
  "checkout_key": "tern-kata", "options": {"profile": "default"},
  "secret_refs": {"GITHUB_TOKEN": "github-review"},
  "overlap": "forbid", "catchup": "latest", "timeout_seconds": 3600}}
```
- `checkout_key` and `options.profile` name entries of the user's `worker.toml` (`[checkouts]`, `[profiles.<name>]`; the profile defaults to `default`). Never write a path or a secret into the definition: `secret_refs` maps an environment variable name to a `[secrets]` name the user defined. If the name is not in their `worker.toml`, tell them what to add.
- `options.adapter` names the adapter that runs the job; tern-kata answers to `tern-kata`. Set `"options": {"adapter": "tern-kata", ...}` on a job the tern-kata worker should run. A job without the key runs here as before; a job keyed to another name (such as `herdr-kata`) is never scheduled or run by the worker, and `worker status` says why.
- `options.persistent_agent` (a name of 1 to 32 characters from `a-z`, `0-9` and `-`) sends the prompt to an agent that is already running instead of starting one: with an hc profile the terminal the user labelled `tern-kata.agent=<name>`, otherwise the omp agent a Pane started on the job's Issue with that `agent.toml` name. It needs a prompt action, `"overlap": "forbid"`, a `catchup` other than `all` and an `existing` Issue; the worker never stops that agent. See the worker reference's "Waking an agent already running".
- `tern-kata worker status` shows the Projects the worker serves and each job it sets aside, with the reason (a profile, checkout or secret its `worker.toml` does not map); `tern-kata worker doctor` checks the file. The names a job may use are the `[checkouts]` and `[profiles.<name>]` entries of `worker.toml`, narrowed by its Project's `[[projects]]` block. Setting the worker up or changing it is the user's call (see the `tern-kata` skill): do not run `worker init`, `worker add`, `worker edit` or `worker stop` unasked.
- `issue` is either `per-run` (a new Issue per run, titled `<title> — <UTC occurrence>`) or `{"kind": "existing", "uid": "<ULID>"}` (the run only comments on that open Issue).
- Triggers of an adapter job: `cron`, `interval` (no 60 s floor), `once` (`"at"` a full RFC 3339 instant, with `Z` or an offset), `manual`, and `issue-scheduled` / `issue-deadline` (`"issue_uid"`; a deadline takes `lead_seconds` and fires a `notify` only, never an `execute`). Give `once`, `manual` and Issue-date jobs `catchup` `latest` unless a backlog is wanted.
- A per-run `issue` may set dates on each run's Issue: `"scheduled_offset_seconds"` and `"deadline_offset_seconds"`, signed seconds from the run (`86400` is a day later, `-3600` an hour earlier).
- `action` is `{"kind": "execute", "prompt": "..."}` or `{"kind": "execute", "workflow_uid": "<ULID>"}` (exactly one; the workflow must be live in the Project), or `{"kind": "notify", "recipient": "current-owner-or-author", "message": "..."}` with `issue` `{"kind": "existing", "uid": "<ULID>"}`, or no `issue` under an Issue-date trigger. A named recipient needs a `message`. `checkout_key`, `secret_refs`, `options.profile` and `timeout_seconds` belong to `execute` only.
- The user can make the same jobs in tern-kata's Job card (`2` for the Jobs Page, `n`) without writing JSON; its profile and checkout pickers read their `worker.toml`.
- The worker runs a job whoever wrote it, so write only what the user asked for. Native jobs (`notify` with a per-run Issue and a parent) stay with kata's daemon.
- The user can run one now with `tern-kata run <job-uid>` (see the `tern-kata` skill).

### If you are a run the worker started

The prompt that started you names your Issue (`<project>#<short id>`), the job, the run uid and the occurrence, then the task, then a contract. You run as the worker's actor (`KATA_AUTHOR`), in the job's checkout, headless with no one to answer questions. When you finish, the worker records your run in kata; you do not report it yourself. What you must do:
- Comment on your Issue only with findings a later reader needs, and on an Issue the worker made for the run keep live status (what remains) in `work.attention_msg`: `kata meta set <ref> work.attention_msg "..."`. Pass a comment through a quoted heredoc: `kata comment <ref> --body-stdin <<'EOF'`, the finding, then `EOF` on its own line. On a daemon older than kata v0.24 the prompt still asks you to comment what you did and how you checked it: `kata comment <ref> -m "..."`.
- When the work is done and verified, close the Issue with evidence: `kata close <ref> --done -m "<what was done and how it was verified>"` plus `--commit <sha>`, `--pr <url>`, `--test "<command>"` or `--reviewed <path>`; when nothing needed changing, `kata close <ref> --audit-no-change -m "<what you checked>" --evidence "no-change-audit:<what was checked>"`. Never close it when the work is not done, and never invent evidence.
- On an existing Issue the job reports to (the prompt says so), only comment: never close, label or edit it.
- Your final message is the run's summary in kata: say plainly what happened, and say so when the task failed or needs a person. Exit status 0 with a finished turn is `succeeded`; anything else is `failed`.
- If you leave the Issue open, the worker comments your final message on it and labels it `needs-review`. If your process dies, the worker holds the run and never sends the prompt again.
- Do not run `tern-kata worker` or `tern-kata run` from inside a run.

## Work a ready queue

```bash
kata whoami --agent                                  # your actor
kata ready --unowned --agent                         # unclaimed work, expired claims included
kata ready --owner <actor> --agent                   # what you already hold
kata list --meta work.attention=needs-human --agent  # hand-offs; also =stuck
kata meta get <ref> --agent                          # work.attention, work.attention_msg, work.branch
```

- Build the queue from both `ready` lists. Earlier sessions run as the same actor, so their unfinished claims stay with your actor and only `--owner` shows them. Use `ready`, not `next`: `next` returns one issue and keeps returning the one you skipped.
- Take a parent only after its open children.
- Read `work.attention` before taking an issue:
  - `needs-human` with "claim expired without hand-off" or "session ended without hand-off": the agent went quiet. Resume it: claim it, `kata meta set <ref> work.attention ok`, `kata meta unset <ref> work.attention_msg`, then read its comments and `work.branch`.
  - Any other `needs-human`, and every `stuck`: a deliberate hand-off to a person. Skip it.
  - `ok` or unset on an issue you hold: another live session may be working it, since tern-kata agents and other leads' subagents claim as your actor too. If `kata status <ref> --agent` shows `assignment_expires_on`, leave it: a session that died stops renewing, and kata flags the issue when the claim expires. An untimed claim never expires: check `tern-kata agents --issue <ref>` (a running tern-kata agent) and the issue's last activity, then ask the user before taking it; a headless run leaves it and names it in its final message.
- Take unowned work with `kata claim <ref> --if-unowned --ttl 2h`; on a conflict (exit 5) take the next issue, never `--force`. Renew an issue you hold with `--ttl` and without `--if-unowned` (see Claim and live state).
- To hand an issue off yourself, commit the partial work first, then set `work.attention` to `needs-human` or `stuck` with a `work.attention_msg` that is one concrete question a person can answer without your transcript, the options named ("Keep the v1 endpoint for old clients, or remove it in this release?").
- Under kata-plugin (see Fan-out / join), also follow its queue rules for session parents, plan tasks another session holds and its `needs-review` hand-backs, which are resumed rather than skipped: https://github.com/Dangerboi/kata-plugin/blob/main/docs/how-to/work-a-ready-queue.md

## Fan-out / join (coordinating subagents)

If kata-plugin ([Dangerboi/kata-plugin](https://github.com/Dangerboi/kata-plugin)) runs in your session, it mirrors your todo plan into kata and binds subagents to it. You can tell by a `<kata_todo>` block in your system prompt or turn context, or a todo or plan tool that says it is backed by Kata (on some hosts the block shows only once a plan exists). Then delegate the way the plugin's plan rules say: do not `kata create` a child issue per slice, and no subagent runs `kata claim`; the plugin claims and assigns. The rules for your host are in its reference: [oh-my-pi](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/oh-my-pi.md#delegates), [pi](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/pi.md), [OpenCode](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/opencode.md#delegates), [Claude Code](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/claude-code.md#delegates). Every other session delegates as follows.

Ownership rules:
- The coordinator owns every issue it delegates. Workers get the ref in their task and claim only their own child issue; only the owner writes `work.*`.
- Before yielding, a worker closes its issue or sets `work.attention` + `work.attention_msg` to the hand-off state.

1. Create one child per slice, capturing refs:
   ```bash
   ref=$(kata create "<slice>" --parent <epic> --meta work.branch=<branch> \
         --idempotency-key <epic>-<slice> --body-file /tmp/slice.md --json | jq -r .issue.short_id)
   ```
2. Hand each child its ref. The child claims it and owns its `work.*` keys; the coordinator only reads them (one writer per key).
3. Join:
   ```bash
   kata wait <ref1> <ref2> --until attention --any --timeout 300s --json
   ```
   - `--until closed` (default) | `attention` (any non-ok) | `needs-human` | `stuck` | `reply` (see Attention requests). A close also satisfies attention modes; `results[].reason` says `closed`, `attention` or `reply`.
   - `--all` (default) waits for every ref; `--any` returns on the first.
   - Timeout exits with code **8** and lists `pending`. `--timeout 0` (default) waits forever, so always set one in automation.
   - `wait` is read-only and needs no dependency edge. With `--any`, a ref kata can no longer read (a deleted issue) is listed under `abandoned` instead of failing the join; with `--all` it aborts the wait.
4. Attribution for spawned agents: env vars don't reach omp subagents, so give each its name in the task and have it pass `--teammate <name>` on every kata write (stamps comments / `metadata.teammate` on creates). Its inbox is `kata inbox --for <actor>/<name>`.

## Attention requests (inbox)

```bash
kata notify <ref> --to <actor>[/<teammate>] --message "<reason>"
kata inbox --for <actor>[/<teammate>] --agent
kata inbox --for <actor>[/<teammate>] --all --agent   # every project on the daemon; omit --project/--workspace
kata notify <ref> --to <actor>[/<teammate>] --clear      # after handling
```

Reading doesn't clear a request. One request per Issue and recipient; a new `notify` to the same recipient replaces the old one. `--message` is required (max 1024 bytes) unless `--clear`. `inbox --for` and `wait --until reply` default to `$KATA_INBOX_USER` (an address, `<actor>` or `<actor>/<teammate>`); an exact address only, so `coordinator` does not see `coordinator/*`.

Ask for an answer to a specific comment, and block until it arrives:

```bash
kata notify <ref> --to <actor>[/<teammate>] --re <comment-handle> --message "<what you need answered>" --agent
kata wait <ref> --until reply --timeout 30m --agent
```

- `--re` takes the comment handle (`c:<suffix>`, as in Replies). The addressee's typed answer (`comment --reply`, `--confirm`, `--refute` or `--supersede`) clears the request and notifies you on this Issue; `wait --until reply` returns then (`results[].reason` is `reply`). It watches your own inbox slot, and existing requests are the baseline. Always set `--timeout` (exit 8 on expiry).
- A typed reply notifies the answered comment's author by itself; don't send a second `notify` for it.
- Broadcast: `kata notify <ref> --broadcast [--teammates] --message "<why>" --agent` reaches the participants of the Issue and of its open children (at most 50 recipients, rate-limited); `--teammates` adds their teammate inboxes. It replaces `--to`. Use it only when all of them need to know.

## History and audit

```bash
kata digest --since 24h               # changelog grouped by actor
kata audit closes --since <RFC3339> --no-evidence
kata events --after <cursor> --limit 100 --json   # poll with a saved cursor; reset cache on reset_required
kata events --tail --agent                        # stream live; --last-event-id <n> resumes
```

- Date-driven work can start from `issue.scheduled_reached` events, through hooks or `kata events --tail`.

## Setup (rare)

- `kata init --project <name>` writes committed `.kata.toml` with a header pointing agents at `kata quickstart --format contract`, and gitignores `.kata.local.toml` (per-machine overrides). Rerunning it in a bound directory adds the header to an existing binding. `--with-agents` injects generic guidance into `AGENTS.md`/`CLAUDE.md`; prefer this skill plus a short repo-specific section instead.
- `kata cli search "<task>"` finds a command by describing the task, offline.
- `kata agent setup [<harness>...]` installs the user hooks for Claude Code and Codex and reports each agent's readiness (`--check` only reports). `kata agent-hook install [--local]` installs the contract and attention hooks for any detected coding agent (the plural `agent-hooks` is gone).
- `kata doctor` (read-only; never starts or repairs a daemon), then `kata health` / `kata daemon status`, when commands fail to reach the daemon. `kata daemon status` exits 0 only when the daemon is ready (7 when stopped or unavailable).
