---
name: kata
description: "Kata issue tracker CLI. Use when a repo has `.kata.toml` or names Kata as its tracker: any work on issues (tickets), working a ready queue, parking, scheduling or recurring issues, jobs for the tern-kata worker, being a run the worker started, or coordinating subagents through issues."
---

Kata is a daemon-backed issue ledger shared by humans and agents; this skill is written against kata v0.28. It holds the everyday commands and the traps `--help` doesn't warn about. Every flag is in `kata <cmd> --help`; `kata cli search "<task>"` finds the command for a task, and a host with kata's MCP server (`kata mcp serve`) has the same actions as tools. Repo specifics (project name, extra labels, human gates) live in that repo's `AGENTS.md`.

Read a sibling file when the work reaches it:
- [`scheduling.md`](scheduling.md): parking an issue until a date or indefinitely, deadlines, recurring issues, kata's own cron jobs.
- [`worker-jobs.md`](worker-jobs.md): defining a job for the tern-kata worker, a job that didn't run or a held run, and **what to do when the worker started you** (your prompt names a job and a run uid).
- [`coordination.md`](coordination.md): delegating slices to subagents through issues, waiting on them (`kata wait`), and inbox requests (`kata notify`).

## Basics

- `--agent` on every read and mutation: one `OK <cmd>` line plus `key=value` rows. `--json` only when a later command reads a field (`kata create … --json | jq -r .issue.short_id`). Output without either flag is for people; never parse it.
- A ref is a short id (`m0h6`), a qualified one (`myproject#m0h6`, needed across projects) or a ULID.
- Priority is `--priority 0..4`, **0 highest**. Labels named `p0`–`p4` or `priority:*` are refused.
- Send multi-line text (bodies, comments, messages with backticks or `$`) through `--body-file <file>` or a quoted heredoc, `--body-stdin <<'EOF'`.
- The ledger is shared state: no practice or scratch issues. Run `kata delete` (undone by `kata restore`) or `kata purge` (permanent) only when the user asks for that exact action.
- Leave to the user unless they ask: `kata docbank setup`, turning on search by meaning (`kata daemon local-embeddings`), `kata ui`, and editor commands such as `kata cron job edit`.
- Commands fail to reach the daemon: `kata doctor` (read-only), then `kata daemon status` (exit 0 only when ready).

## Find work

```bash
kata search "orphan" --agent        # every word must match: start with one or two distinctive words
kata show <ref> --agent             # the issue and its comments
kata show <ref> --comment <handle|last> --agent   # one comment whole, without the body (v0.28)
kata show <ref> --comments index --agent          # one row per comment; none leaves them out (v0.28)
kata brief <ref> --agent            # issue plus parent body, blockers, related titles, reading list and close guidance (v0.28)
kata ready --unowned --agent        # claimable work, most recently updated first
kata ready --unowned --sort priority --agent      # highest priority first, unset last (v0.28)
kata list --label bug --agent       # open issues; --status all, --meta work.attention=stuck, --all (every project)
kata status <ref> --agent           # owner, revision, claim expiry: the cheapest check
```

- `ready` and `next` hide issues with an open `blocked-by` prerequisite, a future scheduled date or `someday=true`; `list` shows them.
- A long issue's `--agent` output adds a `Comment-Index:` and, under omp, wraps long lines (v0.28). If your harness cut it, read the comments one at a time with `--comment`.
- `list` stops at 200 rows; `--include-total` reports how many match, `--limit 0` lifts the cap.
- `--label` repeats as AND; `--no-label` excludes.

## Create and link

```bash
kata create "<title>" --priority 2 --idempotency-key <key> --body-stdin --agent <<'EOF'
## Problem
...
EOF
```

