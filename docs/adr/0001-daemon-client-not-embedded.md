---
type: Architecture Decision Record
title: "Talk to the kata daemon; never embed kata"
description: "tern-kata reads and writes kata only through the running daemon's HTTP API with its typed client, never by embedding the kata module."
status: stable
generated: { by: codex/gpt-6.1-terra, at: "2026-12-19T18:50:45Z" }
---

# Talk to the kata daemon; never embed kata

tern-kata reads and writes kata only through the running daemon's HTTP API, using the typed client `go.kenn.io/kata/pkg/client`. It does not embed `go.kenn.io/kata`, even though that module is importable and would remove the daemon dependency.

Embedding constructs a `kata.Service` that owns its own storage handle. Running one beside the daemon that the CLI, agents and `kata tui` already use would mean two writers on one database, or a second database nobody else sees. kata's architecture treats the daemon's HTTP service as the single access path, so every client sees the same validation, actor attribution, event ordering and hooks.

## Consequences

- A daemon must be running; tern-kata never starts one, with exactly one exception below. We find it with kata's own `client.Discover` for the workspace, which picks the daemon and its credentials and handles Unix sockets. With no reachable daemon the Pane shows kata's message plus a hint to start the daemon or run `kata doctor`. The daemon's kind (local or remote) comes from `Client.Discovered()`.
- The exception: when the user deliberately switches the Pane to a local entry of the daemon catalog on the Daemons Page and that daemon is stopped, the Daemon gateway starts it, as `kata tui` does. It does so through kata's client: `client.Discover` with the entry's name as `Daemon` and the `kata` program as `StartWith`, which runs `kata --daemon <name> daemon recover` for a profile (an entry with a `home`) and `kata daemon start` for an entry without one, and refuses a profile whose storage is gone or whose instance is not the pinned one rather than creating an empty database. Nothing else starts a daemon: not launching the Pane, not a reconnect, not a failed read, not a remote entry.
- The Daemons Page lists the catalog with `client.DaemonCatalog`, and a switch to a local entry connects with `client.Discover` (`Daemon` set), which picks the entry's address and credentials; a switch to a remote entry connects with `client.NewForTarget` at the entry's `url` with only the token the entry itself carries, never `KATA_AUTH_TOKEN`. Still read straight from `<KATA_HOME>/config.toml` by one interim module in the data package, because kata's client does not expose them: an entry's `url`, `token_env`, `token_file`, inline `token`, `allow_insecure`, `home` and `instance_uid`, and `[tui].confirm_quit`. The agent route needs them to build a started agent's environment, a remote entry and a federation hub are reached with only their own entry's token (`Discover` with a name would let `KATA_AUTH_TOKEN` replace a remote entry's token and send the local daemon's token to a remote host) and its `url` goes into a join, a connection's catalog entry is told apart from another by them, and the Pane's quit prompt follows `confirm_quit`. A missing file is an empty catalog; an unreadable one is an error naming the path. Replace the module once `pkg/client` exposes them. The workspace's `.kata.local.toml` pin is likewise read again, because `Client.Discovered()` reports only whether the daemon is remote, not which entry was chosen.
- Live updates come from the daemon's durable event stream, not in-process callbacks.
- Upstreaming into kata later swaps only the data layer; model and view stay unchanged.
- Tests may run kata's service in process (`kata.New` served by its `Handler()` behind `httptest`) with a temporary database per test. The two-writers problem does not arise for a database only the test owns. The shipped program never does this.
