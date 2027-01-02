---
type: Reference
title: Worker reference
description: Worker configuration, execution, state and recovery details.
generated: { by: omp/claude-opus-5-6, at: 2027-01-02T17:37:26Z }
---

# Worker reference

Details behind [the worker](worker.md): every `worker.toml` key, how the worker checks its route to kata, where it keeps state, what a run does, and how to recover. Read the trust note in the worker guide before listing a Project.

## `worker.toml`

The file is decoded strictly (an unknown key is an error) and read once at start. It holds no kata address or credential.

| Key | Meaning |
|---|---|
| `executor` | Required. A unique, stable name for this machine's worker. |
| `actor` | Optional. Author of runs and Issues; default `$KATA_AUTHOR`, `$USER`, then git `user.name`. |
| `[limits]` `max_active_runs` | Optional. Runs at once across all Projects, 1 or more; unset means each Project's capacity only. An explicit `0` is refused. |
| `[limits]` `default_timeout` | Optional. Timeout when a job sets none; a job's `timeout_seconds` overrides it, up to `max_timeout`. Unset, it is 2h, or `max_timeout` when that is shorter. |
| `[limits]` `max_run_prompts` | Optional. The most prompts one run may send, 1 to 100; default 12 (an explicit `0` is refused). It is frozen into a run when the run is prepared. A workflow that could send more (prompt steps plus their retries) is refused. The cap is global: a profile has none of its own. |
| `[limits]` `pause_after_failures` | Optional. How many runs of one job recorded `failed` in a row pause it; default 3, `0` turns pausing off. See [Paused jobs](#paused-jobs). |
| `[limits]` `max_timeout` | Optional. The longest timeout a job may ask for; a job over it is set aside. |
| `[[projects]]` `name` | A kata Project; listing it trusts it. |
| `[[projects]]` `capacity` | Runs at once for the Project; default 3 when unset, an explicit `0` is refused. |
| `[[projects]]` `actor` | Optional. Overrides the worker's `actor` for this Project; the order is Project `actor`, then top-level `actor`, then the default. |
| `[[projects]]` `checkouts` | Optional allowlist of checkout keys; default all. The Job card's checkout picker offers only these. |
| `[[projects]]` `profiles` | Optional allowlist of profile names; default all. The Job card's profile picker offers only these. |
| `[[projects]]` `secrets` | The `[secrets]` names this Project's jobs may use. Unlike `checkouts` and `profiles`, an empty or missing list allows none; a job naming an unlisted secret is set aside, and a name `[secrets]` does not define is refused at load. `tern-kata worker upgrade` adds the names the Project's jobs use (see [Upgrading](#upgrading-an-existing-worker-config)). |
| `[[projects]]` `commands` | `true` lets the Project's workflows run command steps (`sh -c`) and argv steps (a program and its arguments, run directly with no shell); default `false`. A job whose workflow has a command or argv step is set aside without it. `tern-kata worker upgrade` adds it when a workflow has one. |
| `[checkouts]` | A job's `checkout_key` mapped to an absolute directory. |
| `[profiles.<name>]` | A job's `options.profile` (default `default`); `default` is required. Keys: `command`, `model`, `thinking`, `args`, `extensions`, `max_cost` (see [cost and cost cap](#cost-and-cost-cap)). `extensions` picks the omp extensions a run loads: `"none"` (default when the key is missing: `--no-extensions`), `"ambient"` (omp's own discovery, no flag; opt in) or a list of absolute paths (`--trusted-extension` for each; a relative path, an empty list, or a list beside `-e`, `--extension` or `--hook` in `args` is refused at load, naming the profile). `--no-extensions` turns off omp's native extension modules, ambient hook files (`~/.omp/agent/hooks` and project hooks) and installed plugins (marketplace and npm); skills, rules and MCP servers are unaffected, and explicit `-e`, `--hook` and `--trusted-extension` paths in `args` still load. A run that needs an extension or hook lists it (`extensions = ["/abs/path/ext.ts"]`) or sets `extensions = "ambient"`. With kata-plugin installed, an `"ambient"` run gets its todo takeover (issues for each task, up to 3 extra turns from its stop reminder); `worker doctor` warns of it for such a profile and suggests removing `extensions = "ambient"` or setting `"none"`; it looks where omp does (honouring `OMP_PROFILE`, `PI_PROFILE`, `PI_CONFIG_DIR`, `XDG_DATA_HOME` and a `--profile` in the profile's `args`), finds kata-plugin's extension under `@dangerboi/kata-omp` as well as `kata-omp`, checks the user's plugins and each checkout's project plugins (the project root found as omp finds it) and a run with no checkout, and says nothing for a profile whose `args` already hold `--no-extensions` or `--trusted-extension`. It also says nothing when omp would not load the extension: a lock entry without `enabled: true`, a package without an omp manifest, a name a checkout's `plugin-overrides.json` disables (in `.omp`, `.claude`, `.codex` or `.gemini`), or one in omp's `disabledExtensions` setting. Whatever the key says, a profile whose `command` is omp also loads tern-kata's own extension from the run's folder, which names the run's session to the agent's `kata close` (see [Transcript links on closes](agents.md#transcript-links-on-closes)). |
| `[profiles.<name>]` `kind` | `"omp"` (default) or `"hc"`. An hc profile runs its agent as a terminal in an hc session and takes only `argv` (required: the agent's command line, `argv[0]` absolute or a name on `PATH`), `model` and `model_flag` (each needs the other: the run appends `<model_flag> <model>`); an omp profile refuses `argv` and `model_flag`. See [hc profiles](#hc-profiles). |
| `[hc]` | Optional. `session`: the hc session hc profiles run in, 1 to 64 of `A-Z a-z 0-9 . _ -`, default `default`. `bin`: the hc program, absolute or a name on `PATH`, default `hc`. |
| `[secrets]` | A job's `secret_refs` name mapped to where the value lives; never a literal. |

<details>
<summary>A fully commented single-Project example</summary>

```toml
executor = "laptop"            # required: a unique, stable name for this machine's worker
actor    = "dangerboi"         # optional: author of runs and Issues; default $KATA_AUTHOR, $USER, git user.name

[limits]                       # all optional
max_active_runs = 4            # across all Projects; unset = each Project's capacity only
default_timeout = "2h"         # a job's timeout_seconds overrides it, up to max_timeout
max_timeout     = "8h"
max_run_prompts = 12           # most prompts one run may send; 1 to 100, default 12
pause_after_failures = 3       # failed runs in a row that pause a job; default 3, 0 = never pause

[[projects]]
name      = "tern-kata"        # a kata Project; it is trusted
capacity  = 3                  # runs at once; default 3
actor     = "dangerboi"        # optional: overrides the worker's actor for this Project
checkouts = ["tern-kata"]      # optional allowlist of checkout keys; default all
profiles  = ["default"]        # optional allowlist of profile names; default all
secrets   = ["github-review"]  # secrets its jobs may use; default none
commands  = false              # true lets its workflows run command steps; default false

[checkouts]                    # a job's checkout_key -> absolute directory
tern-kata = "/home/me/Code/tern-kata"

[profiles.default]             # a job's options.profile (default "default"); this one is required
command  = "omp"
model    = "anthropic/claude-sonnet-5-5"
thinking = "medium"
args     = []                  # extra arguments, e.g. ["--profile", "worker"] to isolate omp's own state
# max_cost = 5                 # the most one run may spend, in US dollars
# extensions = "none"          # "none" (default: --no-extensions), "ambient" (omp's own discovery, loads kata-plugin's todo takeover), or ["/abs/path/ext.ts"]

[secrets]                      # a job's secret_refs name -> where the value lives; never a literal
github-review = { file = "~/.config/tern-kata/github-review" }   # a private (0600) regular file
# token = { env = "GITHUB_TOKEN" }
```

</details>

### Daemon, pins and secrets

- The worker finds the daemon the way the Pane does: `KATA_SERVER`, `.kata.local.toml` in its working directory, then the default local daemon.
- It refuses a Project whose uid, daemon instance, authenticated actor, actor or executor differs from what it saw at first start (`state/projects/<uid>/pin.json`). A Project whose pin cannot be saved is not served.
- A secret may not name kata's own credential (`KATA_AUTH_TOKEN`, `KATA_AUTH_TOKEN_FILE`, or a file inside kata's home), and a secret file must be a regular file owned by you with mode 0600.
- A step may print a secret it was given. The worker masks each secret value of 8 bytes or more as `***` in the run summary, step summaries, hold details and journal it sends to kata or saves; a shorter value is left alone, since masking it would hide ordinary words. The step's own `output.log` and `stderr.log` in the state folder are not masked.

## Writing `worker.toml`

`worker init`, `worker add`, `worker edit` and the Worker card's Set up, Serve this Project and Edit all write through one checked path, so a file that would not load is never written.

- **Check.** The new text goes to a temporary file in the same folder and is checked with the worker's own strict loader (the one it applies at start). Only a file that loads is renamed into place, with mode 0600; otherwise the error says why and the old file stays.
- **`init` and Set up** write a new file, refusing when one exists or when the directory is not bound to a Project. Values come from `--executor`, `--actor`, `--command`, `--model` and `--thinking` (or the card's fields); one left out keeps its default; a value the loader refuses is refused naming it. The file holds, in this order, with short comments:
  1. a header comment with the trust note;
  2. `executor = "<hostname>"`, the machine's hostname lowercased with every character outside `a-z 0-9 _ -` replaced by `-` (or the `--executor` value);
  3. a commented-out `# actor = "..."` showing the default the worker would use (or `actor = "..."` when set);
  4. a commented `[limits]` example;
  5. a `[[projects]]` block for this Project with `capacity = 3` and `checkouts = ["<key>"]`, so the Project's jobs may use only its own checkout;
  6. `[checkouts]` with `<key> = "<absolute checkout>"`;
  7. `[profiles.default]` with `command = "omp"`, `model` and `thinking` as commented examples (or set when given) and a commented `args` example;
  8. a commented `[secrets]` example.
- **`add` and Serve this Project** refuse when there is no file, the directory is not bound, or the Project is already listed (the message names it). They append a `[[projects]]` block with the same three keys as `init`, put the checkout line inside the existing `[checkouts]` table (creating the table at the end when absent) and leave every other line and comment byte for byte unchanged.
- **The checkout key** is the Project name lowercased, every character outside `a-z 0-9 _ -` replaced by `-`. If `[checkouts]` already has that key for another directory, `-2`, `-3` and so on is appended; the same key and directory is reused. The checkout is the directory holding the Binding's `.kata.toml`.
- **`edit` and Edit** work on a temporary copy, which both open in `$VISUAL`, else `$EDITOR`, else `vi` (the card as a `.toml` file); with none of them the card says so without leaving the Pane. The result goes through the same check, and is refused when `worker.toml` changed while you edited it: the command names the file holding your edit, the card keeps the text, reads the file again and says it lacks that change, so `E` and a further save replace the file deliberately. A result that does not load reopens the editor on your text with the problem as `#!` comment lines at the top, stripped again before the next check; the card instead names the problem and keeps your text for the next `E`. An unchanged (line endings aside) or empty result changes nothing.
- A running worker reads the file only at start: [stop it](#stopping-the-worker) to apply a change.

### Upgrading an existing worker config

`secrets` and `commands` are closed by default, so a `worker.toml` written before they existed sets aside every job that uses a secret or a command step. `tern-kata worker doctor` ends with a note suggesting the fix when that is the reason a job is set aside. `tern-kata worker upgrade` (no operands) gives those jobs what they had before:

- For each `[[projects]]` table it reads the Project's jobs and the workflows they run from the kata daemon. A table with no `secrets` key gets `secrets = [...]`, the sorted names the jobs use that `[secrets]` defines; a table with no `commands` key gets `commands = true` when a workflow has a command or argv step. A key you wrote is never changed, even `secrets = []` or `commands = false`: what the jobs need beyond it is printed instead, as is a secret a job names that `[secrets]` does not define (it is not added, since the file would not load).
- Every other line of the file stays byte for byte. The new lines go after the last key of the table. A file that lists Projects some other way than `[[projects]]` tables (an inline `projects = [...]`) is refused with a request to edit it by hand.
- It is all or nothing: if any listed Project is missing from kata or its jobs or workflows cannot be read, the error names it and nothing is written. The result goes through the same check and atomic write as `worker edit`. It prints one line per Project changed, one per need it could not meet, and then that `worker.toml` is unchanged, or that it was written (a running worker reads it only at start: `tern-kata worker stop` makes it reload).

## Stopping the worker

`tern-kata worker stop [--now]` and the Worker card's restart choice send one `stop` request over the worker's control socket.

- **When idle (default).** The worker stops admitting: scheduled occurrences, `run` requests and resumes are refused with "the worker is stopping". It lets the runs in flight finish and report to kata, then exits with status 0. It does not wait for a run an earlier worker left in a Project this worker has not been able to look up in kata since it started; the next start goes on with it. Nor does it wait for a [quarantined](#quarantine) run nothing drives. Held runs do not count as in flight, and `worker abandon` is still accepted, since it ends a run instead of starting one. `worker status` shows the stopping state and how many runs it waits for.
- **`--now`.** It ends at once. A run whose agent was running is held `interrupted` and is resumable, exactly as after a terminate signal. A run of an [hc profile](#hc-profiles) is the exception: its terminal keeps running and the next worker watches it again. Sent during a drain, it upgrades the drain.
- **Leases.** A stopped worker does not release its Projects' leases; its next start renews them.
- **A fresh worker.** The command prints the mode, the runs in flight and whether one follows: only the plugin's supervision starts it, so a worker started by hand, or one with `worker.manual` beside `worker.toml`, stays stopped. With no worker running the command says so and exits 1.

## Running the worker as an OS service

Where Tern's [supervision](worker.md#supervision) is not wanted, `tern-kata worker service` hands the worker to the OS supervisor, on Linux and macOS:

```sh
tern-kata worker service install     # write the unit or agent, load it and start the worker
tern-kata worker service status      # the file, the program it runs and the supervisor's state
tern-kata worker service uninstall   # stop it and remove the file
```

- **Linux** writes the systemd user unit `tern-kata-worker.service` in `$XDG_CONFIG_HOME/systemd/user` (else `~/.config/systemd/user`), runs `systemctl --user daemon-reload`, `enable` and `restart`, and restarts the worker 5 seconds after a failure. `restart` starts a stopped worker and restarts a running one, so running `install` again puts a changed unit into effect. A user unit stops when you log out: `loginctl enable-linger $USER` keeps it running, as `install` reminds you.
- **macOS** writes the launchd agent `~/Library/LaunchAgents/io.github.dangerboi.tern-kata-worker.plist`, loads it with `launchctl bootstrap` (booting out a loaded one first), starts the worker at load and restarts it unless it exited cleanly. Its output goes to `worker.log` in the state folder.
- Both run `tern-kata worker` in the foreground from this binary's resolved path, with the `PATH` of the shell that ran `install`, so a profile's command found there is found by the service. Run `install` again after changing `PATH`.
- A clean exit is not restarted, so `tern-kata worker stop` ends a service worker until you start it again (`systemctl --user start tern-kata-worker`, or `launchctl kickstart gui/$UID/io.github.dangerboi.tern-kata-worker`).
- Tern's supervision and the service would both start a worker, and only one gets `worker.lock`. `install` warns while supervision is on: create `worker.manual` beside `worker.toml` (see [Turning supervision off](worker.md#turning-supervision-off)).
- On any other system, Windows included, the command refuses: Tern starts and restarts the worker there.

## Route checks

The worker checks its route to each Project when its event stream (re)connects, before each admission and each report (a passing check is reused for 5 seconds) and every 5 minutes.

- A daemon that stops advertising `cron_v1`, answers for another Project or is another instance admits nothing and delivers nothing for that Project until a check passes. The check is retried after 30 seconds, doubling to 5 minutes.
- The worker makes at most four kata calls at once, each with a 60-second deadline, and resolves two Projects at a time at start.
- A Project you remove from `worker.toml` has its saved reports delivered and its lease released at the next start.
- A checkout key that is not a portable name (1 to 256 letters, digits, `-`, `_`, `.`, not `.` or `..`) still loads, but the Job card cannot save it and does not offer it; `worker doctor` warns of it.
- `worker status` and `worker doctor` list each job the worker sets aside, with its reason (an unmapped profile, checkout or secret, a timeout over `max_timeout`, a workflow it does not run, a trigger it cannot schedule), and warn of a per-run Issue job that creates more than 24 Issues a day. Neither stops any other job.
- A cron trigger whose expression starts with a `CRON_TZ=` or `TZ=` directive runs in the directive's zone, even when the trigger's `timezone` names another, as kata runs an adapter job; without a directive it runs in the `timezone`. A job that a worker before 0.18.1 set aside for such a directive starts at the moment the worker first schedules it, with no catch-up of the days it was set aside. The worker saves in the job's checkpoint that it is set aside, so a job fixed after being set aside starts at that moment whether or not the worker restarted in between. Any job whose trigger the worker cannot schedule, not only one with a directive, starts at the moment it can be scheduled again. A job set aside for another reason (an unmapped profile, checkout or secret, say) stays scheduled and is reported as a problem, so the no-catch-up rule does not apply to it. Going back to 0.18.0 and forward again usually keeps the mark: 0.18.0 saves a checkpoint only when a job changes and ignores the mark. The time it was set aside is replayed only if 0.18.0 rewrote that job's checkpoint.
- A job may name its adapter in `options.adapter`; tern-kata answers to `tern-kata`. A job without the key, or keyed `tern-kata`, runs as before. A job keyed to any other name belongs to that adapter: the worker neither schedules it nor runs it on request, and `worker status` and `worker doctor` list it with `its options.adapter names "<name>", not tern-kata`. The Job card sets the key and gives new adapter jobs `tern-kata`.
- `worker status --json` prints the status as the worker's control socket answers it, for scripts: the same fields as the text, named as in the worker's Go `Status` type (`Executor`, `Projects`, `Runs`, ...). A run carries its Issue's ref `Issue` and `IssueTitle`, the title as the run found it when it started. A held run carries `Held`, its reason code `Hold`, `Detail`, and `HoldLine`, the hold as the one sentence the Issue comment and the Attention request use; the plugin's worker widget reads `HoldLine` for its card and tooltip, `Issue`, `IssueTitle`, `Job` and `EndedAt` (when the run was held) for the card's run lines, and `UID`, `Resumable` and `Abandonable` for the card's Resume and Abandon buttons.

## Kata's cron controls

kata lets a person control what a Project's worker runs; the worker reads each from the Project's job listing and cron capabilities and honours it. [ADR-0023](../adr/0023-kata-cron-controls-pause-discard-execution-inputs.md) has the reasoning.

- **Project cron pause.** While the Project's cron is paused in kata (`kata cron pause`), the worker admits nothing: scheduled occurrences, Run now and `tern-kata run`, requested runs and resumes of held runs are refused with who paused it, since when and why. `worker status` names the pause (`Project <name>: Project <name>'s cron is paused in kata by <actor> since <time>: <reason>`) and `worker doctor` warns of it. While it is paused the worker plans nothing, so no occurrence is dropped or reported; after `kata cron resume` each job's `catchup` rule applies once (a dropped occurrence is then one grouped report) and what it keeps runs; `kata cron resume --discard-missed` drops them (next point). A pause the worker cannot read still pauses, until it is paused or resumed again.
- **Discard cutoffs.** `kata cron resume --discard-missed` and `kata cron job resume --discard-missed` record, for each job, the instant through which missed occurrences were discarded. The worker drops every occurrence at or before it and reports nothing: a person decided. It logs `job "<name>": N occurrences at or before <instant> discarded in kata`. A cutoff the worker cannot read sets the job aside ("its discard cutoff in kata is unreadable; discard missed runs again to repair it").
- **Execution policy.** A daemon that holds a replicated Project decides which jobs it executes for the member: all, none (`replica_execute` is `none`) or only the jobs the member created (`owned`). Like kata, the worker exempts notify jobs, and under `owned` it checks the author of the job and of the workflow the job runs. A job the policy keeps from running is set aside with the reason, listed by `worker status` and `worker doctor`, and not reported to kata (kata would refuse the report). If kata refuses a run with `cron_execution_not_enabled` anyway (the policy changed, or the replica lacks the definition), the run is held `execution_not_enabled` before kata saw it, the job is set aside until its definition or the policy changes, and nothing is retried. kata also answers the same code when it lacks the definition or holds a newer one; that is no policy, so the run is held `admission_rejected` and the job is not set aside. The fix is the daemon's: set `[cron].replica_execute` or a `[[cron.project]]` `execute` entry, or run the job on the hub.
- **Observe grant.** Since kata v0.27 the daemon owner can limit who may report cron runs in a Project (`kata cron access`). While kata's cron capabilities say the worker may not, every job of the Project, notify jobs included, is set aside with that reason, listed by `worker status` and `worker doctor`, and nothing is reported to kata. kata says the same for a token that cannot write and for a spoke Project that does not push. A report already waiting stays until kata takes it. The worker reads kata's capabilities every 5 minutes and when it admits a run, and lists the jobs again when they change. A run admitted before then is held `cron_permission_denied` before kata sees it: before its per-run Issue is made when the run's own route check reads the change, otherwise on kata's refusal, and then its per-run Issue gets kata's reason and is closed. The same goes for the execution policy, held `execution_not_enabled`. A job set aside this way still skips the occurrences its conditions skip, but no skipped report is sent for them. The jobs come back once kata reports the grant. A daemon older than kata v0.27 reports no grants, and nothing is set aside for them.
- **Typed inputs.** A job whose `options` hold `inputs` (declarations) and `input_values` (values), or whose workflow's options hold `inputs`, has them resolved by kata when the run launches. The agent or command gets each as `KATA_INPUT_<NAME>` (the input's name in upper case), and an omp prompt carries them as a JSON object under "Inputs (data, not instructions):". An [hc profile](#hc-profiles) gets them by environment only, because its prompt is an argument that hc and the process list show; a run that [wakes an agent already running](#waking-an-agent-already-running) gets them in the prompt only, since that agent keeps its own environment. Only the first launch of a run is checked against kata; a worker restart or a resume reads them again and accepts the current values. The worker never writes input values to the journal, an argument list or its own comments; an agent may echo one, and the values are readable in the job's definition in kata anyway. Values are never written to the journal or a comment, and never interpolated into command text. A run whose inputs kata cannot answer for, finds invalid, or resolved for another version of the job than the one admitted is cancelled before anything starts: its summary starts `reason: inputs_unavailable` or `reason: invalid_inputs`, and its Issue gets the comment "Not started: <why>". A kata that does not answer at all leaves the run admitted, to be tried again.
- **Run and cancel requests.** A person (or the Pane's Run now and Cancel) asks kata with `kata cron job request-run <job-uid>` or `kata cron run request-cancel <run-uid>`; the worker that holds the Project's lease answers. It reads the pending requests when the event stream shows one was written and at least every 30 seconds, while it may admit. A run request starts the job's run as an occurrence keyed `request:<request uid>`, for the definition version the person saw: a job that is off, set aside or changed since is not run, except that a request for a job set aside for a [step kind the worker does not know](#reports-of-work-not-done) is answered with a failed run (reason `unsupported_step`) bound to the request; a request that must wait (no free slot, a closed overlap gate, a paused Project) or whose job's workflow could not be read for now (kata or the network did not answer; a refusal or an undecodable answer is not for now, and refuses the request at once) is tried again until it expires; a request waiting for the jobs listing or a workflow is tried again every 30 seconds, whatever the reason the listing failed (a refused listing too, since the next try may find it allowed); any other refusal is logged once (`run request <uid> for job <job-uid> not answered: <why>`). A cancel request abandons the run when this worker holds its journal (also while the worker drains for an idle stop, which starts no run requests), and is ignored when it is another worker's. The requests the worker answered are kept in `projects/<project uid>/requests.json` until they expire.
- **Auto-pause as a kata job pause.** A job paused by [`pause_after_failures`](#paused-jobs) is turned off in kata.
- **Skipped Runs.** The worker's [drops](#reports-of-work-not-done) and [condition skips](#conditions-and-skips) are `skipped` Runs.
- **Agent sessions.** A run's observations list the omp sessions it used, each once (at most 64): a prompt job's, and each prompt step's with its step key. A run with an attempt under an [hc profile](#hc-profiles) or a program that is not omp says its list is incomplete.

## State and leases

State lives in `$XDG_STATE_HOME/tern-kata` (else `~/.local/state/tern-kata`):

- `worker.lock`: a second worker on the machine is refused;
- the control socket;
- each run's journal (`runs/<run uid>/run.json` with its prompt, session and output);
- the pins;
- each Project's skip records (`projects/<project uid>/skips.json`, see [Conditions and skips](#conditions-and-skips));
- each Project's answered kata run and cancel requests (`projects/<project uid>/requests.json`, see [Kata's cron controls](#katas-cron-controls)).

Across machines, the worker holds a lease for each Project in the Project's own kata metadata (`tern_kata.lease`, renewed every 3 minutes, expiring after 10). A Project whose lease another worker holds admits nothing here and `worker status` says which worker owns it. `tern-kata worker --takeover` moves it on purpose.

## Backing up and restoring

kata's backup and federation do not carry the worker's local state: its activation, checkout paths, secret mappings, run journals and the rest of the state folder stay on the machine. kata's own contract leaves them to the adapter, so this is the backup workflow for tern-kata.

**What to copy**

- `worker.toml` in tern-kata's config folder: the executor, the Projects served, profiles, checkouts and the `[secrets]` mappings (where each value lives, never the value).
- The state folder (see [State and leases](#state-and-leases)): `runs/`, `quarantine/` and `projects/<project uid>/` with its `pin.json`, `events.cursor` and `schedule/<job uid>.json` schedule checkpoints.

**What to leave out**

- `worker.lock` and the control socket (`worker.sock`): they describe a running process and are recreated at start.
- Secrets. `worker.toml` holds only where a value comes from, so back up the environment variables and the private files it names with your own secrets workflow; they are not in the state folder.
- `worker.manual` is not state; keep it only if you want the restored worker to stay unsupervised.

**How to copy**

Copy with the worker stopped, so a journal is not replaced half way through the copy. The plugin starts a fresh worker as soon as one stops, so create `worker.manual` beside `worker.toml` first, run `tern-kata worker stop` (see [Stopping the worker](#stopping-the-worker)) and, when you copy on one machine, remove the marker afterwards. On another machine the old worker never starts again: leave the marker there (see below). Stopping when idle lets the runs in flight finish; `--now` holds them `interrupted`.

**Restoring on another machine**

- **Executor and lease.** The executor labels a worker's runs and its Project leases, and the pin refuses a Project whose executor differs from the one first seen. A worker with another executor does not continue the restored journals: it skips a journal whose executor is not its own. To continue the restored runs, keep the executor. A worker treats a lease owned by its own executor as its own, so the restored worker takes the Projects at once, at the same generation, and `--takeover` does nothing for it. That makes the old worker's stop final: keep `worker.manual` beside the old `worker.toml` or remove that `worker.toml`, and never start it again. If it ran again, both workers would hold the lease at one generation, both would admit occurrences and both could resume the same held runs. To start fresh as a new worker, use a new executor and an empty state folder; it waits for the old lease to expire (10 minutes after its last renewal) or takes it with `tern-kata worker --takeover`. `worker doctor` says to restore the old values or use a new state folder and executor, since there is no repin command.
- **Absolute paths.** `worker.toml` holds the checkout and secret file paths: edit it for the new ones. A journal records the checkout its run started in as an absolute path and a resume starts the agent there, so a held run needs that checkout at the same path until it is resumed or abandoned; editing `worker.toml` does not move it. A run's folder (journal, prompt, session, output) is found under the state folder, so the state folder may sit at another path.
- **Held runs.** A held run resumes on its saved omp session, which must exist in the run's `session/` folder; without it only `abandon` remains. `resume` and `abandon` are refused while another worker owns the Project's lease.
- **Pin.** `projects/<project uid>/pin.json` records the Project's name and uid, daemon instance, authenticated actor, actor and executor. A restore against a different kata daemon instance, or with a changed actor, fails the pin and the Project is not served.
- **Event cursor and checkpoints.** The cursor is only a hint and kata's events are the evidence; the checkpoints record the handled-through instant of each scheduled job. A restore from an old copy resumes from that older point, so check `worker status` for the occurrences it takes up.

If the state folder is lost instead, see [Recovery and held runs](#recovery-and-held-runs): a run kata shows running with no journal is never rerun, `worker doctor` lists it, and [`abandon`](#abandon) records it `unknown` ("local state lost"). A journal that cannot be read is [quarantined](#quarantine).

## What a run does

The agent is told its Issue and how to leave a record: comment only findings a later reader needs, keep what remains in `work.attention_msg` on an Issue the worker made for the run, and close the Issue with evidence when the work is verified. When it exits without closing, the worker comments its final message and labels the Issue `needs-review`. For a succeeded run that leaves its per-run Issue open, the worker also sends an Attention request to the Issue's owner, else its author, saying the run needs review. An existing Issue gets none: an Attention request is a `notify.<address>` metadata key on the Issue, i.e. an edit, and a run on an existing Issue leaves it open by design, so every run would notify.

- Exit status 0 after a finished turn is `succeeded`, anything else `failed`.
- A run over its timeout is stopped and failed as "timed out" (the Runs Page reads its `timeout` code as Timed out; a hold with that code reads Timeout not confirmed).
- A failed run comments "The run failed:" and its summary on its Issue (a `reason:` first line is written as its words, or as the code when it has none, and then the detail, such as "Timed out: timed out after 1m0s") and sends an Attention request to the Issue's owner, else its author: "Run <run uid> of "<job>" on <Issue> failed: <why>", where why is `<code>: <detail>` (the reason code and the first line of its detail) when the summary leads with a reason line, else the summary's first line. When that failure paused the job, the request adds "The job is now paused after N failed runs in a row; resume it with `tern-kata worker resume <job uid>`." (when the pause is a kata job pause: "The job is now paused in kata after N failed runs in a row; turn it back on with p on the Jobs Page, `tern-kata worker resume <job uid>` or `kata cron job resume <job uid>`.") Unlike a success, this holds for an existing Issue too: a failure is worth an edit there. A cancelled run, a skipped one and the worker's reports of jobs set aside or occurrences dropped ask nobody.
- The worker writes its Attention requests (a run that needs review, failed or is held) only while the recipient has none on the Issue. A request already there, a person's or another run's, is never replaced; the run's comment on the Issue still records the outcome. The one exception is a run's own held request: a resumed run's outcome replaces it with its new request, or clears it when the outcome sends none, and abandoning the held run clears it, each only while the slot still holds that request.
- A run whose prompt may have reached the agent when the worker stopped is held (`unknown` in kata, with the reason line first in its summary), never repeated.
- An `execute` job on an existing Issue starts only while the Issue is open, not `someday` and not scheduled for later. A scheduled occurrence that finds the Issue `someday` or with a `scheduled_on` instant still ahead waits without taking a slot, outlives its `catchup` grace (under `skip` too; `skip` still keeps only the newest missed occurrence, so a long wait runs one occurrence, not one per missed hour; an occurrence that comes due just as the wait ends takes the place of the waiting one), stays waiting through a failed read of the Issue, of kata's run or of the workflow, or a stop, and starts once `someday` is unset or kata's resolved instant has passed (an Issue change wakes the check, and the worker also wakes at the instant itself); `worker status` lists it as `Job "<name>" is waiting: Issue is someday` or `Issue is scheduled for <instant>`. The 7-day catchup window still applies to a long-waiting occurrence, as do the 100-occurrence cap and `latest` keeping only the newest. A past or absent `scheduled_on` is ready, and `deadline_on` never defers. `run` and Run now on such an Issue are refused with the same reason, as for a closed Issue. A notify job has no readiness requirement.
- A job the worker cannot run (a native job, a workflow it does not support) is refused with the reason.
- The omp of each agent the worker starts gets an omp daemon of its own (waking a running agent starts none), in an `omp-daemon-*` folder (mode 0700) inside the run's folder, so a run neither starts nor joins the daemon your sessions share, which would keep the run's secrets. The worker sets `OMP_DAEMON_DIR` and blanks `OMP_DAEMON_TCP`, `OMP_DAEMON_IDLE_GRACE_MS` and `OMP_DAEMON_RESUME_LEASE_GRACE_MS`, over your own values; an omp the agent starts inherits them. An omp older than 19.0 ignores them. The daemon exits on its own a few seconds after nothing holds it, and the worker does not wait for it. On Linux and macOS it is outside the run's process group, so what the agent starts through it, such as a background service, is not stopped by a timeout, `Shift+A` or a worker stop and keeps that daemon running; `OMP_DAEMON_DIR=<folder> omp ps` lists it. Command steps get none of these: an omp they run uses your shared daemon. A run's omp counts provider concurrency limits (`providers.maxInFlightRequests`, plan caps) apart from your sessions, and shares no file-touch notices with them. The daemon's folder can hold the run's secrets, in the record of a named service the agent started (`daemon.db`): it stays, readable by you alone, until the run's folder is removed. The folder of a run whose daemon still runs is kept past the 14 days after which the worker removes a finished run's folder (on Linux from omp 19.0.1 on: the worker cannot see a daemon of 19.0.0).

## Recovery and held runs

The worker saves each run's journal before every step that has a side effect (creating its Issue, telling kata it runs, starting omp, recording the process, recording the exit, each comment and the final status). A worker that is stopped or killed and started again on the same state folder continues from the journal: it finishes what it can prove and never sends a prompt that may have reached the agent a second time.

A run whose agent may have started, and whose outcome the worker cannot prove, becomes a **held run**: kata records it `unknown` with a summary that starts with the line `reason: <code>` and has what the worker knew on the next (kata's convention for a machine-readable cause; a run held by an earlier tern-kata says `<code>: <detail>` on one line), the Issue gets a comment, the run keeps its job's overlap gate closed, and nothing restarts it automatically. `worker status` lists each held run with its reason and how to settle it:

| Reason | What happened |
|---|---|
| `launch_unproven` | the worker stopped while starting the agent, or could not save its start (a full disk, say), so it may have started (no process to check) |
| `interrupted` | the worker stopped or died while the agent ran, or could not save its end, and the agent is gone |
| `no_receipt` | the agent finished its turn and is gone, but the worker never saved its exit status |
| `group_unproven` | the agent's, or an exited command's, process group is still present (or cannot be checked); the worker waits it out and never stops it |
| `agent_login`, `agent_quota` | omp ended the turn with a provider answer of 401/403 (log in again) or 429 (wait for the usage limit to reset) |
| `secret_unavailable`, `invalid_prompt`, `execution_error` | nothing was started: a secret could not be read, the prompt is over 256 KiB (120 KiB for an [hc profile](#hc-profiles)), or the worker failed inside its own code (read its log: the `tern-kata worker:` lines in Tern's daemon log for a worker Tern supervises; for one a plugin reload left running, only its last line is there, in the exit message; a worker you started by hand logs to its terminal) |
| `admission_rejected`, `create_rejected` | held before kata saw the run (the lease moved, kata refused the run's Issue, or kata answered 403 for a definition it lacks or holds newer, in which case the per-run Issue the worker made may have been commented on and closed): no Run was written to kata |
| `execution_not_enabled` | held before kata saw the run: the daemon does not execute this job for this member, as kata answered or as the execution policy its capabilities report says (see [Kata's cron controls](#katas-cron-controls)); no Run was written, and a per-run Issue the worker had made for it gets the reason as a comment and is closed |
| `cron_permission_denied` | held before kata saw the run: kata may not take the worker's reports in the Project, as kata answered or its capabilities say (the `observe` grant, `kata cron access show <project>`; also a token that cannot write or a spoke that does not push); no Run was written, and a per-run Issue the worker had made gets the reason and is closed. While kata's capabilities say so, every job of the Project is set aside with that reason |

Runs of [hc profiles](#hc-profiles) have holds of their own, listed there.

A run that is not uncertain is never held: a nonzero exit, a timeout and a spawn error are recorded `failed` with the cause (`cancelled` when someone abandoned the run before its agent started, or while the worker was stopping it). On a timeout the process group is stopped and proven gone: SIGTERM, then SIGKILL after 10 seconds, until nothing of it is left. A command step that the worker stops, by a timeout or an abandon, is stopped the same way, however its children treat SIGTERM; only a command that exited by itself and left a process behind is held.

### Resume

`tern-kata worker resume <run-uid>` continues a held run. It starts a new headless `omp -p --mode json --session-dir <run folder> --resume <session id>` on the run's saved session, with a prompt that says the previous turn may have partly run and asks the agent to check the checkout and the Issue for work already done before redoing it.

- The held attempt's own prompt is never sent again.
- The run goes back to `running` in kata with its original start time, gets a fresh timeout and ends recorded `succeeded` or `failed` by the new attempt. The held attempt's output stays in the run folder as `output.attempt1.jsonl`.
- A resume is refused when the run is not held with `unknown`, when no omp session was saved (`launch_unproven`, and the nothing-started reasons: only abandon remains), when its recorded process group is still present, when the Project's lease is not held here, when the Issue is closed, when the Project is at capacity or when the held attempt's output cannot be set aside (the run stays held with its output untouched).

### Abandon

`tern-kata worker abandon <run-uid>` gives up a held run: kata records it `cancelled` with "abandoned by <actor>" and the held reason, the Issue gets a comment, and the run's slot and overlap gate are freed. A hold from before kata saw the run is closed locally. Resume and abandon both take `--as <actor>`; an empty value (`--as=` or `--as ""`) is refused with "--as must be non-empty". `worker init --actor` is a separate flag. A `launch_unproven` run keeps its slot until it is abandoned, because the worker cannot prove no agent exists.

`worker abandon` also handles other cases:

- A run this machine has no journal of at all but kata shows running for this executor (the state folder was lost): it is never rerun, `worker doctor` lists it with the command, and abandoning records it `unknown` ("local state lost") and comments on its Issue.
- A **running** run: abandoning stops it. The process group gets SIGTERM, SIGKILL after 10 seconds, and the run is recorded `cancelled` ("abandoned by <actor> (was running)") once the group is gone.
- A **notify** run that has not settled is never abandoned: it is refused with the reason that its notification is being sent and the run ends in a moment, recorded as it was sent.

Like `run` and `resume`, every form of abandon is refused while another worker owns the Project's lease.

### Quarantine

A journal the worker cannot read is moved whole to `quarantine/runs/<run uid>`, which keeps that run from ever starting again; `worker doctor` lists them. Never delete one to unblock a job. `tern-kata worker abandon <run-uid>` acknowledges one: if kata still shows the run running for this executor it is recorded `unknown` with the summary "local state lost" (and its Issue gets a comment), the folder stays where it is and keeps its veto, and the doctor lists it as a note instead of a problem.

A run quarantined while the worker runs keeps its slot until its agent is known to be gone, also after you abandon it: until its process group is gone, or its hc terminal has ended. `tern-kata worker status` names such a run and what frees the slot. A run caught while its agent was being started keeps the slot until you abandon it, unless the worker stopped that agent itself; an hc agent is looked up first (below). When its journal was damaged before the worker started, or before the worker took the run up again, the run takes no slot. Its job, when it forbids overlap, does not run again until you abandon the run, also after a restart. After that it waits only while the agent still runs, or for 5 minutes when the agent cannot be checked; a restart starts the 5 minutes again. `tern-kata worker status` and a refused run name the command. A journal damaged while no worker ran does not say which job it belongs to, so it holds no job back. An hc agent caught at its start is looked up: slot and job wait for the terminal it finds, and when hc cannot tell, your abandon frees the slot, and the job 5 minutes later. The slot of an agent that can no longer be checked, for example because its hc server was replaced, is freed when the worker restarts.

Abandoning such a run stops its omp agent when the worker runs it. The worker no longer watches an hc terminal of a quarantined run: nothing ends it at the time limit, so close it yourself. `tern-kata worker stop` waits for a quarantined run only while its agent runs as the worker's own process, not for an hc terminal.

### Limits and cleanup

A workflow run's time limit starts when its run is prepared, and a resume gets one fresh limit from the moment it is accepted, not from when a step starts. A step is never started once the limit has passed: the run is recorded failed "timed out" and its unstarted steps are skipped. Tokens are summed over every attempt of a run: retried steps and resumed attempts all count. A daily pass removes the folders of runs that were settled and fully reported more than 14 days ago; held runs, runs with a write still owed, runs in flight and runs whose own omp daemon still runs stay.

## Paused jobs

A job that fails every time keeps costing a failed Run, maybe a per-run Issue, and the tokens it spent. The worker therefore counts, per adapter job, the runs in a row recorded `failed`, and after `pause_after_failures` of them (default 3; `0` turns pausing off) admits none of the job's runs, scheduled or requested, until you turn it back on.

- **What counts.** A run recorded `failed` adds one, a timeout included. A succeeded run resets the count. Held runs (interrupted, quota, login and the other holds) and runs a person cancelled or abandoned neither count nor reset it.
- **Where it lives.** The count is in the worker's own state, under the Project's folder (`projects/<project uid>/failures/<job uid>.json`), so workers on other machines keep their own counts. The pause is a kata job pause: the worker turns the job off in kata, so every Pane, `kata tui` and worker sees it, and the failure file marks that the worker made it. kata's job pause takes no reason, so the reason stays in the failed run's comment and Attention request, `worker status` and the Jobs Page. A write kata refuses because the job changed meanwhile is tried again after the next job listing. The pause survives a restart and holds even if `pause_after_failures` is raised later, and only a resume lifts it. Occurrences that came due while the job is off in kata are not caught up when it is turned back on: a job enabled again starts from that moment ([ADR-0011](../adr/0011-scheduling-triggers-and-catch-up.md)).
- **Turning it off.** Setting `pause_after_failures` to `0` stops new pauses, but a job that is already paused stays paused until you resume it.
- **Seeing it.** `tern-kata worker status` lists each paused job with its failure count and how to turn it back on; the Jobs Page shows it as the pause reason "paused: failed runs". The Attention request of the failed run that paused the job says so and names the resume command.
- **Resuming.** `U` on the Jobs Page, or `tern-kata worker resume <job>` (the job's uid, or its name when one paused job has it) sends a `resume-job` request over the control socket; for a pause in kata the worker turns the job back on there first. Turning the job back on anywhere else (`P` on the Jobs Page, `kata cron job resume <uid>`) also works: the worker sees it and starts the count again. A job that is not paused is refused. The count starts from none; `worker resume <run-uid>` still continues a held run.

## Cost and cost cap

A run's cost is what omp recorded in the run's session files: every response of the main session, its subagents (at any depth) and its advisors, plus every side request omp journals (a `model_usage` entry). A `task` result repeats its subagents' cost and is not added. Resumed attempts, retries and workflow steps all count. A run with no recorded cost is reported as having none, never estimated. The worker reads the files when an attempt ends, when a run is held and when it is resumed, so a running step shows nothing yet. Tokens still count the main session only. `spend_per_day` and `spend_per_week` count this cost.

`max_cost` (US dollars, above 0) caps one run. Set it on a `worker.toml` profile or in the job's `options.max_cost`; the lowest of those that apply wins (a workflow run's prompt steps each bring their profile's), and it is fixed when the run is prepared. A `--max-cost` in an omp profile's `args` is not a cap of the run: it limits each attempt alone, and a resumed attempt also counts what its session already spent. Each agent attempt gets what is left of the run's cap as omp's `--max-cost`, which omp 19.8 has, or the value in `args` when that is lower. When the job has its own `options.max_cost`, a value in `args` that is not an amount above 0 sets the job aside.

- omp stops sending requests once the cap is reached, so requests already under way can take the run past it.
- A run omp stopped this way (exit status 3) fails with "stopped at its cost cap". In a run with a `max_cost` it is not retried. Once the cap is spent, a later prompt step fails without starting and a held run cannot be resumed; abandon it. A step of a run without `max_cost`, stopped by a `--max-cost` in `args`, is retried like any other failed step.
- Only a headless omp profile can be capped. A profile `max_cost` on an hc profile or another program, or beside `--max-cost` in `args`, is refused at load. A job with a cap that runs a profile which cannot enforce it is set aside with the reason, as is a job with its own `options.max_cost` that wakes a running agent. A profile's cap does not apply to a woken agent.
- Command steps are neither counted nor capped, also when they run omp.
- omp's memory extraction is neither counted nor capped. A new session started inside the omp process restarts its count, which loosens the cap; the run's recorded cost stays complete.
- The files are the agent's own: an agent that edits or deletes them changes the count, though never below what its main session printed. The cap is no security boundary.

## Conditions and skips

A job's `options` can hold **conditions**: what a due scheduled run must meet, or the worker skips it. The worker checks them when the occurrence is due, after it reads the job afresh and before it takes a slot. Only a scheduled occurrence of an `execute` job is checked: `tern-kata run`, Run now and a notify job never are. Kata stores the conditions with the job, so every client of the definition shares them; `worker.toml` holds none. The conditions are limits on runs and on spend, and new commits in the job's checkout.

```json
{ "options": { "conditions": { "runs_per_day": 3, "runs_per_week": 10, "spend_per_day": 2.50, "spend_per_week": 10, "new_commits": { "folders": ["docs"] } } } }
```

- **`runs_per_day` and `runs_per_week`** are whole numbers of at least 1. A due occurrence is skipped once that many runs of the job have started in the current day or week. The count comes from this machine's run journals and includes runs made with Run now. Days run from local midnight and weeks from Monday, in the zone of the job's trigger: a cron trigger's timezone (or its `CRON_TZ=` zone), else the trigger's `timezone`, else UTC.
- **`spend_per_day` and `spend_per_week`** are amounts in US dollars above 0. A due occurrence is skipped once the runs of the job that started in the current day or week (the same windows as the run limits) have cost that much, and the skip reason names the limit and the spend. Spend is the [run's cost](#cost-and-cost-cap) as omp recorded it. A run omp reported no cost for (and a run still going) counts as $0, so the total can be too low; `worker status` then says it is partial and how many runs reported nothing. The total is read from this machine's run journals, so it survives a restart and loses a run when the journal is removed after 14 days. `worker status` shows each limited job's spend in each of its windows (`worker status --json`: `Spent`).
- **`new_commits`** is `true`, or an object whose only key is `folders`, a non-empty list of folders under the checkout (clean slash paths; not absolute, not `..`, not `.`). It needs the job's `checkout_key`, resolved through `[checkouts]` and the Project's allowed checkouts as for a run. The worker runs `git` in that folder and treats the checked-out branch's tip (`HEAD`) as the branch. It keeps per job the **saved commit**: the commit the job's last succeeded run started at, in `projects/<project uid>/commits/<job uid>.json` beside the schedule and failure-count folders (kept until the job's folder is removed; it does not expire with the run journals).
  - **First occurrence:** with no saved commit the worker records the tip and skips ("first run: waiting for new commits").
  - **Later occurrences:** no commit between the saved commit and the tip (touching one of the folders, when given) skips ("no new commits since <id>"); otherwise the run starts and its prompt gets a "New commits" section ahead of the task with up to 30 lines of abbreviated id and subject (each at most 200 bytes, the section at most 8 KiB, then "and N more").
  - **Moving the saved commit:** the run's start commit (the tip when it was prepared) is noted in its journal (`start_commit`) and becomes the saved commit when the run is reported succeeded, whoever asked for the run: Run now and `tern-kata run` are not checked, but a succeeded one moves it. A failed, cancelled or held run and a skip leave it, so a failed review does not swallow the commits it was meant to review; a held run that is resumed and then succeeds moves it. When runs finish out of order, the one that started later wins. A manual run whose start commit cannot be read notes none and moves nothing.
  - **Cannot be checked:** a missing checkout key or checkout, a folder that is not a directory or not a git repository, a git command that fails or takes over 30 seconds, an unreadable saved-commit file, or a saved commit that is no longer in the branch (history was rewritten, or another branch is checked out) blocks the run: the occurrence stays pending, `worker status` lists the job as blocked, and the reason is logged once. For rewritten history, run the job once with Run now: the run that succeeds moves the saved commit to the branch tip.
  - A job with several pending occurrences (catch-up `all`): the first that is admitted takes the new commits, and the rest of that pass are skipped ("the new commits went to the run of <occurrence time>"), so one range of commits is not reviewed by several runs.
  - **Its own commits count.** The saved commit is the run's start commit, so commits a run makes itself on the branch it watches are new at the next occurrence. Limit that with `folders`, or have the job commit on another branch or checkout.
  - **A stuck checkout** holds up admission of that Project for at most 30 seconds per check, then the job is blocked as "cannot be checked".
- **A skip is not a run.** No run starts, no per-run Issue is made and no slot is taken. Kata gets one `skipped` Run per job, condition and UTC day instead: its summary starts `reason: condition_skipped`, then the condition, how many occurrences it skipped from when to when, and the latest reason, and each later skip that day updates the same Run. It has no Issue and never started. The worker writes a skip record (job, occurrence, condition, reason, time) to `projects/<project uid>/skips.json` and removes the occurrence from the job's waiting list, so catch-up `all`, `latest` and `skip` never retry it, and the job's Overlap gate is as it was: the next occurrence is judged on its own. The job runs again at its next occurrence, or with Run now.
- **Records are kept as long as run journals:** 14 days. They survive a restart. At most 50 records are kept per job; older ones are folded into the count `worker status` shows, and the worker logs a skip only when its condition or reason differs from the job's previous one.
- **An occurrence that already has a run journal is never skipped.** After a crash between the journal and the checkpoint save the occurrence is admitted again, and the journal that covers it answers, even when the limit is now reached.
- **A condition that cannot be checked blocks the run.** Options that do not parse (a run limit that is not a whole number, a spend limit that is not an amount above 0, an unknown condition name, `conditions` that is not an object) or a run count or spend that cannot be read leave the occurrence waiting and the job unstarted. The worker logs the reason once until the cause changes, and `worker status` lists the job as blocked.
- **Seeing skips.** `tern-kata worker status` lists, per job, how many skips are on record and the latest reason; the same fields are in `worker status --json` (`Skipped`, and `Blocked` for the blocked jobs).
- **Which worker holds the lease matters.** The conditions are read by the worker that holds the Project's lease. A worker on another machine that does not know them runs the job anyway, as it does for any option it does not read: a worker that does not know conditions ignores them. Skip records are local to the machine that held the lease.

## Reports of work not done

Two things the worker does not run are written to kata as Runs, so they show from any machine, in `kata tui` and to agents reading runs. Neither has an Issue, sends a notification or takes a slot.

- **A job set aside** gets one `failed` Run whose summary starts `reason: unsupported`, with the reason on the next line (the one `worker status` gives). It is written once per job version, workflow version and reason: fixing the job or `worker.toml` stops it, and a new cause writes a new one. A run request for a job set aside for a workflow step kind the worker does not know is also answered with a failed run, keyed by the request (reason `unsupported_step`), once per request; it waits out a Project pause. Jobs keyed to another adapter, disabled jobs and a job whose workflow could not be read (other than a workflow kata does not hold) get none.
- **Dropped occurrences** get one Run per job and reason (`skipped`, or `cancelled` on a daemon without that status) for each pass of the schedule that drops some. The summary starts `reason: overlap_skipped` for occurrences that waited while the job's own run held its `forbid` gate, or `reason: catchup_missed` for the ones catch-up dropped (the policy, grace, or the 7-day and 100-occurrence bounds); the next line is the count with the first and last occurrence, and says when occurrences before the week were not counted. Its occurrence key is the oldest. Occurrences lost only to the 7-day window (a worker off for 10 days, say) are never counted, but still get a `catchup_missed` report: its next line reads "occurrences from <first> to before <window start> are not counted", and its occurrence key is the first of them. Waiting work a changed definition or a moved Issue date supersedes is not a drop, and a job set aside reports none.
- **Delivery.** Each report is saved first in `projects/<project uid>/reports/` and sent on the next schedule tick while the worker holds the Project's lease, as saved, until kata takes it: a worker restart neither repeats nor loses one. A report kata refuses is kept and not sent again; `worker status` counts the reports still waiting ("2 reports of jobs set aside or occurrences dropped not yet in kata") and names each refused one with its file (`ReportsPending` and `ReportsRefused` in `worker status --json`). To have a refused unsupported report made again, stop the worker and delete that file.
- **Seeing them.** The Runs Page shows them with their reason in words: Unsupported, Overlap skipped, Catch-up missed and, for [condition skips](#conditions-and-skips), Condition skipped. A job's last run on the Jobs Page can be one.

## Workflow runs

A job whose action is a workflow runs its steps one at a time, in the order the workflow lists them (kata requires `after` to name earlier steps).

- **Prompt step.** One fresh omp process with the same profile, prompt contract and journal as a prompt job. Its environment is the worker's without `TERN_KATA_*` and without any `KATA_*` except `KATA_HOME`, `KATA_SERVER`, `KATA_DAEMON`, `KATA_AUTH_TOKEN`, `KATA_AUTH_TOKEN_FILE`, `KATA_TRUST_PRIVATE_NETWORK`, `KATA_ALLOW_INSECURE` and the worker's own `KATA_CLOSE_TRANSCRIPT_ENABLED` (removed when it carries tern-kata's `TERN_KATA_CLOSE_TRANSCRIPT` marker, as in a worker started from an omp agent's shell; an omp step then decides afresh), plus `KATA_AUTHOR` set to the run's actor, the job's secrets and, when the profile's `command` is omp and kata's config (a Project's `enabled` key included, on a kata whose base version is v0.24.0 or newer, a pre-release or a build of v0.24.0 counting as it, or whose version is unreadable) and the worker's own `KATA_CLOSE_TRANSCRIPT_ENABLED` leave close transcripts to tern-kata, `KATA_CLOSE_TRANSCRIPT_ENABLED=auto` (`TERN_KATA_CLOSE_TRANSCRIPT=on` instead when the `kata on the worker's `PATH` has a base version older than v0.24.0 or an unreadable one, see [Agents](agents.md)); a step whose command is not omp gets neither. A variable that an `env` source under `[secrets]` reads (`GITHUB_TOKEN` in `gh = { env = "GITHUB_TOKEN" }`) is not inherited by any step: only a job that names the secret gets it, under the name its `secret_refs` gives. An inherited `KATA_REF` or other kata-plugin variable never reaches omp. The prompt names the workflow, its `about`, and the step's place in it. Steps hand work to each other through the checkout and the Issue, since each step starts a new session.
- **Command step.** `sh -c <command>` in the checkout, in its own process group, as the worker's user, with the job's secrets (and none of the variables other secrets' `env` sources read) and `TERN_KATA_RUN`, `TERN_KATA_RUN_DIR` and `KATA_PROJECT` in its environment but not the worker's kata credentials. Its output goes to `output.log`, keeping the first 1 MiB and the last 256 KiB with a marker between. Exit status 0 with nothing left in its process group succeeds; a leftover process, a missing exit status or a worker stop holds the run.
- **Retries.** A step that fails with a certain nonzero exit is retried up to its `retries` as a new attempt (a retried prompt step is told it is attempt N after a failure and to check the checkout first). A timeout is never retried, because the job's timeout is the whole run's, shared by every step and retry. Neither is a prompt step of a run with a [cost cap](#cost-and-cost-cap) that omp stopped for its cost or that used up what was left of the cap.
- **Failure.** A step that fails after its retries skips the steps that run after it, steps that do not depend on it still run, and the run is `failed`.
- **Skip exit.** A command step's `options.skip_exit` (an exit code from 1 to 255) lets a cheap check end the run before it spends a prompt: `{"key": "check", "kind": "command", "command": "./has-open-prs || exit 7", "options": {"skip_exit": 7}}`. When the command exits with that code the step is not retried, the steps that run after it are skipped, and the run does not fail; any other nonzero exit fails as usual. This applies to Run now as well as scheduled runs.
  - A run where no prompt step succeeded is `succeeded` in kata (a skip exit is not one of the occurrences kata's `skipped` status is for) with a summary that starts `reason: gate_closed`, which shows as Skip exit. `worker status`, the Runs, Jobs and Workflows Pages show it as `skipped`.
  - Nothing was done, so nobody reviews it: a per-run Issue is closed as needing no change (`audit-no-change`), with the summary below the reason line as the close message; an existing Issue is left as it is.
  - A prompt step that does not depend on the step with the skip exit still runs, and when it succeeds the run did work: it is an ordinary succeeded run, and its Issue gets what any success gets.
- **Records.** kata records one run for the workflow, its summary listing each step's result. The local journal and the [Runs Page](runs.md) detail keep each step's state, attempts, process and output (`steps/<n>-<attempt>/` in the run's folder).
- **Held runs.** A held run stops at its uncertain step: `worker resume` continues an omp step in its session and runs a held command step's command again, and the steps before it are never repeated.
- **Refused workflows.** The worker refuses workflows that use `options.on_fail` loops or `options.on_failure: "park"`, name a profile that differs from the job's, give a command step a profile, give `options.skip_exit` a value that is not an exit code from 1 to 255 or put it on a prompt step, or could send more prompts than `max_run_prompts` (prompt steps plus their retries).

## hc profiles

A profile of kind `hc` runs each prompt attempt as a terminal in an hc (herdr-core) session instead of a headless omp child, so any agent CLI that takes its prompt as its last argument can run a job, and you can attach to watch it. Command steps are unchanged: still `sh -c` children of the worker.

```toml
[profiles.codex]
kind       = "hc"
argv       = ["codex"]          # the agent's command line; argv[0] absolute or on PATH
model      = "gpt-5.5"          # optional, with model_flag
model_flag = "--model"          # the run appends --model gpt-5.5

[hc]                            # optional
session = "default"
bin     = "hc"
```

A job picks it with `options.profile = "codex"`. `worker doctor` checks that `hc server status` answers for the session and that each hc profile's `argv[0]` is found. It warns when the server has been up for under 10 seconds: asking a session starts it, so a server that young was most likely started by the check itself, and `[hc] session` may name a session nothing runs in.

**Claude Code** asks before it works in a folder it has not trusted and before each shell command, and the worker never answers a dialog: such a run waits until its timeout. Start `claude` in the checkout once and trust it, and allow its shell tool so it can run `tern-kata worker report`: `argv = ["claude", "--allowedTools=Bash"]`. The prompt follows `argv` (or `<model_flag> <model>`) as the next argument, so an option that takes a list, such as `--allowedTools`, must be written with `=`: `"--allowedTools", "Bash"` would take the prompt as a second tool and start Claude with no task.

### How an attempt runs

- **Launch.** The worker writes `prompt.md` with a closing section on how to report, and `hc-env.json` (mode 0600) with the environment an omp attempt would get (the job's secrets, `KATA_AUTHOR` and the rest, but no `TERM`, `COLORTERM`, `TERM_PROGRAM*`, `PWD` or `HC_*`) plus `TERN_KATA_RESULT`, `TERN_KATA_RUN`, `TERN_KATA_STEP`, `TERN_KATA_ATTEMPT` and `TERN_KATA_NONCE`. It saves a launch intent with a random nonce, then runs `hc run` in the job's checkout (else the run's folder), labelled `tern-kata.executor`, `tern-kata.run`, `tern-kata.attempt` and `tern-kata.nonce` and named `tk-<hex>`, with the argv `tern-kata worker hc-exec <hc-env.json> -- <argv> [<model_flag> <model>] <prompt>`. `hc-exec` reads the file, deletes it and becomes the agent with the file's variables plus the terminal's own `TERM`, `COLORTERM`, `TERM_PROGRAM`, `TERM_PROGRAM_VERSION`, `PWD`, `OSC7577_TOKEN` and `HC_*`; nothing else of the hc server's environment reaches the agent, and no secret shows in `hc ls`. The worker removes the file when the attempt is held, cancelled or settled, in case the agent never started.
- **The prompt.** The agent gets the whole prompt as its last argument, so it starts work without reading a file outside its checkout, which an agent such as Claude Code asks about first; `prompt.md` keeps a copy. One argument holds at most 128 KiB on Linux, so a prompt over 120 KiB is held `invalid_prompt` and nothing starts, and a job whose task alone is over it is set aside (a wake, which sends a line naming the file, is not). The prompt shows in `hc ls`, `hc get` and the process list, as it does on the terminal's screen; secrets never do.
- **Report.** The agent ends by running `tern-kata worker report --status succeeded|failed|needs-human --summary <text>` (`--summary -` reads standard input). It writes `result.json` in the attempt's folder, at most 64 KiB, with the launch's nonce, and refuses when the `TERN_KATA_*` variables are missing. The worker takes only a result carrying the nonce of the terminal it launched. A later report replaces an earlier one. The summary becomes the run's summary.
- **Watch.** `worker status` shows a running or held hc run's terminal with the command to attach, `<bin> attach <address>` with the `[hc] bin` (quoted for a shell when it needs to be), prefixed with `HC_SESSION=<session>` when the session recorded at launch is not `default` (`Terminal`, `TerminalSession` and `TerminalBin` in `worker status --json`). The worker looks at the terminal every 2 seconds. Before each look and each interrupt, kill or removal it checks that the terminal is still the one it started (hc server, creation time, pid and nonce).
- **A launch hc did not confirm.** When `hc run` fails, or the worker stopped before it saved the terminal's address, the worker looks for the terminal by its nonce, and takes "none" as an answer only from 20 seconds after the launch. Then a failed `hc run` is recorded `failed` "cannot start the agent: …" (a workflow step with retries left is retried), and a launch cut short by a stop is started again; once the run's timeout has passed, the run is held `timeout` instead.
- **Worker stop and restart.** A stop, `--now` included, or a crash leaves the terminal running. The next worker finds it from the journal and goes on watching.
- **Changing `[hc]`.** A worker that now asks another hc server (another `session` or `bin`) cannot check the terminals it started before: their runs are held `agent_lost` and keep their slots, and resume and abandon are refused until the old server answers again.

### How it settles

hc follows some agents (it reports their status and turns) and not others. The run settles when:

- **An agent hc follows** ends a turn (idle or done, turn 1 or later) with a valid result: at once.
- **An agent hc does not follow** has written a valid result that stays unchanged for 30 seconds.
- **The terminal exits** by itself with a valid result.

A `succeeded` or `failed` result records the run so; the worker then interrupts, kills and removes the terminal. A `needs-human` result holds the run and keeps the terminal.

- **Startup.** A terminal that shows no work (a working status, a turn or a valid result) within 2 minutes of its launch is stopped and the attempt recorded `failed` with `reason: agent_not_started`. A workflow step with retries left is retried. An agent hc does not follow must report within that time.
- **Timeout and abandon of a running run.** The worker saves the last 200 lines of the screen to `output.log` (secrets masked), interrupts the terminal and kills it after 10 seconds. Once the same terminal has finished, a timeout is recorded `failed` "timed out" (unless the agent wrote a result before the timeout, which settles the run; a result written after it does not) and an abandon `cancelled`. A terminal that cannot be proven finished holds the run.
- **hc not answering.** A run waits in admitted, and a running one is watched again once hc answers; the worker logs it once.

### Holds of hc runs

| Reason | What happened |
|---|---|
| `needs-human` | the agent reported `needs-human`; the summary says what it needs |
| `no_result` | an agent hc follows ended a turn and wrote no result within 10 seconds |
| `no_activity` | an agent hc follows sat idle on turn 0 for 5 minutes |
| `agent_error` | hc reports the agent in an error state |
| `agent_lost` | the terminal is gone or finished without a valid result, or the hc server answering is not the one that started it (the terminal then cannot be checked) |
| `occupant_changed` | another terminal stands at the recorded address; the worker leaves it alone |
| `launch_ambiguous` | the terminal hc started does not match the launch, or several terminals carry its nonce |
| `launch_unproven` | the launch's terminal cannot be found and the hc server is no longer the one asked |
| `timeout` | a timeout, abandon or startup stop could not prove the terminal finished, the agent reported while it was being stopped, or the run's timeout passed while a launch was unconfirmed |

The Runs Page and the worker widget show them as Needs a person, No result from the agent, No activity, Agent error, Agent lost, Terminal changed, Launch ambiguous, Launch not confirmed and Timeout not confirmed.

A held hc run keeps its terminal, and its slot while the terminal is live or cannot be checked. Resume and abandon are refused until the terminal has finished or is gone: the worker never stops it for you, so finish it or `hc kill` it first. A resume starts a new terminal with the resume prompt; there is no agent session to continue.

## Waking an agent already running

A prompt job can hand its task to an agent that is already running, instead of starting one: set `options.persistent_agent` to the agent's name. The agent keeps what it knows of its session, does the task, and reports how it ended. The job's profile says which kind of agent it is: a profile of [kind `hc`](#hc-profiles) wakes an hc terminal, any other profile an agent a Pane started on the job's Issue: omp, or [Claude Code, pi or, except on Windows, Codex](#setting-up-the-agent). Nothing else of the profile is used.

```json
{"name": "Morning review",
 "definition": {"version": 1, "kind": "job", "enabled": true,
  "trigger": {"kind": "cron", "cron": "0 9 * * 1-5", "timezone": "Europe/Oslo"},
  "action": {"kind": "execute", "prompt": "Review what was merged since yesterday and comment what needs a person."},
  "issue": {"kind": "existing", "uid": "<Issue ULID>"},
  "options": {"adapter": "tern-kata", "profile": "codex", "persistent_agent": "reviewer"},
  "overlap": "forbid", "catchup": "latest", "timeout_seconds": 3600}}
```

The worker sets the job aside, saying why in `worker status`, on the Jobs Page and in its unsupported report, and refuses Run now, unless:

- `persistent_agent` is 1 to 32 characters from `a-z`, `0-9` and `-`, starting with a letter or digit;
- the action is a prompt, not a workflow;
- `overlap` is `forbid`, so two wakes of one agent never run at once;
- `catchup` is not `all`, so missed occurrences do not flood the agent;
- the job names no `secret_refs`: a woken agent keeps its own environment, so the job's secrets cannot reach it;
- `issue` is an existing Issue, which is where the agent is found.

### Setting up the agent

- **hc.** Start the agent in a terminal of the `[hc]` session, then claim it: `hc label <terminal> tern-kata.agent=reviewer`. `hc label <terminal> tern-kata.agent=` releases it. The worker wakes exactly one live terminal with that label that has reported its status to hc (an agent hc follows), is idle or done, and shows its foreground process.
- **omp.** Start the agent on the job's Issue from the [Agent card](agents.md#the-agent-card-and-starting-agents) (`W`) of a Pane on this machine, with `name = "reviewer"` in `agent.toml` (the name defaults to the program's, `omp`). The worker finds it by its [Agent record](agents.md#agents-on-other-hosts) on that Issue: the one record with that name, made on this machine (by its `host-id`), with an Agent address; the record goes when the agent exits. It writes the prompt there as an Attention request from the run's actor, which the agent's tern-kata extension delivers as a message from that actor. The agent acts on it only when that actor is its own or, on a daemon in identity mode, one of its `message_from` actors (see [Who may message an agent](agents.md#who-may-message-an-agent)); `worker status` warns when the run's actor (`actor` in `worker.toml`) is neither the agent's actor nor one of its `message_from`.
- **Claude Code, pi and Codex.** Started the same way, they are woken like an omp agent, and what this section says of an omp agent holds for them. The name defaults to `claude`, `pi` or `codex`. Codex reads the prompt after its current turn. After an interrupt the prompt waits until you type into the agent, and when nobody does, the run is held once its time is up. Codex on Windows cannot be woken, as no message reaches it there.

### What the agent is sent

The worker writes `prompt.md` in the run's folder and sends the agent the one line "Read <prompt.md> and do what it says.". The prompt says this is a scheduled wake of the agent's existing session, gives the task, asks it to report for this exact run and to leave the Issue open, and names the report command in full, since the agent has none of the run's variables. The run's folder is outside the agent's checkout: Claude Code asks before it reads there, and the wake then waits until its timeout, so give it a rule for the folder in its settings, `{"permissions": {"allow": ["Read(~/.local/state/tern-kata/runs/**)"]}}` for the default state folder. The report command reads:

```sh
env TERN_KATA_RESULT='<run folder>/result.json' TERN_KATA_RUN='<run uid>' TERN_KATA_STEP='' TERN_KATA_ATTEMPT=1 TERN_KATA_NONCE='<nonce>' '<path to tern-kata>' worker report --status succeeded --summary "<what happened>"
```

with `failed` or `needs-human` in place of `succeeded`. The worker takes only a result that carries this attempt's nonce, and its summary becomes the run's summary.

### How a wake runs

- **Waiting for the agent.** Every 2 seconds the worker looks for the agent. It waits while there is none, while there are several, while the hc agent is busy, and while the omp agent's address already holds a request (an earlier one, or one someone else left: the wake goes in once it is cleared). It also waits while another run of this worker, in any Project, holds the same agent: jobs naming one agent take turns. The run occupies a slot meanwhile. `worker status` shows "waiting to wake agent "reviewer"", and the worker logs why each time the reason changes.
- **Not delivered.** When the run's timeout (counted from the start of the attempt) passes before the prompt was sent, the run is recorded `failed` with `reason: not_delivered` and what was missing. It counts toward [pausing the job](#paused-jobs), like any failed run.
- **Sending.** The worker saves which agent it bound before it sends, and sends once. An hc terminal is sent the line with `hc send --if idle`, or, when it is done, after one more look shows it unchanged; when hc refuses (the terminal is no longer idle, is blocked or is gone), nothing was typed and the worker looks again. An omp agent gets the Attention request, written only while its address holds none: when a request got there first, nothing is written and the wake waits again. A send whose outcome is unknown holds the run `wake_uncertain`, and the prompt is never sent again.
- **Settling.** A `succeeded` or `failed` report records the run so; `needs-human` holds it. An hc agent's report counts once hc shows a turn past the one the send started and the terminal idle or done again; an omp agent's counts as soon as it is written. When the run's timeout passes after delivery the run is held `timeout`; for an hc agent this holds even when hc does not answer. For an hc or an omp agent, a report whose file was last written before the timeout still settles the run when the worker first sees it after (it was stopped across the timeout); one written after the timeout does not, and the run is held `timeout`. Once an omp wake settles, is held or is cancelled, the worker clears its own request from the agent's address (only while it still holds what the worker wrote), so the next wake can go in.
- **The agent is never stopped.** A timeout, a cancel, an abandon, `worker stop` and a restart leave the agent running and untouched.
- **Restart.** A wake already delivered is watched again by the next worker. A wake the worker stopped in the middle of sending is held `wake_uncertain`. A run still waiting for its agent goes on waiting.

`worker status` names the agent of each running or held wake run: "sending the prompt to agent "reviewer" (hc terminal t3)" while it sends, "woke agent "reviewer" (Agent address dana/omp-18494129176579)" once it sent or is held, "waiting to wake agent "reviewer"" before it bound one, and a `warning:` line when the agent may ignore the run's actor. `worker status --json` carries them as `Wake` and `WakeNote`.

### Holds of wake runs

| Reason | What happened |
|---|---|
| `wake_uncertain` | the send failed in a way that may have reached the agent, or the worker stopped while sending |
| `needs-human` | the agent reported `needs-human` |
| `no_result` | the hc agent finished its turn and wrote no result within 10 seconds |
| `agent_error` | hc reports the agent in an error state |
| `timeout` | the run's timeout passed after the prompt was delivered; the agent is left running |
| `agent_lost` | the hc terminal ended or is gone, the hc server answering is not the one it was on, or the agent's Agent record left the Issue |
| `occupant_changed` | the terminal at the address is not the one woken (another creation time, pid or foreground process), or the Agent record of that Pane block names another agent |

The Runs Page and the worker widget show `wake_uncertain` as Wake not confirmed and `not_delivered` as Not delivered.

A held wake run gives up its slot once its hold is reported to kata, since the worker started no process. A run held `wake_uncertain` keeps the agent, so other jobs naming it wait, until you abandon it; its resume is refused, because the worker cannot tell whether the agent has the prompt (send it yourself if it does not). A run held for any other reason gives the agent back, and its resume is a fresh wake: it finds the agent again and sends the resume prompt.

## On Windows

A run's processes are a Job Object instead of a process group.

- The agent or command starts suspended, joins its own job, and only then runs, so everything it starts belongs to the run: the job refuses a process that asks to break away from it, and omp's [daemon for the run](#what-a-run-does) is part of the run and ends with it. The worker proves the run's processes gone by the job's process count. A command step that runs omp while you have no omp daemon running starts one inside its job, and is held `group_unproven` if that daemon is still alive when the command ends.
- The job ends its processes when the worker's handle to it closes, so a worker that dies takes its running agent with it (on Linux the parent-death signal does the same), and the next start finds that run `interrupted`.
- Windows has no SIGTERM for these processes: a timeout, a `Shift+A` or a worker stop ends the job at once rather than after a 10-second grace.
- Command steps still run through `sh -c`, so `sh` must be on the worker's `PATH`. Install [Git for Windows](https://gitforwindows.org/); it has one in `C:\Program Files\Git\bin`.
- hc profiles are refused at load, and `tern-kata worker service` refuses.