- A look-alike soft-blocks the create (exit 5) and names each match with its status: an open issue with the same multi-word title, whatever the bodies say, or an open or closed one with similar title and body (v0.28). Reuse or reopen it, or pass `--force-new` when the work really differs. `--lookalikes report` creates anyway and lists the matches (v0.28).
- `--idempotency-key` makes a retry return the first issue instead of a duplicate; `comment` and `close` take one too.
- Links, at creation or with `kata edit`: `--parent <ref>` is roll-up only (a parent can't close while it has open children); `--blocked-by <ref>` and `--blocks <ref>` hide the dependent from `ready` until the prerequisite closes, so use them only for real prerequisites; `--related <ref>` is context. `--remove-*` drops one.
- `kata move <ref> <project> --dry --agent` previews a move; without `--single` the open descendants go too, and each moved issue gets a new short id.

## Edit, comment, label

```bash
kata edit <ref> --title "<t>" --priority 1 --agent      # --priority - clears
kata label add <ref> <label> --agent                    # kata edit has no --label
kata comment <ref> --body-stdin --agent <<'EOF'
<finding a later reader needs>
EOF
kata comment edit <ref> <comment-uid-or-handle> --body-stdin
```

- `edit --body*` replaces the whole body: `show` first and send the full new text.
- `claim`, `assign`, `unassign`, `label add/rm`, `edit`, `close`, `reopen` and `move` take `--comment "<text>"`, saving a second call.
- `--if-match <revision>` (`revision=` from `kata status`) on `close` and `meta set` fails if someone claimed or closed the issue since you read it. Title, body and label edits don't move the revision, and `edit` has no `--if-match`.
- `edit --expected-content-revision <n>` (v0.28; `.issue.content_revision` from `kata show --json`, 0 is valid) refuses the edit (exit 6) if the title or body changed since you read it.

## Reply to a comment

```bash
kata comment <ref> --reply c:kkkdm5 --body-stdin --agent <<'EOF'
<response>
EOF
```

- Take the handle from `handle=` in `kata show --agent`: `c:<suffix>` on the same issue, `<issue>:<suffix>` for another issue in the project. Replies across projects are refused; link with `--related`.
- `--reply` responds; `--confirm` (you reproduced or verified it) and `--refute` (contrary evidence) need 40+ characters; `--supersede` marks it outdated. A second reply of the same kind to one comment fails (exit 5).
- The reply notifies the comment's author itself: send no `kata notify` for it.
- `kata show <ref> --inbound=<actor> --agent` lists replies to that actor's comments (bare `--inbound` is you). The `=` is required.

## Claim and live state

```bash
kata claim <ref> --if-unowned --ttl 2h --agent    # exit 5 if someone owns it: take other work, never --force
kata claim <ref> --ttl 2h --agent                 # renew your own timed claim (--if-unowned would refuse it)
kata meta set <ref> work.attention needs-human
kata meta set <ref> work.attention_msg "<one question a person can answer>"
kata meta set <ref> work.branch <branch>          # once, if the work has its own branch
kata meta set <ref> work.pr_url <url>             # the issue's PR
kata meta set <ref> work.pr_state open            # its last reported state: open, merged or closed (v0.28)
```

- Prefer `--ttl` (1m–24h): if your session dies, the issue returns to `ready` when the claim expires. `kata assign <ref> <actor>` makes a claim permanent.
- `work.attention` is `ok` while working, `stuck` when you can't go on, `needs-human` when you want input; kata refuses other values. Pair a non-ok value with `work.attention_msg`, and set `ok` again once unblocked.
- End every session with a close or a truthful `work.attention`. kata sets `needs-human` with "claim expired without hand-off" or "session ended without hand-off" when a session didn't.
- To hand off: commit the partial work, then set `needs-human` or `stuck` with a `work.attention_msg` that is one concrete question, the options named ("Keep the v1 endpoint for old clients, or remove it in this release?").
- kata never fetches a PR's state (v0.28): whoever has forge access records it, and clears `work.pr_state` before changing `work.pr_url`.
- `meta set` stores a string; `--json-value` stores JSON. `meta get` on a missing key succeeds with an empty value.
- `kata whoami --agent` prints your actor (`$KATA_AUTHOR`, else `$USER`, else git); a daemon with authenticated actors may record another, which `kata status <ref>` shows. `--as ""` is refused, so never pass `--as "$VAR"` when the variable may be unset.

## Close

```bash
kata close <ref> --done --message "<what changed and how it was verified>" --commit <sha> --test "<cmd>" --agent
kata close <ref> --done --message "<…>" --pr <url> --agent        # only once the PR has merged
kata close <ref> --wontfix --message "<why>" --agent
kata close <ref> --duplicate-of <other> --message "<why>" --agent
kata close <ref> --audit-no-change --evidence "no-change-audit:<what you checked>" --message "<…>" --agent
```

- A close is a completion claim: the message names this issue's change and its verification, 40+ characters for `--done` (60+ for `--wontfix`). Evidence (`--commit`, `--pr`, `--test`, `--reviewed <path>`) repeats; never invent it. `--dry` validates without closing.
- Work waiting on a review or an unmerged PR stays open with the `needs-review` label; the close removes it.
- Closing a parent's last open child prints a hint; the parent stays open until someone closes it.
- `kata reopen <ref> --comment "<why>"` undoes a close.

## Work a ready queue

```bash
kata whoami --agent                          # actor=<you>
kata ready --unowned --sort priority --agent # unclaimed work, expired claims included (--sort: v0.28)
kata ready --owner <you> --agent             # what your actor already holds
kata meta get <ref> --agent                  # work.attention, work.attention_msg, work.branch
```

- Build the queue from both `ready` lists: earlier sessions ran as the same actor, so their unfinished claims show only under `--owner`. Use `ready`, not `next`: `next` keeps returning the issue you skipped.
- Take a parent only after its open children.
- Read `work.attention` before taking an issue:
  - `needs-human` with "claim expired without hand-off" or "session ended without hand-off": the agent went quiet. Take it with `kata meta set <ref> work.attention ok --if-value needs-human` (if another session took it first, this fails: move on), then claim it (`--ttl 2h`, without `--if-unowned` when your actor still holds it; exit 5 means someone else got it, so move on), `kata meta unset <ref> work.attention_msg`, and read its comments and `work.branch`.
  - Any other `needs-human`, and every `stuck`: a hand-off to a person. Skip it; under kata-plugin, its own hand-backs are the exception (below).
  - `ok` or unset on an issue your actor holds: another live session may be on it (tern-kata agents and other sessions' subagents claim as your actor). With `assignment_expires_on` in `kata status`, leave it: a dead session stops renewing and kata flags the issue at expiry. An untimed claim never expires: check `tern-kata agents --issue <ref>` and the issue's last activity, then ask the user before taking it; a headless run leaves it and names it in its final message.
- Claim with `--if-unowned --ttl 2h`, then set `work.attention` to `ok`; on exit 5 take the next issue.
- Stop when neither list has an issue you may take, and report the ones you left and why.
- Under kata-plugin, also follow its queue rules in [`coordination.md`](coordination.md) ("Under kata-plugin"): they leave plan tasks and session parents alone and resume the plugin's `needs-review` hand-backs.

## Attachments

```bash
kata docbank attachments ls <ref> --agent             # id, name, media type, size
kata docbank attachments get <ref> <id> -o <path>     # <id> may be a unique suffix; get into a temp dir outside the repo
kata docbank attachments add <ref> <file>... --agent  # prints each attachment id
```

- `docbank_not_configured` means the daemon has no Docbank: tell the user that is what's missing.
- Setting it up only when the user asks: `kata docbank setup` (Docbank on this machine) or `kata docbank setup --url <https url> --key-file <file>` (someone else's). The key goes only in a file only the user can read, never on a command line. It restarts the kata daemon, which interrupts the user's open Panes, and without `--yes` it asks y/N on a terminal: get their agreement to the restart, then pass `--yes`. A refusal because the daemon already has a different `[docbank]` section (an install set up by tern-kata 0.10 has a loopback `url` kata never starts) is the user's to settle: they remove or edit that section, then rerun. Plain HTTP to a Docbank on a trusted private network is beyond `setup`: the user writes the whole `[docbank]` section by hand with `trust_private_network = true` and restarts the daemon.
- Attach the evidence behind a bug, finding or close, then cite the attachment's name and id. Adding a name the issue already has makes a second attachment; `rm` unlinks and keeps the bytes.
- Older issues may carry `tern-kata.attachment.<name>` or `attachment.<name>` keys holding `{"host", "path"}`: read the file at `path` when `host` matches `hostname` (any case), otherwise tell the user where the file is. Never write those keys.
