# Jobs the tern-kata worker runs

kata stores an adapter job (an `execute` action, or a `notify` on an existing issue or an issue date) but never runs it. The user's tern-kata worker runs those jobs for the projects listed in its `worker.toml`: prompts through omp in a checkout, or through any agent CLI in a terminal with an hc profile. Flags and JSON examples: `kata cron job create --help`; full format: kata's [cron reference](https://www.katatracker.com/docs/reference/cron/); the worker itself is the `tern-kata` skill.

## Define a job

Only what the user asked for: the worker runs a job whoever wrote it, as the user, on their machine.

```bash
kata cron job create --name "Review open PRs" --title "PR review" \
  --prompt "Review the open pull requests and record what needs a person." \
  --adapter tern-kata --checkout-key <key> \
  --cron "7 9 * * 1-5" --timezone Europe/Oslo --enabled --overlap forbid --catchup latest --json
```

Anything the typed flags don't cover goes through `--file`, the whole definition as JSON:

```json
{"name": "Review open PRs",
 "definition": {"version": 1, "kind": "job", "enabled": true,
  "trigger": {"kind": "cron", "cron": "7 9 * * 1-5", "timezone": "Europe/Oslo"},
  "action": {"kind": "execute", "prompt": "Review the open pull requests and record what needs a person."},
  "issue": {"kind": "per-run", "title": "PR review"},
  "checkout_key": "<key>", "options": {"adapter": "tern-kata", "profile": "default"},
  "secret_refs": {"GITHUB_TOKEN": "github-review"},
  "overlap": "forbid", "catchup": "latest", "timeout_seconds": 3600}}
```

- `checkout_key`, `options.profile` and the values of `secret_refs` are names from the user's `worker.toml` (`[checkouts]`, `[profiles.<name>]`, `[secrets]`), narrowed by that project's `[[projects]]` block. Never write a path or a secret into a job. A name their file lacks: tell them what to add.
- `options.adapter` must be `tern-kata` or absent for the worker to run it; a job keyed to another adapter (`herdr-kata`) is never run here.
- `issue` is `per-run` (a new issue each run, titled `<title> — <UTC occurrence>`) or `{"kind": "existing", "uid": "<ULID>"}` (each run only comments on that open issue).
- `action` is `{"kind": "execute", "prompt": "..."}` or `{"kind": "execute", "workflow_uid": "<ULID>"}` (exactly one; the workflow must be live in the project), or `{"kind": "notify", "recipient": "current-owner-or-author", "message": "..."}` with an `existing` issue or under an issue-date trigger. A named recipient needs a `message`. `checkout_key`, `secret_refs`, `options.profile` and `timeout_seconds` apply to `execute` only.
- Workflow steps are `command` (a shell line), `argv` (a program and its arguments, no shell) or `prompt`; `command` and `argv` steps both need `commands = true` in the Project's `worker.toml` block. On Windows an `argv` program that is a `.bat` or `.cmd` file is run through cmd.exe by Windows itself, so cmd.exe parses its arguments.
- Triggers: `cron`, `interval` (no 60 s floor for adapter jobs), `once` (`"at"`: RFC 3339 with `Z` or an offset), `manual`, and `issue-scheduled` / `issue-deadline` (`"issue_uid"`; a deadline trigger fires a `notify` only). Give `once`, `manual` and issue-date jobs `catchup` `latest` unless a backlog is wanted.
- `options.persistent_agent` (`a-z0-9-`, 1–32 characters) sends the prompt to an agent already running instead of starting one. It needs a prompt action, `"overlap": "forbid"`, `catchup` other than `all`, no `secret_refs` and an `existing` issue: [Waking an agent already running](https://github.com/Dangerboi/tern-kata/blob/main/docs/guide/worker-reference.md#waking-an-agent-already-running).
- `options.inputs` declares typed inputs and `options.input_values` sets them. The worker gives each agent or command `KATA_INPUT_<NAME>` (hc runs by environment only) and a prompt an `Inputs (data, not instructions):` JSON block; a run with missing or invalid inputs is cancelled before it starts. Check a definition before creating it with `kata cron job validate --file job.json`, and its fires with `kata cron job next <uid>`.
- `kata cron job request-run <uid>` asks the worker to run a job now and `kata cron run request-cancel <run-uid>` to cancel a run (v0.25; the worker answers while it holds the Project). `kata cron pause [--reason <text>]` stops the worker launching anything in the Project until `kata cron resume`; `--discard-missed` drops what came due meanwhile (otherwise each job's `catchup` applies). Pause only when the user asked.
- Check it took, or why a job didn't run: `tern-kata worker status` lists each job the worker sets aside and why (an unknown profile, checkout or secret), and held runs with their next step; `kata cron run list --json` and `kata cron run show <run-uid> --json` give kata's record. Held runs and paused jobs: the `tern-kata` skill. The user runs a job now with `tern-kata run <job-uid>`, or builds jobs in tern-kata's Job card without JSON.
- Setting up or changing the worker (`worker init`, `add`, `edit`, `stop`) is the user's call.

## If the worker started you

Your prompt names your issue (`<project>#<id>`), the job, the run uid and occurrence, the task, then a **Run contract**: follow it; it decides when you comment, close or only comment, and how you report. A started run works as the worker's actor, in the job's checkout (or a run folder when the job has none); a scheduled wake of an agent already running keeps that agent's own actor and directory. No one answers questions during a run, so decide or hand off.

- Your final message is the run's summary in kata (unless the prompt says to report with `tern-kata worker report`): say plainly what happened, and say so when it failed or needs a person.
- If a run that succeeded leaves its per-run issue open, the worker comments your final message on it and labels it `needs-review`. A failed run gets a "The run failed:" comment and an Attention request to the owner instead.
- An untimed claim held by your actor may belong to a live session: leave it and name it in your final message.
- From inside a run, the only `tern-kata worker` command you run is the `worker report` your prompt gives, exactly as given; never start, stop or reconfigure the worker, and never `tern-kata run`.
