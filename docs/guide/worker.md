---
type: Guide
title: The worker
description: Configure and operate the worker that runs kata jobs.
generated: { by: omp/claude-opus-5-6, at: 2026-12-26T17:40:16Z }
---

# The worker

kata stores jobs that run an agent prompt on a schedule, and the evidence of each run, but runs none of them. `tern-kata worker` is the adapter that does, on your machine, with no Tern tab or window open.

What it does:

- runs prompt jobs, and the steps of workflow jobs, through [omp](https://github.com/can1357/oh-my-pi) headless in the job's checkout with the job's agent profile (command steps through your shell, argv steps as one program with no shell);
- creates each run's Issue, or comments on the job's existing one;
- records every run in kata as running, then succeeded or failed with a summary and token counts.

What it never does:

- run native jobs (a Recurring Issue job that kata's daemon delivers);
- send a prompt twice: a run whose outcome is uncertain after a crash is held.

It needs kata v0.25.0 or newer and `omp` on `PATH`. On Windows, workflow command steps also need `sh`, which [Git for Windows](https://gitforwindows.org/) provides.

## Trust

> **Trust.** Anyone who can write jobs in a Project you list in `worker.toml` can run prompts on this machine, as your user, with your files and credentials, and the agent runs unattended (`--approval-mode yolo`) in the checkout the job names. Workflow command and argv steps run only for a Project with `commands = true`, and a job can use only the secrets its Project lists in `secrets`; both are off until you list them (for a `worker.toml` from before this, `tern-kata worker upgrade` lists what the existing jobs use). There is no sandbox. List only Projects whose writers you trust, and keep secrets out of the checkouts a job can name.

## Set it up

Setting up means one file, `worker.toml`, in tern-kata's config folder (`~/.config/tern-kata/worker.toml` on Linux, honouring `$XDG_CONFIG_HOME`, beside `filters.toml`; `%AppData%\tern-kata\worker.toml` on Windows). The Worker card in the Pane and the `tern-kata worker` commands write it the same way, with the same checks, so use whichever is at hand:

| | From the Pane | From a shell |
|---|---|---|
| First Project | **Set up** | `tern-kata worker init` |
| Another Project | **Serve this Project** | `tern-kata worker add` |
| Change anything else | **Edit** (`E`) | `tern-kata worker edit` |
| Pick up a change | the restart choice | `tern-kata worker stop` |
| Supervision on or off | `S` | `worker.manual` |

Both need a folder bound to a kata Project, the Binding the Pane uses: a `.kata.toml` in the folder or a parent up to the git root (`kata init` creates one). The **checkout** the worker maps for the Project is the folder holding that `.kata.toml`, also when you start from a subdirectory. Neither calls the kata daemon. What they write, and the checks, are in the [reference](worker-reference.md#writing-workertoml).

### From the Pane: the Worker card

`Shift+W` on the Jobs Page (from the list or the inspector) opens the Worker card for the Project the Pane's folder is bound to.

![The Worker card for the acme-shop Project: its checkout, its worker.toml, the running worker and its supervision](../images/worker-card.png)

It reads this machine once, asks the worker for its status and shows, one fact per row:

- **Project** and **Checkout**: the Project the Pane's folder is bound to and the folder; a **Mapped to** row appears only when `worker.toml` maps the Project to a different checkout;
- **Config**: `ok`, `not created`, `broken` or `does not list <project>`, with the path of `worker.toml` under it; for a file that does not load, the problem is named under that, without the path or the parser's prefix;
- **Worker**: `running as <executor>` and `idle` or the runs in flight (hover for the process id), or `not running`;
- **Supervision**: `on`, `off` (`worker.manual` is present) or `started by hand`; the last two carry one line explaining what the plugin then does.

What the card offers depends on the file:

- **No `worker.toml`: Set up.** Executor, actor, command, model and thinking, prefilled as `worker init` would.
- **A file that loads but does not list the Project: Serve this Project.** It does what `worker add` does.
- **Any file: Edit** (`E`). The file opens in `$VISUAL`, else `$EDITOR`, else `vi`, as a `.toml` file; the text you save is checked and written like the commands do, unless `worker.toml` changed while you edited. Then nothing is written, the card says so, reads the file again and keeps your text, which lacks that change: `E` and a save replace the file with it deliberately. A refusal names the problem on the card and keeps your text, so `E` again reopens it rather than the file; an unchanged or empty result changes nothing. Edit can repair a file that does not load, which Set up and Serve never overwrite.

Set up and Serve show `Will serve <project> from <checkout>.` and a muted trust note under the Trust choice, and save only when the trust choice is Yes (it starts at No; space, left and right or a click change it). Model and Thinking show the placeholder `agent default` and Command shows `omp`. A value the loader refuses is named, with focus on that field, and your input stays. After a save the card says `worker.toml written.`, repeats the trust note once and says what happens to the worker next. A folder bound to no Project says "This folder is not bound to a kata Project, so there is nothing to serve. Run kata init here, then open this card again." and has no fields. Esc closes the card.

After a save or an edit with a worker running, the card asks how to restart it, since it reads `worker.toml` only at start. **When idle** (`I` or enter, the default) and **now** (`N`) are the two [stop modes](#restarting-and-stopping), each described in one muted line under the question (`Restart when idle: takes no new run and exits after its 1 run in flight. Restart now: exits at once and holds the run.`). The buttons read **Restart when idle**, **Restart now** and **Leave it running**; for supervision off they read **Stop when idle**, **Stop now** and **Keep supervision**. The card shows `Working…` while a stop or a supervision change is under way and `Saving…` while a write is. Esc leaves the worker running. Its notice then says whether the plugin starts a fresh worker. With no worker running, the card says the plugin starts one within 10 seconds, or, under `worker.manual`, that you start it. Errors read `Cannot save worker.toml: <reason>.`, `Cannot stop the worker: <reason>.` and `Cannot change supervision: <reason>.`; a refused edit adds "Your text is kept.", and a file that changed meanwhile says `Cannot save worker.toml: it changed since you opened it. Your text is kept.`

`S` on the card turns [supervision](#supervision) off or on (when the card draws no fields; otherwise `S` is typed). The line under the Jobs Page's head says per state what is missing (no file, a file that does not load, a Project not listed, no worker running, `worker.manual`; see [Is the worker running?](jobs.md#is-the-worker-running)), and the footer shows `Shift+W`.

### From a shell

Run these in a directory bound to the Project.

```sh
tern-kata worker init                    # writes worker.toml for this Project
tern-kata worker init --executor laptop --actor dangerboi --command omp --model anthropic/claude-sonnet-5-5 --thinking medium
tern-kata worker add                     # in each further Project's directory
tern-kata worker edit                    # change the file by hand
tern-kata worker upgrade                 # list the secrets and command steps existing jobs use
tern-kata worker doctor                  # check the result
```

- **`init`** writes a new file for this Project: its checkout, a `default` profile, capacity 3. The five optional flags set the values the Set up card prefills; one you leave out keeps its default, and a value the loader refuses is refused naming it, with nothing written. It refuses when the file exists (use `add`) or the directory is not bound. It ends by printing the path, a line of the trust note, and that the plugin's host half starts the worker within 10 seconds (else run `tern-kata worker`).
- **`add`** adds this Project to an existing file, with its checkout, and leaves every other line and comment byte for byte as it was. It refuses when there is no file (use `init`), the directory is not bound, or the Project is already listed.
- **`edit`** opens the file in `$VISUAL`, else `$EDITOR`, else `vi`, on a temporary copy. A result that does not load reopens the editor on your text with the problem as `#!` comment lines at the top, until it loads; an unchanged or empty result cancels. If `worker.toml` changed while you edited, nothing is written and the error names the temporary file that keeps your edit. It refuses with no file and points at `init`.

After any of them, a running worker reads the new file only after `tern-kata worker stop`; `edit` and `add` say so, and whether a worker runs.

## A two-Project `worker.toml`

After `worker init` in the `acme-shop` checkout and `worker add` in the `acme-infra` checkout, the file reads (comments abridged):

```toml
# Anyone who can write jobs in a listed Project can run prompts on this machine as you,
# and commands too in a Project you give commands = true.
executor = "laptop"
# actor = "dangerboi"

[[projects]]
name      = "acme-shop"
capacity  = 3
checkouts = ["acme-shop"]

[checkouts]
acme-shop = "/home/me/Code/acme-shop"
acme-infra = "/home/me/Code/acme-infra"

[profiles.default]
command = "omp"

[[projects]]
name      = "acme-infra"
capacity  = 3
checkouts = ["acme-infra"]
```

Each `[[projects]]` block lists its own checkout only, so a job in `acme-shop` cannot name the `acme-infra` directory. A profile without an `extensions` key runs omp with `--no-extensions`; see the [`extensions` row of the worker reference](worker-reference.md#workertoml). Every key is described there too.

## Restarting and stopping

`tern-kata worker stop` asks the running worker to stop. It is how a change to `worker.toml` takes effect: the plugin then starts a fresh worker that reads the file. The Pane sends the same request from the restart choice.

- **By default** (when idle) the worker admits nothing new, lets its runs in flight finish and report to kata, and exits with status 0 (the [reference](worker-reference.md#stopping-the-worker) names the runs it does not wait for). `tern-kata worker status` says it is stopping and how many runs it waits for.
- **`--now`** ends it at once. The runs it interrupts are held `interrupted` and resumable, as after a terminate signal. A run of an [hc profile](worker-reference.md#hc-profiles) is not interrupted: its terminal keeps running and the next worker watches it again. A `--now` during a drain upgrades the drain.

The command prints the mode, the runs in flight and whether a fresh worker follows: it does when the plugin supervises this worker; a worker you started by hand, or one under `worker.manual`, stays stopped. The [reference](worker-reference.md#stopping-the-worker) has the refusals and what is kept.

## Supervision

The plugin's host half starts `tern-kata worker` when `worker.toml` exists and keeps it running, inside Tern's session daemon, so no window is needed. You do not start the worker yourself; `tern-kata worker` in a terminal is for a worker you want to watch.

The host half doesn't read the config folder itself: while no worker of its own runs, it asks `tern-kata worker supervised` every 10 seconds, which answers with `worker.toml`'s text when this machine's worker is supervised, or names the worker that already runs. The binary and the window plugin are installed separately, so update them together with `tern-kata update`, which also brings this machine's plugin copy to the binary's version and, when the worker is supervised, stops it when idle so the plugin starts the new binary (a worker started by hand is only named: restart it yourself): a tern-kata too old to know `worker supervised` leaves the worker unstarted, and the host half logs this once per daemon with the advice to update tern-kata.

- **Restarts.** It starts the worker again whenever it exits, after 1 second, then 2, 4 and so on up to a minute between tries. A worker that stayed up for a minute starts the count over.
- **When it starts.** When Tern's daemon starts, which a window does on demand and Tern's "Start at login" setting does at login. Nothing starts the daemon at boot or after a quit by itself: with Tern not running, no worker starts. A worker already running keeps running when the daemon stops (see below).
- **When it stops.** The worker has no time limit. A daemon with no panes stops about 12 seconds after the last window or `tern` command disconnects from it, and the host half stops with it, worker or no worker: the worker runs on, but nothing starts it again if it exits. That includes a daemon "Start at login" (`tern daemon --login`) started while no session has a pane. Keep a pane open on the host, such as a shell in a tab, to keep the daemon and the supervision running.
- **Finding the program.** The host half finds `tern-kata` on the daemon's `PATH` or in the folder the install scripts use (`~/.local/bin`, `%LOCALAPPDATA%\Programs\tern-kata`, `$TERN_KATA_INSTALL_DIR`). It gives the worker the daemon's `PATH` plus those folders, Tern's bundled omp, `~/go/bin` and Homebrew's, so `omp` resolves even when Tern was started from a launcher with a short `PATH`.
- **Logs.** Its log lines (`tern-kata: worker started`, `the worker exited with status ...`) are in Tern's daemon log. So is the worker's own log, each line as `tern-kata worker: <line>` within a second: a job paused after repeated failures, Project lease changes, a quarantined journal. A worker a plugin reload or a Tern update left running has no one reading its lines, so only its last line is logged, in the exit message. A worker you started by hand logs to its terminal. `tern-kata worker status` says whether Tern supervises the worker or you started it by hand, and names the installed binary's version when the worker runs another one; for a supervised worker it adds that `tern-kata worker stop` moves it to the installed version.

A worker the host half did not start is left running. This happens after a plugin reload (`tern plugin reload`, an install or update of the plugin, a change to a file in a checkout linked with `tern plugin link`; changes under `.git/`, so `git status`, do not reload it) or a Tern update loads the host half again while the worker runs on, after a daemon restart or `tern daemon stop` (Tern does not stop its children), and with a worker you started by hand. The host half logs one line naming that worker (`tern-kata: worker 1234 (tern-kata v0.7.2, started by Tern) runs on from an earlier load of the plugin, so the plugin starts none until it exits`; a worker started by hand, one that gave no version and one another supervisor started are named "is already running" instead) and starts none of its own while it runs. To stop the worker as well, run `tern-kata worker stop` after `tern daemon stop`: run before it, the plugin would start a fresh worker.

When that worker ends, the host half starts a new one. Tern tells it at once after a plugin reload or a Tern update, so the new worker starts within a second or two and the daemon log gets a line with the old worker's exit (`tern-kata: worker 1234 exited with status -1 (...); starting a new one`); the host half can name the worker only after it has logged the line naming the worker. After a daemon restart or for a worker you started by hand, it starts one within 10 seconds of its end and logs no exit.

### Turning supervision off

Create an empty `worker.manual` next to `worker.toml`, or press `S` on the Worker card, which does it for you. The host half then starts no worker and looks again every 10 seconds. Deleting `worker.toml` has the same effect. Use it to run the worker from a service of your own: on Linux and macOS, `tern-kata worker service install` writes and loads a systemd user unit or a launchd agent for you (see [Running the worker as an OS service](worker-reference.md#running-the-worker-as-an-os-service)).

The marker cannot stop a worker that already runs: create it first, or the host half starts a new one, then run `tern-kata worker stop`. The card writes the marker before the stop request and asks how the running worker stops (when idle or now). Removing the marker, or `S` again, turns supervision on, and the plugin starts the worker within 10 seconds. The card and the line under the Jobs Page's head show the state.

`tern plugin remove tern-kata`, or disabling the plugin in Tern's settings, removes the host half altogether, together with the window half.

## Only when: conditions and skips

A job whose `options.conditions` caps its runs (`runs_per_day`, `runs_per_week`) or their spend (`spend_per_day`, `spend_per_week`; counts what omp recorded for each run, [subagents and advisors included](worker-reference.md#cost-and-cost-cap)) starts a scheduled run only while the cap has room, and with `new_commits` only when its checkout has commits since the last run of the job that succeeded (the worker runs git in the job's checkout and gives the agent the commit list). When a due occurrence is over the limit the worker skips it: no kata Run, no Issue, no slot, and no catch-up later. `tern-kata worker status` lists each job's recent skips with the latest reason, and a job whose conditions cannot be checked as blocked. Only the worker that holds the Project's lease applies the conditions; a worker on another machine that does not know them runs the job anyway. See [Conditions and skips](worker-reference.md#conditions-and-skips).

## Worker widget

**Toggle worker widget** (palette) shows tern-kata's worker widget in the widget bar (a window mount). It shows "N running" (or "idle"), or "N held" in the warning tone while a run waits for you, and a ring of the worker's slots in use. A click opens a card above it, which lists each held run, headed by its Issue's ref and title (the title as the Issue had it when the run started; a `tern-kata` binary from before titles shows the ref alone), with its job and how long it has been held on the line below (`review · 2h`; the age is `<1m`, `4m`, `2h`, `3d` or `1w`, with no space, and a run without a job reads "Held") and the hold in words under that ("Quota reached: …", not "agent_quota: …"), whole. Every held run has its row, and the card scrolls when they are many; the ages stay current to the minute while it is open. The card ends with the worker's executor and what it is doing: "1 running" or "idle", and the slots in use over all its Projects, as `worker status` counts them ("2 of 4 slots"), and **Open Jobs page**.

Under the held runs, **Spend limits** lists each job with a [`spend_per_day` or `spend_per_week`](jobs.md) limit, with a meter for each: "$1.20 of $2.50 today". At the limit the meter is full, in the warning tone, and the line adds "limit reached"; when runs of the window reported no cost the line says the sum is partial. Two such jobs with one name, in different Projects, show their Project beside it. The card carries the first 12 jobs and counts the rest.

A run the worker would resume has a **Resume** button, as `U` on the Runs Page does; a login or quota hold is resumable, so log in again or wait for the limit to reset first. A run the worker would no longer resume but would abandon (its omp session is gone, or it was held before anything ran) has an **Abandon** button, outlined in the error colour, as `Shift+A` does. A run the worker would take neither verb for yet (its hold is still being reported) has none. The buttons and **Open Jobs page** go to the kata Pane in the current tab, which they open when there is none: the Pane asks the worker, and its answer ("Resuming the run…", "Abandoned the run.", or "Cannot resume the run: …" with the reason) is a toast in the Pane. The run leaves the card at the worker's next change, within about 10 seconds. The card is up to that old, so Abandon first reads the worker again and refuses a run that read shows is no longer held ("it is no longer held"); it never cancels a run that has resumed. In the card, ↑ and ↓ move between the runs, Enter presses the selected run's button, and Esc, the × or a click outside closes it. The card closes when a button is pressed, as the Pane takes the focus.

The widget shows while a worker runs on the session host and is gone while none does; it also shows nothing for a worker the plugin did not start (one you started by hand, or one left from an earlier daemon) while `worker.manual` or a missing `worker.toml` turns supervision off. A worker the plugin started stays shown until it exits, and shows about 2 seconds after it starts. The widget goes away when the installed `tern-kata` can no longer be found. A status answer the plugin cannot read is logged and the last summary stays. It is off until the palette command turns it on, and the command turns it off again; the choice is kept on each machine and survives a plugin reload.

The host half, on the session host, keeps the worker's summary and sends it to windows (the state push), so every window attached to that host shows the session host's worker, a remote window included. A window on the session host's machine starts from the copy the host half keeps, and any window hears the host half's next change once a pane in it has had a folder change, a finished command or a new title (an agent chat sets its title as it works). When a pane of another host takes focus, the window also asks that host for its current state, at most once every 5 seconds while the host answers, so a remote window attached to an idle host fills without waiting for a push. A host that cannot answer (an older tern-kata plugin or Tern, no tern-kata, not connected) leaves the window as it was, with no message. After a failed request the window tries once more, 5 seconds later, if the focus is still on that host, and a failed request does not hold off the next focus: that asks at once. A title resends an unchanged state at most once every 5 seconds per pane, and a changed one at once.

### Held-run notices

When a host's worker holds a run, every window that hears the push tells you, whether or not the widget is on: with Tern in the background, a system notification such as "kata#a1b2 is held" with the Issue's title and the hold in words below it ("2 runs are held" with their refs when several are held at once), which **Show held runs** opens when you click it; with Tern in front, the same text as a warning toast. Each host has its own notification, replaced by its next one and taken back once that host holds no run; a click shows the held runs when the focused pane is on that host (the host the worker widget shows), and otherwise asks you to focus a pane of that host first (or, for a pane whose host the window has not heard from yet, to change folder or run a command in it). Each hold is announced once: a run resumed and held again is announced again, one that leaves a long list and comes back is not. Runs already held when a window first hears a host (at window start, or after a plugin reload) are not announced: the widget shows them. A host that sends its state without a host id (its `tern-kata` could not read the id) announces nothing.

The widget replaces the one earlier versions placed with **Add worker widget** or Edit widgets…, which Tern drew itself: that command is gone, and the first time a window loads this version, `tern-kata/worker` is taken out of the bar's `widgets` setting and the mount is turned on in its place. Without that old widget in the bar the mount stays off until you turn it on.

## Commands

```sh
tern-kata worker doctor      # checks the file, checkouts, commands, secrets, kata and each Project's lease; says how to fix them
tern-kata worker status      # what it serves, runs and refuses; held runs with their reasons; each job's recent skips
tern-kata worker             # runs in the foreground; `Ctrl+C` stops it (a supervised worker needs no start)
tern-kata worker stop [--now]
tern-kata run <job-uid>      # run an adapter prompt job now
tern-kata worker resume <run-uid>    # continue a held run in its omp session (an hc profile's run starts a new terminal)
tern-kata worker resume <job>        # lift the pause after repeated failed runs (job uid or name; turns the job back on in kata; `worker status` names the paused jobs)
tern-kata worker abandon <run-uid>   # give up a held run (kata records it cancelled), stop a running one, or settle one whose local state is lost
tern-kata worker service install|uninstall|status   # run the worker as a systemd user unit or launchd agent instead
```

`tern-kata worker --takeover` moves a Project's lease on purpose (see [state and leases](worker-reference.md#state-and-leases)). `tern-kata --help` lists every command.

See also [Jobs](jobs.md) for making jobs, [Runs](runs.md) for watching them, and the [worker reference](worker-reference.md) for held runs, recovery and the complete `worker.toml` key list.
