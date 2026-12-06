# Coordinating subagents and inbox requests

Flags: `kata wait --help`, `kata notify --help`, `kata inbox --help`.

## Under kata-plugin

kata-plugin ([Dangerboi/kata-plugin](https://github.com/Dangerboi/kata-plugin)) mirrors your todo plan into kata and binds subagents to it. It is running when a `<kata_todo>` block is in your context, or a todo or plan tool says it is backed by Kata (on some hosts the block appears only once a plan exists). Then delegate by its plan rules: no `kata create` per slice and no `kata claim` in a subagent; the plugin creates, claims and assigns. Host references: [oh-my-pi](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/oh-my-pi.md#delegates), [pi](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/pi.md), [OpenCode](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/opencode.md#delegates), [Claude Code](https://github.com/Dangerboi/kata-plugin/blob/main/docs/reference/claude-code.md#delegates).

## Fan-out / join without it

1. One child per slice, capturing refs:
   ```bash
   ref=$(kata create "<slice>" --parent <epic> --meta work.branch=<branch> \
         --idempotency-key <epic>-<slice> --body-file /tmp/slice.md --json | jq -r .issue.short_id)
   ```
2. Hand each subagent its ref and a name. It claims only its own child and is the only writer of that child's `work.*` keys; the coordinator reads them. Environment variables don't reach subagents, so it passes `--teammate <name>` on every kata write.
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

- Reading doesn't clear a request. One request per issue and recipient; a new `notify` replaces it. `--message` is required (1024 bytes max) unless `--clear`.
- Addresses match exactly: `coordinator` does not see `coordinator/<teammate>`. `--for` defaults to `$KATA_INBOX_USER`.
- `--broadcast [--teammates]` instead of `--to` reaches everyone on the issue and its open children (up to 50); use it only when all of them need to know.

Ask for an answer to one comment and block until it comes:

```bash
kata notify <ref> --to <actor>[/<teammate>] --re c:kkkdm5 --message "<what you need answered>" --agent
kata wait <ref> --until reply --timeout 30m --agent
```

- The addressee's typed reply (`kata comment --reply`, `--confirm`, `--refute`, `--supersede`) clears the request and notifies you; `wait` then returns with reason `reply`. Requests already in your inbox are the baseline.
- A typed reply already notifies the comment's author: never send a second `notify` for it.
