# Coordinating subagents and inbox requests

Flags: `kata wait --help`, `kata notify --help`, `kata inbox --help`.

## Under kata-plugin

kata-plugin mirrors your todo plan into kata and binds subagents to it. It is running when a `<kata_todo>` block is in your context, or a todo or plan tool says it is backed by Kata (on some hosts the block appears only once a plan exists). What its block and its tool results say in your session comes first; the rules below are the ones a lead needs.

Delegating:
- No `kata create` per slice and no `kata claim` in a subagent: put the work in your plan, and the plugin creates, claims and assigns.
- A subagent's task text names exactly one plan item (its exact title in quotes, or its ref) or one ticket, and nothing that names a sibling. A task that names nothing runs untracked, and its report goes on the plan parent. For an existing ticket, name its qualified ref (`<project>#<id>`); a plan item `<project>#<id>: <action>` tracks it in your plan too, except on pi, where subagents don't bind ticket items and only the ref in the task text counts. The plugin claims it for the subagent.
- A bound subagent closes its own issue. One that leaves it open is handed back to you: a comment, the `needs-review` label, an inbox notice, and usually `work.attention` `needs-human` with "Subagent <name> … without closing its issue; review its report and verification." Task text that says "leave the Kata issue open" makes a normal exit leave only the comment.

Working a ready queue, on top of the kata skill's queue rules:
- Leave plan tasks out of the unowned list: `kata ready --unowned --no-label kata-plan --agent`. Without the flag, other sessions' pending plan tasks look like free work.
- Issues labelled `omp-session`, `pi-session`, `opencode-session` or `claude-session` are a session's automatic parent, not work: don't take them. Report one still open after its children closed.
- Skip a plan task whose `todo.session` metadata names another session while the task is open and in progress or blocked, unless the user says that session crashed or was killed: then on omp the user runs `/todo takeover <task>`, and on other hosts you pass `takeover: true` to the plan tool. Skip issues in your `--owner` list that a teammate of another live session holds.
- Resume a hand-back instead of skipping it while `work.attention` is `needs-human` with the plugin's "Subagent … without closing its issue" sentence: read the delegate's report, then close the issue with your own evidence or delegate it again. To claim it again, use `kata claim <ref> --ttl 2h` without `--if-unowned`, since your actor still holds it. On omp, first run `kata meta set <ref> work.attention ok` in your own shell, alone or as the last command of an `&&` chain: followed by `;`, behind `||`, piped or in the background, the plugin can't see it succeed and leaves your attention off until your next claim. If someone has since written a question there, leave it and report it.

## Fan-out / join without it

1. One child per slice, capturing refs:
   ```bash
   ref=$(kata create "<slice>" --parent <epic> --meta work.branch=<branch> \
         --idempotency-key <epic>-<slice> --body-file /tmp/slice.md --json | jq -r .issue.short_id)
   ```
2. Hand each subagent its ref and a name. It claims only its own child and is the only writer of that child's `work.*` keys; the coordinator reads them. Your environment variables may not reach a subagent (on omp they don't), so it passes `--teammate <name>` on every kata write.
3. Before yielding, each subagent closes its child or sets `work.attention` and `work.attention_msg` to a hand-off.
4. Join:
   ```bash
   kata wait <ref1> <ref2> --until attention --any --timeout 300s --json
   ```
   - `--until closed` (default), `attention` (any non-ok), `needs-human`, `stuck`, or `reply`. A close satisfies every mode; `results[].reason` says which.
   - `--all` (default) waits for every ref, `--any` for the first.
   - `--timeout 0` (the default) waits forever: always set one. A timeout exits **8** and lists `pending`.
   - With `--any`, an issue kata can no longer read is listed under `abandoned`; with `--all` it aborts the wait.

## Inbox requests

```bash
kata notify <ref> --to <actor>[/<teammate>] --message "<reason>" --agent
kata inbox --for <actor>[/<teammate>] --agent        # --all: every project on the daemon
kata notify <ref> --to <actor>[/<teammate>] --clear --agent   # after handling it
```

- Reading doesn't clear a request. One request per issue and recipient; a new `notify` replaces it unless `--no-replace`, which keeps the unread one and fails naming its sender (`notification_held`; v0.25). `--clear --if-from <actor>` clears only a request that actor sent. `--message` is required (1024 bytes max) unless `--clear`.
- Addresses match exactly: `coordinator` does not see `coordinator/<teammate>`. `--for` defaults to `$KATA_INBOX_USER`.
- `--broadcast [--teammates]` instead of `--to` reaches everyone on the issue and its open children (up to 50); use it only when all of them need to know.

Ask for an answer to one comment and block until it comes:

```bash
kata notify <ref> --to <actor>[/<teammate>] --re c:kkkdm5 --message "<what you need answered>" --agent
kata wait <ref> --until reply --timeout 30m --agent
```

- The addressee's typed reply (`kata comment --reply`, `--confirm`, `--refute`, `--supersede`) clears the request and notifies you; `wait` then returns with reason `reply`. Requests already in your inbox are the baseline.
