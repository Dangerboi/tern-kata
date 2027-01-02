# Changelog

All notable changes to tern-kata are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [semantic versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.29.0] - 2027-01-02

### Added

#### Agents

- Crunch works through a Project's ready Issues: a lead agent prepares them, asks you what it cannot decide, and has each worked by a subagent on its own branch. Start it with `Shift+Z` or `tern-kata crunch`. The lead and its agents can be omp, Claude Code, pi (with `--full-agents`) or Codex.
  - It works on the Project shown or on any other: choose it on the start card, or name it with `--project <name>` from any folder.
  - Preview a run first, and choose its label, lowest priority and limits. The card suggests the Project's labels as you type. A start that would find nothing to work on is refused with the reason, such as a label no open Issue has. You can pause, resume and stop it.
  - A **Crunch** Page (`7`) lists the run's waiting questions, the one that holds up most first. Choose an answer, write your own, put one off or take all recommendations. A waiting question also raises an Attention request. Without a run the Page lists the Project's earlier ones, and it always lists the runs in other Projects.
  - With `--full-agents`, or "Full agents" on the start card, each Issue is worked by an agent in a terminal of its own that you can open and write to. It goes on if the lead stops.
  - Finished work stays on its branch. For an Issue handed to you as finished, the summary names the branch and its folder. Issues that depend on it wait until you merge it.
  - With `--pr`, the run pushes each finished branch and opens a pull request for it, in the upstream repository when you work in a fork. Needs a GitHub remote and a logged-in `gh`.
  - With `--merge`, the run also merges those pull requests once their checks passed, one at a time, and then starts the Issues that waited for them. It needs write access. Pull requests that change CI, releases, credentials, permissions or hooks are left for you.
  - An agent that shows no progress for two checks gets one recovery attempt; then its Issue is handed to you with its branch. A long command that is still running does not count as stuck.
- pi agents can be messaged and interrupted, continue their session after a restart, and can coordinate or join a Team. A message sent while one was down arrives when it continues.
- Codex agents can be messaged and interrupted, continue their session after a restart, and can coordinate or join a Team. A message arrives after the current turn; after an interrupt it waits until you type into the agent. Not on Windows.
- Claude Code agents can be messaged and interrupted, continue their session after a restart, and can coordinate or join a Team. The Agent card shows the question or permission they wait on and a usage limit or login error.
- The Agent badge and card show whether a Claude Code, pi or Codex agent is working, waiting for you, idle or exited. A waiting one raises an Attention request, as an omp agent does. An agent reads state unknown until its program has reported once, and can read unknown on another host or under Windows `cmd.exe`.

#### Tern window

- Right-click a Tern tab whose focused pane is an agent tern-kata started on this machine and choose **Open `project#id`** to open its Issue in the kata Pane. Needs Tern 1.1.0.

### Changed

#### Agents

- Where messages, interrupt or a team are off for a Claude Code, pi or Codex agent, the reason now names the program.

#### Tern window

- The kata Pane is no longer listed among Tern's agents (Tern 1.0.8 or later). It counts as a terminal now, so Tern's broadcast input can include it.

### Fixed

#### Agents

- An agent that continued its session after a restart no longer gets the messages it had already received a second time, apart from one it has not cleared.
- A coordinator's child no longer takes another actor's comment for its coordinator's when that comment carries the coordinator's teammate name.
- A message that names a comment by something other than a comment id no longer puts that text into the command the agent is told to run.
- A `kata` command that never answers is given up after 30 seconds, so it no longer holds back the agent's later messages and notices.
- An agent that exited and is run again in its block can be found from other machines at once, not only after the Pane restarts or switches daemons.
- An agent whose line you run again in another shell is listed there and gets its messages, instead of staying tied to its old block.
  - While its earlier run is still running or suspended, the new copy says so and gets no messages.
- An omp agent whose line you typed after a `cd` or `clear` (`cd app && tern-kata agent …`, with a space after the `;` or around the `&&`) keeps its messages when Tern opens it again after a restart. Before, it came back as a plain `omp`.
- An agent whose line you ran in another shell stays there after a Tern restart when its old block is still open. Before, the copy Tern starts again in the old block could take its messages.
  - The old block's copy waits up to 10 seconds for it. It takes the agent only when the agent does not start in that shell, because you had quit it there for example.
- Stopping an agent from the Agent card when it is already gone says that nothing was stopped, instead of "Stopped".

#### Jobs and worker

- A scheduled job no longer runs twice when it is due at the very moment its Issue's scheduled date is reached, unless it catches up on every missed run. This could happen on a busy machine.

#### Worker widget

- The worker widget shows again right after a plugin reload when nothing else is in the widget bar, not only at your next click (seen with Tern 1.0.8).
- The worker widget comes back by itself when Tern cannot read the plugin's stored state at first.

#### Tern window

- A kata Pane that fails to start is closed with the reason also when Tern stopped the plugin once or twice for taking too long just before. It used to stay open without a word.

#### Command line

- `tern-kata serve` stops when its program is replaced even if nothing reads its output, and leaves no endpoint file behind when the reader of its output has gone.
- A stop signal that comes just before `kata tui` opens in place of tern-kata ends the start instead of being ignored.

## [0.28.1] - 2026-12-28

### Fixed

#### Agents

- Background agents stay in the hidden "kata agents" session on Tern 1.0.6, which renamed that session after the agent's Issue.
  - A session that already carries an Issue's name is not repaired: stop its agent, or rename the session to `kata agents`.
- Agents that tern-kata starts no longer go to sleep when idle, so a coordinator doesn't miss comments and closes on its children.
  - Each agent keeps its memory until its block closes; `tern keep-awake <block> off` lets one sleep.
  - Agents already running are not covered: run `tern keep-awake <block> on` for those.
- When a team's child starts but a step after it fails, such as its tab's name, that is now said: in the Pane, by `tern-kata team`, or in Tern's daemon log.
  - `Note` in the `--json` of `team start` and `team resume` says it too.

#### Jobs and worker

- When the worker, the team drive or the read of the Kata sidebar's ready Issues fails and prints no reason, the line in Tern's daemon log says so instead of leaving the reason empty.

#### Tern window

- The Pane no longer opens `kata tui` when Tern is busy as the Pane starts, or ends with an error when Tern is busy as the Pane comes back from an editor: tern-kata waits up to 5 s for Tern's answer instead of 1 s.
  - Another terminal still gets `kata tui` at once; one that answers no terminal query at all gets it after 5 s instead of 1 s.
  - In tmux it gives tmux up to 5 s too, instead of half a second.
- Tern no longer puts the kata Pane to sleep while it runs.
- `Ctrl+C` now ends tern-kata while a starting Pane waits for Tern.
- Other keys and pastes typed while the Pane waits for Tern no longer act on it when it appears.
- A Pane that is closed or told to stop while it waits for Tern now ends cleanly, also on the way back from an editor, where your edited Draft is kept.

## [0.28.0] - 2026-12-27

### Added

#### Jobs and worker

- The worker widget's card shows what each job with a daily or weekly spend limit has spent, with a meter for each limit.
  - At the limit the meter is full and the line says "limit reached"; a sum that misses runs with no reported cost says it is partial.

#### Tern window

- **New kata Issue…** starts its Body with the text selected in the focused pane: a quote from an agent chat, a fenced block from a terminal.
- The menu of picked diff lines in a git block or review has **New kata Issue…**, which starts the Body with the file and lines.
- The plugin and its palette commands show kata's mark, and Settings › Keyboard says what each command does.

### Fixed

#### Agents

- Focusing an agent you parked in Tern brings it back, in whichever window parked it, instead of failing with Tern's error.
  - Opening a parked agent beside the Pane (`Enter` on a Background agent not opened yet) and sending it back work too, for one parked in the Pane's window.
  - A Background agent you parked no longer raises an error when it would go back by itself: it stays parked.
  - It works from a Tern window on another machine too, once tern-kata is updated there. With an older plugin there, that window shows a file that says what to do.
- With several Tern windows open, a kata Pane outside the first one no longer drops the agents of the first window as closed, and reaches them for focus, interrupt and stop.
- On Windows with `cmd.exe` as Tern's shell, an agent you start with `W` gets its tab beside the kata Pane that started it, and a new agent is also recognised while the kata daemon cannot be reached.
- **A key for an agent on an empty Agent card** (`Enter`, `B`, `I`, `X`, `M`, `R`) now says that the Issue has no agent yet. Before, it did nothing, also in the moment after a start when the agent already runs but the card does not list it yet.

#### Jobs and worker

- After a restart, the worker no longer holds a run whose agent it has just started (as `group_unproven`, `interrupted` or `launch_unproven`).
- After a restart, the worker starts nothing an earlier worker left behind until it has the Project's lease or sees that another worker has it; before, a lease it could not read did not stop an admitted run.
- An abandon the worker has accepted is no longer lost when it puts the run on hold at that moment: the run ends cancelled when its process is known to be gone, and is held when that cannot be told.
- When the disk is full while the worker sorts out an interrupted run after a restart, it tries again after a second and then ever less often, up to once a minute; before, the run kept its slot until the next restart.
- A run the worker cannot get on with, for example because the disk is full, is tried again after a second and then ever less often, up to once a minute; before, it could be tried hundreds of times a second.
  - After a kata outage a run can take up to a minute to go on once the worker has reached kata again.
- Resuming a held run while the worker is looking for its old process no longer lets the Project run one job more than its capacity, and the agent starts once that look is over instead of up to a minute later.
- A run you abandon just as its agent turns out not to start (a missing checkout, say), or while the worker stops it for that or for its time limit, ends cancelled, not failed, and sends no failure notice.
- When sending a prompt to a waiting agent fails and you abandon the run at that moment, the hold names the send error; before, it said the worker had stopped.
- `tern-kata worker stop` no longer waits without end for a run in a Project the worker has not been able to look up in kata since it started. The next start goes on with it.
- When a prompt put in an agent's inbox cannot be confirmed, the worker also tries to take the request back out of the inbox when it holds the run.
- A run whose journal is damaged while the worker runs keeps its slot only until its agent is known to be gone; before, it kept the slot until the worker restarted.
  - A run caught while its agent was being started keeps the slot until you abandon it, unless the worker stopped that agent itself, or hc shows that it never started.
  - `tern-kata worker status` names such a run and says what frees the slot.
  - A stop no longer waits without end for a report such a run can never send.
- A job that forbids overlap no longer runs again beside an agent whose run's journal was damaged. It waits until you abandon that run, also after a restart, and then only while the agent still runs, or for 5 minutes when the agent cannot be checked.
  - `tern-kata worker status` and a refused run say what the job waits for.
  - Abandoning such a run stops its omp agent when the worker runs it; before, the agent ran on to its time limit.
  - A cancel asked in kata abandons such a run too; before, it was dropped without a word.
  - A journal damaged while no worker ran holds no job back, as before.
- A job you fix before its `unsupported` report has reached kata is reported again when the same problem comes back within the hour; before, the worker took it for already reported.
- On a federation spoke, Run now (`Shift+R`) and cancelling a running run (`Shift+A`) work when this machine's worker runs the job; before, kata refused both.
- The inbox request of a held run whose agent cannot be checked names the process group or `hc` terminal that cannot be checked.

## [0.27.1] - 2026-12-26

### Changed

#### Requirements

- **Breaking:** version 0.27.0 was never published, so this release carries all its changes, listed in [the 0.27.0 section](https://github.com/Dangerboi/tern-kata/blob/main/CHANGELOG.md#0270---2026-12-26) of the changelog. It needs Tern 1.0.2 or newer and a kata daemon v0.25.0 or newer: update Tern, then run `kata update` and `kata daemon restart` on each machine whose daemon you use.
  - New: nested saved views, `max_cost` for worker runs, pending tool approvals, read-only kata connections, pull requests on Issues.
  - Do not install the tag `v0.27.0`: it names the commit before that release.

## [0.27.0] - 2026-12-26

### Added

#### Agents

- While an omp agent waits for you to approve a tool call, the Agent card names the call, with the first line of its command or its path, and the Attention request names the tool.

#### Issues and Pages

- Saved views and Collections nest the children of their Issues, across Projects and whether or not they match the filters. Needs kata v0.28 or newer.
  - Closed children follow the list's status, and a child from another Project than its parent shows as `project#id`.
- An Issue's detail shows its pull request and the state kata last heard (`work.pr_url`, `work.pr_state`). A closed Issue whose PR was last reported open is flagged **PR open** on rows and Board cards.

#### Jobs and worker

- `max_cost` on a `worker.toml` profile or in a job's `options` caps what one run may spend; the lowest cap wins. A run stopped by its cap fails and is not retried.
  - A `--max-cost` already in a profile's `args` still limits each attempt, as before. It is not the run's cap: a step it stops is retried unless the run has a `max_cost`.

#### Daemons and Federation

- On a read-only kata connection the Pane shows **Read-only**, refuses writes up front, makes no automatic writes and starts no agents. A change kata refuses as read-only makes the Pane ask again.
  - The Token card can make read-only tokens, and the Credentials Page shows each token's access. Both need kata v0.28 or newer.
  - A daemon run with `--insecure-readonly` gives no live updates.

#### Tern window

- A window attached to a remote host asks that host for its state when you focus one of its panes, so its worker and ready Issues show, and are current, without waiting for a folder change or a command there.

### Changed

#### Requirements

- **Breaking:** tern-kata needs Tern 1.0.2 or newer and a kata daemon v0.25.0 or newer. Update Tern, then run `kata update` and `kata daemon restart` on each machine whose daemon you use.
  - An older Tern gets `kata tui`; the Pane, the worker and `tern-kata update` refuse an older daemon.
  - On a window machine whose Tern is too old to load the plugin whole, a toast names the installed version and the one it needs, or asks you to restart Tern when it was already updated on disk.
  - Coming from before kata v0.21, a PostgreSQL store also needs `kata storage postgres migrate` with the daemon stopped, and older kata binaries cannot open the database afterwards.

#### Agents

- Tern itself clears the waiting mark of an agent that went back to work. With omp's Program Status setting off, or omp older than 18.8.7, the mark stays until you focus the pane.
- The first message of an agent on an Issue has it read the Issue with `kata show <ref> --agent`, and says how to print one comment whole with kata v0.28 or later.
- The bundled `kata` skill describes kata v0.28, `kata brief`, `kata ready --sort priority` and the stricter duplicate check included.

#### Issues and Pages

- In Tern, the `…` button on a Board card opens Tern's own drop-down menu.

#### Jobs and worker

- A run's cost includes its subagents, its advisors and omp's side requests, so `spend_per_day` and `spend_per_week` count all of it and can trip earlier.
- A job the worker had paused while its kata daemon had no job pause is paused in kata too, after the upgrade.

### Fixed

#### Issues and Pages

- Dragging a card on the Board no longer scrolls its column back to the top.
- The kata Pane gets keys it missed or misread: `F13` to `F20`, `F3` with a modifier, and keys with modifiers under tmux.

#### Jobs and worker

- A held run that cannot be resumed no longer tells you to resume it.

## [0.26.2] - 2026-12-26

### Changed

#### Jobs and worker

- The daemon log names a worker the plugin itself started as running on from an earlier load of the plugin (after a plugin reload, a Tern update or a daemon restart), not as "already running".

### Fixed

#### Agents

- On Tern 1.0.2 and newer, a parked agent is no longer treated as closed: it keeps its entry, prompt file and worktree.
- On Windows with `cmd.exe` as Tern's shell, the window recognises this machine's kata agents again: Go to waiting agent, the sidebar's waiting rows, alert clearing and opening hidden agents.
  - It knows a new one from the plugin's next look, about 10 seconds, or once the kata daemon can be reached. Its tab usually stays where Tern opened it.

#### Issues and Pages

- An Issue that kata v0.28 refuses as a duplicate can be created anyway: the Create card lists the matches and offers **Create anyway** (`Ctrl+F`), also after a quick create.
  - kata refuses a title that matches an open Issue's, or a title and body very similar to any Issue's, closed ones included.
  - With another card open, or no Page shown, the quick create's toast names the matches and the text is not kept.
- Closing a parent with open children on kata v0.28 names each child once and shows no `kata` command.

#### Jobs and worker

- Each omp agent the worker starts has an omp daemon of its own, so a run no longer starts or joins the one your other omp sessions share.
  - The shared daemon no longer keeps a run's job secrets and `KATA_AUTHOR` after the run, and on Windows the end of a run no longer ends it.
  - Command steps that run omp are unchanged.
- A report whose cause is fixed while the worker is sending reports is dropped on the next pass, not up to an hour later, so a cause that returns is reported again.
- **Breaking:** a worker secret may no longer alias a credential source named in kata's `config.toml`. If the worker refuses a secret of yours for this, give the job a credential of its own: another `file` or `env` in `worker.toml`.
  - A `file` that is the `token_file` of `[auth]`, `[agentsview]`, `[mcp]` or a `[[daemon]]` entry, or an `env` that is one of their `token_env` names (compared without case on Windows), is refused. So is `KATA_MCP_TOKEN_FILE`, as a file or as an `env`.
  - A local `[[daemon]]` profile's `home` is guarded like `KATA_HOME`: its files and the sources its own `config.toml` names.
  - A hard link to kata's `auth-token` or to such a file, and the target of an `auth-token` that is a link out of kata's home, are refused too.
  - A secret the worker refuses mid-run is still masked in step summaries (only regular files are read for masking).
  - On macOS and Windows a credential path that is not written yet matches a secret path spelled in another case.

#### Daemons and Federation

- Search by meaning on kata v0.28 reads "turning off · needs a kata daemon restart" after a Turn off, not "set up", and "on · your hub's search" on a federation spoke that uses its hub's search, not "off".
  - On such a spoke, a search by words in a Project the hub's search does not cover says so.

#### Tern window

- **New kata Issue…** is bound to `Ctrl+Shift+F8` instead of `Ctrl+Shift+F9`, which Tern 1.0.3 and newer use for a new session on Linux and Windows: there the old shortcut no longer opened the Quick-create modal. The key changes on macOS too.
- In a window on another machine's session host, every pane of that host shows the host's state in the Kata sidebar and the mounts, not only a pane that carried a push.
  - Panes opened after the push or after the focus show it too.
  - Closing the last pane that sent it returns the others to reading.

## [0.26.1] - 2026-12-16

### Fixed

#### Tern window

- A window used only for agent chats on the session host gets the host's state as soon as a chat there changes its title: the Kata sidebar no longer stays at "reading…", nor the worker widget empty, until a terminal pane changes folder or finishes a command.
  - Agent chats set their title as they work; a chat resends an unchanged state at most once every 5 seconds, and a change still goes out at once. A window whose chats are all idle still waits for the next title, folder change or finished command.

## [0.26.0] - 2026-12-16

### Added

#### Agents

- Teams start their next child, end and clean up after exited agents with no kata Pane open: the plugin's host half runs `tern-kata team drive` after each worker poll.
  - It starts children only for a team started under its recorded actor, in the checkout `agent.toml` or `worker.toml` names; a team whose Project has no such checkout waits for a kata Pane.
  - It runs in a slot of its own beside the host half's other questions, so a long start never delays the look at the worker; a plugin reload can leave the earlier drive running beside the new one, and the guarded writes keep both safe.
  - It retires the entries of agents whose block Tern no longer lists once the block has stayed missing for a minute across two drives and the host half has been loaded for a minute, since a Tern restoring its panes after a restart lists only some of them.
  - A drive that does not know when the host half loaded (`team start`, `team resume`, `team drive` run by hand) marks missing blocks and clears the mark of listed ones, but retires nothing.
  - A missing block counts as exited for a team's places and its Coordinator only once retired; a block Tern lists as exited counts at once.

#### Issues and Pages

- An Issue closed as a duplicate or superseded names the Issue its close points at in its facts, as "Duplicate of" or "Superseded by" with that Issue's id and title; a click opens it. Needs kata v0.27 or newer.
- `Shift+B` (and a context-menu row) turns kata's unblock notice on or off for an open Issue, and the detail's "When unblocked" fact shows who kata will tell. Turning it on needs kata v0.27 or newer (turning it off works on any daemon); a federated Project's hub must run it too.

#### Jobs and worker

- The Jobs Page shows why a Recurring Issue does or does not dispatch ("Why", in kata's words) and its delivery: state, next due, pending, last child and last sweep. A row reads `behind` or `error`, or the pause only kata knows. Needs kata v0.27 or newer.

#### Command line

- `tern-kata start <ref>` starts an interactive agent on an Issue, as the Agent card's `S`, `T` and `G` do.
  - It starts in the background by default, `--split` beside the block in `TERN_PANE`, or `--tab`; `--worktree` gives the keys' Shift forms.
  - `--daemon <name>` starts it on that daemon and `--json` prints the started agent.
- `tern-kata stop <ref|block>` stops an agent as the Agent card's `X` does, by Issue or by block.
  - Unlike `X`, it writes the hand-off to a person only with `--hand-off`.
  - `stop`, `agents`, `message` and `team` read a short id as `start` does, on the daemon they reach: an agent or team of that daemon matches by the Issue, one of another daemon by its `project#id`. Another Project's is never taken for it, and an unknown short id is refused as `start` refuses it.
  - The exception is an agent or team of another daemon in the folder's Project, which is found: a daemon that lacks the folder's Project says the same as one without the Issue.
  - With no daemon running, the folder's `.kata.toml` Project alone names the Issue; a folder with no `.kata.toml` takes the one Project with that short id, else asks for `project#id`.
    - `stop --hand-off` holds a tagged agent's hand-off for its daemon. An untagged agent's cannot be held: it stops and the command exits 1, saying the hand-off needs the daemon.
    - `team <ref>`, `team pause` and `team resume` refuse several teams of one Issue on different daemons, naming the daemons, when only the folder's Binding names the Issue (no daemon answered). `team <ref>` omits the children.
    - A hand-off of a tagged agent whose daemon stops answering reports the connection error; the note about agents started before tern-kata tagged their daemon is for untagged agents only.
- `tern-kata worktree remove <ref>` removes the Issue worktree as `Shift+W` does.
  - It never forces a tree with changes and keeps an unmerged branch.
  - Like `stop`, it refuses as the card does and takes `--json`.
- `tern-kata team start <ref>`, `team pause <ref>` and `team resume <ref>` start, pause and resume a team as the Agent card's **Start a team…** and `P` do, refused as the card refuses.
  - `team start` takes `--limit <1-8>`, `--no-worktrees` and one of `--background`, `--split` or `--tab`.
  - A start and a resume drive the queue once, so the first child is running when the command returns.
  - `tern-kata team <ref> --json` and these verbs print the team as one JSON object.
- `tern-kata team drive [--daemon <name>]` runs one drive of the teams by hand: it prints a line per agent it started, nothing when there is nothing to do, and exits 1 with one line on a failure.
- `tern-kata snapshot --json [<folder>...]` prints what the Kata sidebar reads: each folder's Binding, the ready Issues of each Project named and the agents of this host that have not exited.
  - A folder defaults to the working directory; one whose `.kata.toml` names no Project says it has none.
  - Each Project lists at most 20 ready Issues in priority order (short id, title and priority) and the count of all of them.
  - Each agent carries its prompt file and Issue ref.
  - It also prints this host's id (`HostID`), which the host half sends with the state it pushes.

#### Tern window

- **Toggle worker widget** (palette) shows the kata worker widget in the widget bar while a worker runs on the session host: "2 running", "1 held" in the warning tone, or "idle".
  - It is off by default, and the choice is kept across restarts and plugin reloads.
  - A click opens its card: each held run with its Issue ref, title, job, how long it has been held and the hold's reason in words, and a footer naming the worker's executor and "N running · X of Y slots".
  - A held run the worker would resume has a **Resume** button, one it would only abandon an **Abandon** button. Both, and **Open Jobs page**, act in the kata Pane, which opens when there is none, and answer with a toast there; **Abandon** reads the worker first and acts only on a run its answer lists as held.
  - `↑` and `↓` move between the runs, `Enter` presses the selected run's button, and `Esc` or a click outside closes the card.
- A run the worker newly holds is announced in every window: a system notification while Tern is in the background (Tern 0.9.57 or newer), else a warning toast. The notification is taken back once the host holds none; a click shows the held runs when the focused pane is on that host, and otherwise asks you to focus one of its panes.
- A kata agent that waited for you and goes back to work without its pane being looked at, as after a reply from the Pane, loses its waiting mark on the tab and in Tern's inbox (Tern 0.9.57 or newer).
- A window that shows panes of several hosts draws the worker widget, the Kata sidebar, the waiting agents and the Issue actions picker from the focused pane's host.
  - The copy of the state in `tern.kv` fills in only the window machine's own host; a pane of another host shows nothing until its host sends its state.
  - The host half sends its state with its host id once its first ask for the id has answered, then at every folder change and every finished command in a pane, so a window reloaded or attached later fills in at its next one. A host that cannot read its id (no binary, a failed ask, a binary from before ids) sends without one.
  - A state that names no host id belongs to the pane that sent it: no other host's pane shows it, however alike their texts, and it goes when that pane closes or sends one with an id. This window's own host's panes that have not sent one show this host's state without an id.
  - A state sent for a pane that closes before it is read is dropped.
- **Toggle Kata sidebar** (palette) shows the ready Issues of the focused folder's Project in Tern's sidebar. It is off until you turn it on, and remembered.
  - It shows only with side tabs that stay shown, and the toggle says so with top tabs or side tabs that auto-hide.
  - The head names the Project and its ready count ("20 of 37" when the list is cut); each row is a priority dot, the Issue's id and its title.
  - A click, or `↑`/`↓` and `Enter`, opens the Issue in the kata Pane; **Open Kata Pane** is at the foot.
  - The list follows focus between panes in different Projects. A folder with no Project, a folder not read yet, a Project the daemon lacks and a failed read (the last list stays, marked stale) each say so.
  - A `tern-kata` binary from before `snapshot` makes it say "update tern-kata".
- **New kata Issue…** (palette, `Ctrl+Shift+F9`, or the ＋ in the Kata sidebar's head) opens the **Quick-create** modal for the focused pane's folder's Project. Needs `tern-kata` and the plugin from the same release.
  - It takes a Title, a Priority (none, P0 to P4), Labels (comma-separated), a Body and a **Claim it** switch, which claims with no timer.
  - `Enter` in the title, or **Create**, files the Issue through the kata Pane, which starts if none runs and takes focus. Its toast names the new ref with an **Open** button, or kata's error.
  - On an error the text stays in the Pane's Create card, which sends the same request again, so a retry never files the Issue twice. When another card is open, or the Pane's Project or first read of kata fails to load before the request could be sent, only a toast names the title and the error and says the text was not kept.
  - A blank title is refused, `Esc` and **Cancel** send nothing, and a folder with no Project says so and offers **Open kata Pane**.
- While a kata agent waits for you, the Kata sidebar's **Waiting on you** section tops it, the agent that began waiting last first.
  - Each row is the agent's Issue ref, how long it has waited and the first line of what it asks; the row leaves when the agent stops waiting.
  - A click, or `Enter` on a focused row, goes to the agent as **Go to waiting agent** does.
  - The wait counts from when the window saw the agent begin to wait, so an agent already waiting when the window loaded reads "—".
  - A window reads what its agents ask each time the panel is put up there, also when another window turned the sidebar on.
- Alt with the click that opens a kata link (Ctrl+Alt-click in a terminal, Alt-click in a chat) opens the **Issue actions menu**, headed by the Issue's ref, instead of the Issue: Open in Kata Pane, Comment…, Claim, Close as done…, Copy ref and Copy link. A plain click is unchanged. Claim takes the Issue with no time limit.
- **Issue actions…** (palette) opens the same menu without a link, for an Issue picked from the ready Issues of the focused folder's Project (the Kata sidebar's list).
  - Its last row, **Type an Issue reference…**, takes a bare id (of that Project), `project#id` or a kata link.
  - A reference the link rule refuses, or a bare id in a folder with no Project, shows a toast and opens no menu; the toast also says when the folder is still being read or the session host's `tern-kata` is missing or older than the plugin.
- When Tern refuses to show the worker widget, the Kata sidebar, the Quick-create modal or the Issue actions menu, or one fails once shown, a warning toast names it and the others keep working.
  - A worker widget or Kata sidebar Tern refuses is turned off, also after a restart, until its toggle turns it on and tries again. One that fails once shown is off in that window only; its toggle then turns it off in every window, and again on to try it, or the window tries it when it starts again.
  - The modal and the menu are tried again at their next opening.

### Changed

#### Requirements

- **Breaking:** tern-kata needs Tern 0.9.55 or newer, which added the window mounts the worker widget is drawn with; the plugin declares them, so an older Tern does not load it as before, and the Pane opens `kata tui` and says so. Update Tern.
- **Breaking:** the kata worker widget is now turned on and off with **Toggle worker widget** (palette); Edit widgets… no longer places it, and **Add worker widget** is gone.
  - Once a window has received its first state from a session host on this version, an old `tern-kata/worker` in the `widgets` setting is removed and the widget is turned on in its place; with none there it stays off until you turn it on.
  - **Resume** and **Abandon** on a held run now run in the kata Pane, which opens when there is none, instead of in the background.

#### Tern window

- The worker card, quick-create card, Kata sidebar and Issue actions menu use the colours Tern 0.9.57 introduced: the cards are Tern's glass, and hover, chip and selection tones follow the theme. On Tern 0.9.55 and 0.9.56 they keep the colours they had. The priority-0 dot and the quick-create error now take the theme's red.
- "That agent is gone." and the Kata sidebar's refusal with top tabs are warning toasts, not info toasts.

#### Issues and Pages

- An Issue's Children table lists its open children first and folds the closed ones behind an "N closed" row; enter or a click on that row lists them below it, and again folds them.

#### Jobs and worker

- In a Project whose cron is paused in kata, every job that is not disabled, archived or hub-disabled reads "paused: Project cron paused" on the Jobs Page and in the Issue's Cron jobs, and is left out of the Runs Page's upcoming runs; before, only the page's banner said so.
- The worker's writes to an Issue name its executor as the teammate in kata's own history, and a message an agent sends with `tern-kata message` names that agent. An executor kata won't take as a teammate name writes as before, without one. Needs kata v0.27 or newer.
- While kata says the worker may not report cron runs in a Project (kata's `observe` grant), the worker sets every job of that Project aside, says why in `worker doctor`, and runs them again once kata reports the grant.
  - A run kata refuses before the worker knows is held as "Not allowed to report runs", and its per-run Issue is closed.

### Fixed

#### Install and update

- A new tern-kata release gets a second "is available" toast at the next check that reads the release, an hour or more later, in case Tern dropped the first because an error, warning or button toast was up.

#### Attachments

- Files attached under kata v0.27, whose references carry the file's SHA-256, and files reached through another kata server, which name their origin, are listed in the Attachments tab again; the Pane skipped them.

#### Issues and Pages

- On Windows, a folder below a volume mount point or a directory junction opens its Project instead of "Cannot open this Project: resolve workspace …: The system cannot find the path specified".
  - The worker starts with its state folder below one too, and `tern-kata update` finds its own file there.

#### Jobs and worker

- A cron job change, run or report kata refuses for a missing cron grant says that the daemon owner limits who may make it, followed by kata's hint naming the grant.
- A job the worker pauses after `pause_after_failures` failed runs in a row stays paused when two reads of the job list overlap; before, the worker could forget the pause and let a requested run through.
- A `worker.toml` secret file inside kata's home, or the file `KATA_AUTH_TOKEN_FILE` names, is refused also when it is spelled another way.
  - That covers a link (on Windows also a junction or mount point), a file not written yet, `..` after a link, and `KATA_AUTH_TOKEN_FILE` starting with `~`.
  - The check runs again at every read, so a folder that becomes such a link later is caught.
  - A secret path whose target cannot be known (a link loop, `..` after a missing folder) is refused while kata's home exists.
- On Windows, `worker setup` recognizes a checkout spelled through a junction or mount point as the one it already has.
- On Windows, `worker service` says it is for Linux and macOS only, instead of a path error when tern-kata is run from below a junction.

#### Daemons and Federation

- Linking Issues of Projects on different kata servers, or with a Project relayed from another server, says why kata refused the link instead of kata's raw error.

#### Tern window

- A kata Pane on a remote host wears kata's mark on its tab again on Tern 0.9.57 and newer, which changed how it hands remote Pane ids to plugins; older Tern still works.
- A tern-kata Pane that fails before it has drawn its screen shows the "Cannot start tern-kata" toast, however long it took to fail, as on a busy machine.
  - One that fails after it drew, or after it handed the Pane to `kata tui` (the fallback, which never draws a tern-kata screen; tern-kata titles the Pane "kata tui" first), closes silently.

## [0.25.0] - 2026-12-12

### Removed

#### Tern window

- The kata Pane no longer puts the requests held for your Inbox address on Tern's needs-you card or in its Notification Center: the card stayed up for as long as any request waited. The Attention Page still lists them.

### Fixed

#### Agents

- An agent's waiting request no longer drops off the Attention Page until the next read when kata failed every "agent exited without closing" request the Pane raised for it while the waiting request's own write was still unanswered.

## [0.24.0] - 2026-12-12

### Added

#### Install and update

- `tern-kata --version --json` prints one line of JSON with the version, the kind of build (`release`, `go-install` or `development`) and whether `tern-kata update` replaces this build (`self_update`); plain `--version` is unchanged.

#### Agents

- An agent's row on the Agent card, the Issue's Agent line and a team's line say "on daemon home" or "waits for daemon home" when the agent or team was started on another daemon than the Pane is connected to ("the unnamed default daemon" for one that is no catalog entry).
  - The Message card refuses such an agent, and a broadcast or the wrap-up sweep skips it and counts it.

#### Tern window

- A running kata Pane puts the requests held for your Inbox address on Tern's needs-you card and in its Notification Center, the worker's held and failed runs included.
  - Issues that are only stuck, need a human or carry the needs-review label make no card; a request asking you for a review does.
  - The requests the Pane raises for its own waiting agents make no card either: Tern shows cards for those itself.
  - The card names the Issue updated last and how many wait, and its title names the daemon; clicking it brings the Pane up over the current tab.
  - A new request on the card posts a system notification while Tern is in the background and brings back a card you put off; the card goes when nothing waits or the Pane quits.
  - Tern 0.9.52 or newer draws the card.
- The **Toggle tern-kata in a tab** palette command makes **Open tern-kata** and `F9` open the kata Pane in a new tab instead of a split beside the focused Pane; run it again to go back to the split.
  - Links and the other commands still open a kata Pane in the current tab.
- The kata Pane's restore after a Tern session daemon restart comes back on the daemon the Pane ran on: a Pane started with `KATA_HOME` or `KATA_SERVER` exported no longer returns on the default daemon, and a Pane on the default daemon is pinned to its home, so a restore in another environment cannot pick another daemon.
  - The Pane writes the daemon into its command as `--env NAME=VALUE` options, new and repeatable: `KATA_HOME` (always; the default home when unset), `KATA_AUTH_TOKEN_FILE`, `KATA_TRUST_PRIVATE_NETWORK`, and with `KATA_SERVER` also `KATA_ALLOW_INSECURE`, or without it `KATA_DB` and `KATA_POSTGRES_SCHEMA`.
  - Paths are made absolute, and `KATA_AUTHOR` becomes `--as` when the Pane had none.
  - A Pane started with `--env` takes its whole daemon route from those options, never from the environment Tern restores it in; a `KATA_HOME` that names the default home is left unset, which is the same daemon.
  - `KATA_AUTH_TOKEN` is never written into the command. A restored Pane keeps the token its environment holds only when that environment's `KATA_SERVER` is the server the Pane ran on; otherwise it shows its sign-in error until the token reaches it.
  - A Pane whose daemon cannot be written safely is not restored, and a restore it inherited is removed: `KATA_DSN` set, a `KATA_SERVER` with a user name or password, a control character in a value, or a command line too long for the restore record.
  - Switching daemons on the Daemons Page is not carried.

#### Command line

- `tern-kata agents` has a `DAEMON` column and lists, per daemon, what is kept for it: record removals, hand-offs, exit requests, request clears and branches.
- `tern-kata message` and `tern-kata team` refuse an agent or team of another daemon with `it runs on daemon home; use --daemon home`, and take `--daemon <name>` to reach that daemon; when that daemon does not say which it is they ask you to try again.

### Changed

#### Issues and Pages

- The key legend at the bottom of the kata Pane folds to one line at every width: Esc, a **keys** chip and the position counter.
  - Resting the pointer on the chip lists the keys of the current screen; clicking it unfolds the full legend, which folds again once a key runs or the screen changes.
  - While a popup card, a select or the Menu is open the legend shows that layer's keys, and folds again when it closes.
  - `?` still opens the full help sheet.

#### Command line

- `tern-kata serve` stops when the tern-kata binary it was started from is replaced, so kata-herdr starts the new one.
  - An update, a reinstall of the same version, a downgrade or another build all count, once the new binary answers `--version`; deleting the binary does not, unless on Linux the running file is deleted while another runnable copy sits at the same path.
  - Open Panes close and lose what they held in memory, such as unsent Drafts, and a kata save still in flight in an open Pane is cut too; kata-herdr reopens the Panes.

### Fixed

#### Agents

- A request the kata Pane raised for its waiting agent no longer stays on the Issue, on the daemon the Pane is connected to, after the agent stops or the Pane quits.
  - The Pane sends the requests for one Issue in order, so a clear never overtakes the raise before it, and a stop signal no longer cuts off a raise already sent.
  - Quitting also clears the requests whose raises kata has not answered yet; it gives up after a few seconds if kata does not answer.
- When kata fails the "agent exited without closing" request the kata Pane raises for its agent, the Pane raises it again on its next pass, even once the agent's tab is gone.
  - It tries up to three more times with one notice, then shows the agent's earlier waiting request on the needs-you card again; before, the Issue showed on neither needs-you card.
  - Switching daemons stops the retries.
- After the kata Pane switches daemons, a late answer from the old daemon to an agent request no longer sends a clear to the new daemon or makes the Pane read its Attention Page again.
- An agent's kata records stay on the daemon it was started on: after you switch daemons, its clear, exit request, stop hand-off, record, team children, team end message and the clear of a request raised for it no longer go to the new daemon.
  - What waits for the old daemon is kept in `agents.json` and retried until it lands, whenever a Pane is connected to that daemon again, also after a restart of the Pane.
  - Kept are the removal of a stopped or gone agent's record, its exit request, a stopped agent's hand-off (also when you switched while the stop ran), the clear of a raised request you quit on another daemon with, and the Issue's branch when its daemon did not answer.
  - A Pane claims an item while it runs it, and another takes it over once that Pane is closed or after five minutes, so a hand-off may be written again after a claim expires; a Pane that closes midway loses nothing.
  - A held hand-off is dropped when an agent works on its Issue again. A held branch is written only while the Issue still holds the branch it had and no newer branch is held for it; a 401, 408 or 429 keeps it held, another 4xx drops it.
  - An exit request is kept only for an agent of another daemon, and goes when the Pane has decided it or the daemon says the Issue is not there. Items kept for more than 30 days are dropped.
  - While the Pane cannot read its daemon's identity, agents that have a daemon are held the same way and marked "daemon not known yet".
  - The Pane asks for the identity again at each refresh of its agents, after each load of the Project and at each version check, and runs what was kept once it is known; a Pane that stays on one daemon retries what is kept at each version check.
  - A start that was under way when you switched is undone and named in the switch's Notice.
  - A tern-kata older than this fix drops the daemon tags and the kept items when it rewrites `agents.json`.

#### Issues and Pages

- On the Issues list the Children, Owner and Updated headers sit over their columns, and Updated no longer shows as `…` when its column fits; `open` status and Owner cells are upright in the normal text colour.
- A flagged row on the Issues list (needs human, stuck, or a date or Agent badge) keeps as much of its title as the row has room for, instead of a few characters beside an empty gap; on a narrow Pane the title keeps a minimum width, then the Agent badge gives way, and the attention word stays.
- The Issue detail leaves space between the facts panel and the body, and room below the end of its content.
- On Windows, pressing Ctrl+C or Ctrl+Break in the editor the kata Pane opens for a Draft no longer ends the Pane once the editor returns: the Pane ignores both while the editor runs and for a second after it returns.

#### Jobs and worker

- A run request for a job with a workflow step kind the worker does not know is answered with a failed run (reason `unsupported_step`) instead of expiring unanswered; while the Project's cron is paused, or when the job's workflow cannot be read for the moment, the request waits and is tried again.
- A run whose agent text is full of `<`, `>` or `&` no longer overflows kata's size limit when the worker reports it: the message sent to kata is cut by the size kata receives, and the run's own record and Issue comment keep the text.
  - A final report kata still refuses as too large (a 413, or a 400 that names the size) is sent again with a short summary and logged, so the run ends instead of staying open.

#### Daemons and Federation

- An action still being sent when you switch daemons is no longer applied on the new daemon. The refused write shows no failure on its card, and the notice after the switch names it instead.
  - This covers every change to an Issue, a Project, a job, a run, a workflow, a token or an agent's message, as well as marking a request handled, moving a Board card, creating a token, turning on search by meaning and restarting the kata daemon.
  - A token revoke no longer revokes the token with the same number on the other daemon.
- The notice after a daemon switch names the typed work the switch drops and the actions that were not sent.
  - Typed work is named only when you changed it: unsent drafts, a new Issue, a close message, a job, a workflow, a message, a field or date edit, a recurrence, a Project name. A card you had already sent is not counted.
  - Actions without a card are named too, such as the handoff of a stopped agent's Issue to a person, an undo, a reopen, pausing a job or archiving a workflow.
  - A refusal, or the failure of a write sent just before the switch, that arrives after it is named after the switch notice while that notice still shows, and otherwise in a notice of its own that keeps any failure notice already showing.
- A daemon switch waits for a federation leave, enrollment or spoke rename that is still out, even after you leave its preview with esc, and a spoke rename does not start while a switch is connecting.

## [0.23.0] - 2026-12-09

### Added

#### Issues and Pages

- The Workflow card's step Kind has an **Argv** choice beside Command and Prompt; its text is a JSON array of strings, the program and its arguments, and the Workflow Page shows it the same way.
- On kata v0.26 and newer, a run's detail on the Runs Page shows what triggered it, each step with its status, attempts, exit code and reason, the model, cost and cache tokens it used, and its log reference; a run without structured members shows its trigger derived from its occurrence, marked "(derived)".
- `Shift+X` on the Runs Page asks kata to mark the selected stale running run unknown (kata's reap), on kata v0.26 and newer; any machine can reap, and the run then shows unknown; a worker that still has the run's journal (still running it, or restarting with it) then sends its real result over the reap.
- A job's detail and a Workflow's card say who last edited them ("Updated 2 hours ago · Alex"; "edited by Alex" when it differs from the author), on kata v0.26 and newer.

#### Jobs and worker

- Workflows can have `argv` steps, which run a program with exactly the arguments given and no shell, in the job's checkout with a command's environment; they need `commands = true` in the Project's `worker.toml` block, like command steps.
- A job whose workflow has a step kind this worker does not know is set aside and reported to kata as `unsupported_step`.
- On kata v0.26 and newer, runs carry kata's structured summary: what triggered the run (a request, the schedule or a catch-up), each workflow step with its status, attempts and exit code, and the model and cost of an agent run.
- A run that kata's reap marked `unknown` while its worker was still working now ends with the worker's real result instead of being left to inspect (runs already in progress when the worker is upgraded still go to inspection), and `tern-kata worker doctor` points to `kata cron run reap` for a stale run it has no journal of.

#### Tern window

- Tern brings the kata Pane back after its session daemon restarts without handing its programs over (a reboot, a crash or `kill -9`): the Pane reports the command line it started with, `--as` and `--issue` included, and Tern runs it again, reopening on the Issue it started with (`--issue` or a bare ref) or else on the default Page.
  - Quitting the Pane yourself, with `Q` and the confirmation or at once when kata's `confirm_quit` is off, removes the restore; a stop signal, a closed terminal or a crash keeps it.
  - Tern runs the command line without your shell, so variables the shell set, such as `KATA_HOME` or `KATA_SERVER`, are not carried over.

### Changed

#### Requirements

- **Breaking:** tern-kata needs Tern 0.9.39 or newer; on an older Tern, tern-kata opens `kata tui` and says so. Update Tern to get the Pane.

#### Agents

- A restored agent comes back through the `tern-kata agent` wrapper: the agent no longer reports a restore of its own, because tern-kata keeps the terminal's resume token out of its environment, so Tern runs the wrapper's command line again instead of a bare `omp`.

#### Issues and Pages

- The Board's last column is **Closed**, as in kata's web Board, and a closed card names its close reason under the title.
- Close reasons use kata's words everywhere: "Won't do" (was "Won't fix") and "No change needed" (was "No change"); the Close card's Reason choices, the Issue detail and the history line follow.

#### Jobs and worker

- The Issue comment of a failed or not-started run names its reason in words ("The run failed: Timed out: timed out after 1m0s", "Not started: Invalid inputs: …"), not as a `reason:` line.
- Timeouts and needs-human holds use kata's shared reason codes: a run that timed out starts its summary with `reason: timeout`, a needs-human hold is `needs-human`, and runs and the worker widget show them as Timed out (a failed run) or Timeout not confirmed (a hold) and Needs a person. Holds saved by an earlier version are read as before.

## [0.22.0] - 2026-12-07

### Added

#### Issues and Pages

- `T` on the Runs Page narrows the list to one status (running, failed, skipped, succeeded, cancelled or unknown) and then back to every status.
  - A kata v0.25 daemon filters the read itself; older daemons keep the matching runs of the pages read.
  - A running run that kata marks stale shows a `stale` badge, and its detail says since when.
  - The heading adds the share of runs that succeeded in the last 30 days and how many failed in a row, on kata v0.25 and newer.
- The Jobs Page says when the Project's cron is paused in kata, with who paused it, since when and why, and Run now is refused meanwhile.
- The Job card has a **Preset** for a cron trigger (Hourly, Daily 09:00, Weekdays 09:00, Mondays 09:00, Fridays 17:00) that fills the Cron expression.
- On kata v0.25 and newer, the Job card has kata check the definition before it saves it: a definition kata refuses stays in the card with kata's error, and the saved Notice adds kata's notes and how many other job runs fall at the same times in the next 7 days (at least that many when kata cut its list short).

#### Jobs and worker

- The worker answers kata's run and cancel requests (`kata cron job request-run`, `kata cron run request-cancel`) while it holds the Project's lease: the run starts for the job as asked, and a cancel ends the run when this worker holds it. A job that is off, set aside or changed since the request is not run.
- Runs record the omp sessions they used, so kata's run list and agents reading it can find them; a run that also used an hc terminal or another agent says the list is incomplete.

#### Daemons and Federation

- A spoke's detail on the Federation Page shows the error responses its hub sent in the last failed sync, each with its code and message and the hub's hint.

### Changed

#### Agents

- The `kata` and `tern-kata` agent skills follow kata v0.25: notify `--no-replace` and `--if-from`, validating and previewing a job, job inputs, run and cancel requests, Project cron pause, auto-paused jobs turned back on in kata, and `skipped` runs.

#### Issues and Pages

- The Board shows kata's four columns, Open, In progress, Needs attention and Done, placed by kata's own rules.
  - An Issue is in Done when closed, else in Needs attention when it has a reason (a stuck or needs-human signal, a request for you, or the `needs-review` label), else in In progress when its owner's claim is live, else in Open.
  - `<` and `>` (and a drag, and the card menu's Move to rows) move a card as kata's web Board does: claiming, releasing, reopening and clearing attention signals, guarded by the Issue's revision. A move to Done opens the Close card, no move goes into Needs attention, and a card another client changed meanwhile stops the move with "changed since the Board showed it" (steps already applied stay, and the message says how far it got).
  - Done is paged by a kata v0.25 daemon: it shows the newest 30 closed Issues, says "30 of 192", and **Show 30 more** reads 30 more, up to the newest 1,000. Older daemons keep every closed Issue and the button shows more locally.
  - Cards sort by priority, then comments, then last update, and show all their labels.
  - The Detail's Lane fact is now a Column fact.
- The Attention Page lists kata's reasons, in kata's groups: Stuck, Needs a human, Requests and Needs review. Reply, confirm, refute and supersede notices no longer appear there, and **C** marks an Issue handled (clearing its signals) instead of clearing one request.

#### Jobs and worker

- On kata v0.25 and newer, the occurrences the worker drops (an overlap gate or catch-up) and the occurrences a job's condition skips are `skipped` Runs instead of `cancelled` ones; a condition that skips an every-minute job all day is one Run a day, updated as it skips again. Older daemons keep the `cancelled` reports and no Run for a condition skip. The Runs Page words the new reason Condition skipped.
- On kata v0.25 and newer, Run now (`Shift+R` on the Jobs Page) and Cancel (`Shift+A` on the Runs Page) go through kata's run and cancel requests, so they reach the worker from any machine, and `Shift+A` cancels a running run of another machine; older daemons keep asking this machine's worker, and so do Run now of a notify job and any daemon whose version is not known yet.
- On kata v0.25 and newer, a job the worker pauses after `pause_after_failures` failed runs in a row is turned off in kata, so every Pane and worker sees it; turning it back on there, with `tern-kata worker resume` or with `kata cron job resume` starts its failure count again. The occurrences missed while it was off are not caught up. Older daemons keep the pause in the worker's own state.

### Removed

#### Issues and Pages

- **Breaking:** Lanes are gone: the Lane list, the Lanes card (`Shift+B`), `lanes.toml` and a Project's shared `tern.lanes`, custom card order, Lane colours and the undo of a Board move. The Board uses kata's columns instead; an existing `lanes.toml` or `tern.lanes` is left where it is and is no longer read.
- The Config Page no longer lists `lanes.toml`.

## [0.21.0] - 2026-12-07

### Added

#### Agents

- An agent started in a checkout pinned to another daemon reaches a local catalog daemon with no home of its own by its socket when kata v0.25 `daemon locate` reports one, instead of being refused.

#### Issues and Pages

- Unix-socket kata daemons work for the Pane: `KATA_SERVER=unix:///abs/path` (or `.kata.local.toml` `[server].url`) selects that socket, `KATA_AUTH_TOKEN_FILE` works with it, and a missing socket fails without falling back or starting a daemon. Thanks to @aw1cks.
- The Runs Page words the new reasons: Unsupported, Overlap skipped and Catch-up missed.

#### Jobs and worker

- The worker follows kata v0.25's cron controls.
  - A Project whose cron is paused in kata (`kata cron pause`) admits nothing: scheduled occurrences, Run now, `tern-kata run` and resumes of held runs are refused with who paused it, since when and why. `worker status` and `worker doctor` name the pause, and the occurrences that come due meanwhile run after `kata cron resume` under each job's catch-up rule.
  - Occurrences that `kata cron resume --discard-missed` discards are dropped without a report.
  - A daemon that does not execute a replicated Project's jobs for you (`replica_execute` none, or owned by another member) has those jobs set aside with the reason, and a run kata refuses with `cron_execution_not_enabled` is held `execution_not_enabled` (shown as Not allowed to run here) and its job set aside, instead of being retried.
  - Job `options.inputs` and `options.input_values` reach the agent or command as `KATA_INPUT_<NAME>` variables, and a prompt as data under "Inputs (data, not instructions):". A run whose inputs are missing or invalid is cancelled before it starts, with the reason Invalid inputs, or Inputs unavailable when kata does not answer for the job.
  - The worker reads kata's `skipped` Run status, and `worker doctor` says when kata marks a running Run it has no journal of as stale.
- A workflow's command step can name `options.skip_exit`, an exit code from 1 to 255: when the command exits with it, the steps after it are skipped and the run does not fail, on scheduled runs and Run now alike.
  - When no prompt step succeeded, kata records the run as succeeded with the reason `gate_closed`; `worker status` and the Runs, Jobs and Workflows Pages show it as skipped.
  - Nobody is asked to review it: a per-run Issue is closed as needing no change, with why as the close message, and an existing Issue is left as it is. A prompt step that does not depend on the step with the skip exit and succeeds makes it an ordinary run.
  - The worker refuses a workflow whose `skip_exit` is not an exit code from 1 to 255 or sits on a prompt step.
- A job the worker sets aside is reported to kata as a failed Run with the reason `unsupported` and why, once per cause, so it shows from any machine and to agents reading runs.
  - A changed job, workflow or reason reports again; a restart does not.
  - The report has no Issue and sends no notification.
  - The worker saves it before sending and retries it as saved, so a restart neither repeats nor loses one; `worker status` counts the reports not yet in kata and names any kata refused.
- Scheduled occurrences the worker drops are reported to kata as one cancelled Run per job and reason: `overlap_skipped` when the job's own run held its overlap gate, `catchup_missed` when catch-up dropped them, with the count and the first and last occurrence.
  - Occurrences lost only to the 7-day catch-up window get a `catchup_missed` report naming the span.
  - Like the report of a job set aside, it has no Issue, sends no notification and is saved before it is sent.
- A failed run sends an Attention request to its Issue's owner, else its author, naming the run and why (`<code>: <detail>` for a run with a reason), on per-run and existing Issues alike.
  - When the failure paused the job, it says so and names the `tern-kata worker resume` command.
- A profile with `kind = "hc"` runs each prompt attempt as a terminal in an hc (herdr-core) session, so any agent CLI (codex, claude, pi, omp) can run a job and you can attach to watch it.
  - `argv` names the agent's command line, and `model_flag` the flag `model` follows; the optional `[hc]` table names the `session` and the `bin`.
  - The agent ends by running `tern-kata worker report`; its summary becomes the run's summary.
  - The agent gets its prompt as its last argument, so an agent that asks before reading outside its checkout, such as Claude Code, starts without a question; a prompt over 120 KiB is held with the reason `invalid_prompt`, and a job whose task alone is over it is set aside.
  - `worker status` names each running or held hc run's terminal with the command to attach to it, using `[hc] bin`; `worker doctor` checks that hc answers, and warns when the hc server is only seconds old, which suggests `[hc] session` names the wrong session.
  - The terminal outlives the worker: `worker stop --now`, a crash or a restart leaves it running and the next worker watches it again.
  - An agent that shows no work within 2 minutes is stopped and its attempt recorded failed with the reason `agent_not_started`; a timeout interrupts the terminal and kills it after 10 seconds.
  - New hold reasons cover what only a terminal can do: `needs_human`, `no_result`, `no_activity`, `agent_error`, `agent_lost`, `occupant_changed`, `launch_ambiguous` and `timeout`; the Runs Page and the worker widget show them in words, such as Needs a person and Timeout not confirmed.
  - Secrets reach the agent through a private file, never its command line. Command steps still run through `sh -c`, and hc profiles are refused on Windows.
- A prompt job can wake an agent that is already running instead of starting one: `options.persistent_agent` names it, and the run's prompt goes to that agent, which reports with `tern-kata worker report`.
  - With an hc profile the agent is the terminal you label `tern-kata.agent=<name>` (`hc label <terminal> tern-kata.agent=<name>`); with an omp profile it is the agent a Pane started on the job's Issue whose `agent.toml` name matches, reached through its Agent address.
  - The job needs a prompt, `overlap` `forbid`, a `catchup` other than `all`, no secrets and an existing Issue; otherwise the worker sets it aside and says why.
  - The worker waits while the agent is busy or another job is waking it, sends once, and never stops the agent. A run that could not deliver before its timeout fails with the reason `not_delivered`; a send that may have arrived is held `wake_uncertain` and can only be abandoned. The Runs Page and the worker widget show them as Not delivered and Wake not confirmed.
  - `worker status` names the woken agent, and warns when the run's actor is neither an omp agent's own actor nor one of its `message_from`, so the agent may ignore the wake.

#### Command line

- `tern-kata worker service install|uninstall|status` runs the worker as a systemd user unit on Linux or a launchd agent on macOS, restarted when it fails, for a machine where Tern does not supervise it.
  - `install` warns while Tern's supervision is also on; create `worker.manual` to leave the worker to the service.
  - Running `install` again restarts a running worker on Linux, so a changed unit takes effect.

### Changed

#### Agents

- The `kata` agent skill is a third of its size and the `tern-kata` skill half: they keep the everyday commands, the traps `--help` doesn't warn about and the safety rules, and point to `--help` for the rest.
  - The `kata` skill moves scheduling and cron jobs, jobs for the worker (with what a run the worker started must do), and coordinating subagents into files beside it, which an agent reads when its work gets there.
  - The kata-plugin rules a lead needs for delegating and for a ready queue are written in the `kata` skill instead of linked to kata-plugin's pages on GitHub.

#### Issues and Pages

- On kata v0.25 and newer, a delete's reason is recorded by kata on the delete itself instead of as a `Deleted: <reason>` comment; older daemons keep the comment.
- The Restore card shows who deleted the Issue, when and why, from kata v0.24 on (the reason from the `Deleted: <reason>` comment before v0.25).
- On kata v0.25 and newer, a message to an agent is sent so that kata itself keeps a request the agent has not cleared yet, and the Pane reports it as held; kata's own refusal of the message falls back to the guarded write. Older daemons keep the guarded write.

### Fixed

#### Issues and Pages

- On kata v0.25, undoing an earlier change on the Issue at the other end of a link the Pane made no longer refuses when nobody else changed that Issue in between.

#### Jobs and worker

- The worker's Attention request for a run that needs review or is held no longer replaces a request already waiting for the Issue's owner (or author); the run's comment on the Issue still records it.

## [0.20.0] - 2026-12-02

### Added

#### Command line

- `tern-kata serve` runs the Pane for [kata-herdr](https://github.com/Dangerboi/kata-herdr), which draws it natively in Herdr.
  - kata-herdr starts serve itself, so serve stays out of `tern-kata --help`.
  - Each kata-herdr Pane has its own folder, and can open on an Issue, on the Board or on the Inbox. A Board start in a folder with no Project says the Board needs one.

### Fixed

#### Issues and Pages

- On a narrow Issues Page or Lane view, an owner's claim with its expiry no longer squeezes every title: the Owner column narrows to leave titles their room, showing the owner's name without the expiry, and never cuts a name the list showed whole.

## [0.19.0] - 2026-12-01

### Added

#### Attachments

- The Config Page's Docbank row says whether Docbank answers and accepts kata's key, refuses it, answers as something other than Docbank, or is not reachable, on a kata v0.24.0 or newer default local daemon.
  - The row adds nothing when `KATA_SERVER` is set, a `.kata.local.toml` pin applies (including one tern-kata cannot read), or `active_daemon` names a remote or a local profile.

#### Issues and Pages

- A click on the dimmed area outside the Popup card on top does what `Esc` does there, on Tern 0.9.38 or newer, except that it never drops what you typed or chose.
  - A card with nothing typed or chosen since it opened closes, and so do a Token card that made its token and a Worker card that wrote `worker.toml`.
  - A card asking a question gets the answer `Esc` gives, such as keep the token or leave the worker running.
  - The Create card, the Draft editor and the Workflow card ask to discard their text; any other card holding input stays open, question or not.
  - An open select menu or calendar closes alone, and in the Menu the click goes back a level as `Esc` does.

### Changed

#### Agents

- omp agents that the Pane and the worker start attach their session when they run `kata close`, or close without a warning when they have none, through kata's `auto` close-transcript mode on a kata CLI v0.24.0 or newer.
  - An older kata CLI keeps the previous behaviour. Agents other than omp get no close-transcript setting from tern-kata, and drop one that tern-kata set for an omp agent whose shell started them.
  - Your own `KATA_CLOSE_TRANSCRIPT_ENABLED`, or an `enabled` key in kata's `[close.transcript]` or one of its Project entries, still wins; only a kata CLI known to be older than v0.24.0 ignores Project entries.

### Fixed

#### Issues and Pages

- Issue refs, times, versions and other mono text are in the mono face again on Tern 0.9.38 and newer, which had started drawing them in the sans face.

#### Daemons and Federation

- A kata daemon or kata CLI built from source (`v0.24.0-3-gabc`, `v0.24.0-dirty`) or a pre-release counts as its release, in the Pane, the worker and `tern-kata update` alike: it passes the minimum kata version, gets every feature of that release and no longer reads as older in the version notices.

## [0.18.1] - 2026-11-30

### Changed

#### Requirements

- **Breaking:** an Issue worktree in an ovnfs checkout needs ovnfs v0.11.0 or newer, the first with `ovnfs land --skip-dirty`. With an older ovnfs every start that would make or use one is refused with that reason.
  - Update ovnfs; an Issue that already has an ovnfs checkout needs the update.
  - For other Issues, `isolation = "worktree"` in `agent.toml` gives git worktrees instead.

### Fixed

#### Agents

- An Issue worktree start that fails part way removes everything it made: a failed branch record no longer leaves the new branch behind, and a binding copy a git hook made no longer keeps the worktree.
- A worktree whose branch has no recorded base counts as not merged, instead of being compared with whatever the Issue's checkout has checked out.
- A detached git worktree no longer reads as merged, or is removed, while it holds commits that only its HEAD or its HEAD reflog keep and whose change neither the base nor the Issue's branch has.
  - A series of such commits counts until the paths its whole change touched read exactly the same in the base or the branch, so a rebased or squashed series that was merged is removable.
  - Work a series added and then undid still counts, unless the series' whole change touches the same paths.
  - A merge commit made on the detached HEAD always counts.
  - When neither the base nor the branch holds that content any more, the worktree stays; remove it by hand.
- Removing an Issue worktree, discarding a failed start and reading a worktree's changes get the same 10-minute limit as making one, so a large repository is not cut off half way.
- An Issue moved to a Project on another repository keeps its git worktree: the card shows it, `Shift+W` removes it, and a later start, `Shift` starts included, uses it instead of making a second one.
  - A worktree made by 0.18.0 is found this way only after a 0.18.1 start has used it, since its marker does not name the Issue.
- A Pane without `ovnfs` on its `PATH` shows the Issue's ovnfs checkout and refuses every start and `Shift+W` on that Issue, instead of making a git worktree beside it.
  - It finds the checkout in ovnfs's mount: `OVNFS_MOUNT`, else the `mount:` line of `~/.o2/ovnfs.yml`, else `~/checkouts` (on Windows only the first two).
  - Its cleanup leaves such a checkout to a Pane that has ovnfs.
- A new ovnfs Issue checkout gets the kata binding when it is untracked and not ignored.
  - The agent lands with `ovnfs land --skip-dirty` and then checks that only the binding copy and other agents' changes stay behind.
- A binding copy, or a file the folder ignores only locally, is not uncommitted work in an ovnfs checkout, so cleanup, `Shift+W` and Undo go ahead.
- An ovnfs checkout reads as merged and is removed once its commits are in the folder's branch, also after you commit in the folder.
- The card and `Shift+W` keep the Issue's ovnfs checkout while the folder is on a detached HEAD or in a rebase.
- A checkout that a failed or interrupted `ovnfs new` left behind, untouched since ovnfs made it, is taken over by the next start instead of blocking it with "name taken".
- Renaming a Project finds the Issue's ovnfs checkout again by the marker a start writes in it, instead of making a second one; a checkout made by 0.18.0 is found this way once a 0.18.1 start has used it.
- Two branches longer than 64 characters no longer share an ovnfs checkout name: a cut name ends in a short hash of the branch, and a checkout 0.18.0 made under the old cut name is still found.
- The card, `Shift+W` and cleanup never name or remove an ovnfs checkout beside the Issue's own checkout.
- A removal touches only the worktree the card showed.
- Removing an ovnfs checkout reads its changes again right before `ovnfs rm`, so edits written while it checked keep the checkout.
- A start waits for another start or removal on the same Issue worktree as long as that one may take, up to about an hour, instead of giving up after five minutes; quitting the Pane ends the wait.
- A refused or failed start, and the cleanup after an agent, no longer leave a lock file behind that later plain starts wait on.
- A worktree whose cleanup was skipped because its lock was busy, whose removal failed, or whose check could not reach Tern is cleaned up by a later refresh of any Pane on the host, also after a restart.
  - A removal that keeps failing is tried again after a wait that doubles up to an hour, and left for `Shift+W` only after it has also failed five times at that hourly wait and 24 hours have passed.
- A hold on a worktree ends when you remove the worktree by hand or it is made again at the same path, instead of after 24 hours, and stays while the ovnfs mount around it is down.
  - A hold written by 0.18.0, or one on an ovnfs checkout after ovnfs remounted, still lasts its 24 hours.
- A Team child whose worktree takes more than two minutes to make keeps its claim, so no second 0.18.1 Pane starts it; a Pane older than 0.18.1 driving the same Team still frees it after two minutes.
- A Team's worktree mode survives an older tern-kata Pane rewriting `teams.json`.
- The Coordinator of a shared-checkout Team is told that a child whose Issue already has a worktree works there.
- A worktree agent's prompt keeps a path or branch with a backtick inside its code span, so the quoted commands run as written.
- A worktree agent whose worktree has no branch to merge into is told to commit and hand off, instead of being told to rebase onto and merge into an empty branch name.
- On a kata v0.24 daemon, a worktree agent's prompt no longer mentions an open PR's URL or `needs-review`, which its merge flow never uses.
- `y` on the `Shift+W` question says the Issue is not loaded instead of closing silently.
- A `w` on a closed Issue whose worktree read answers busy reads again, so the card does not stay busy.

#### Issues and Pages

- A custom-ordered Lane's header menu hides Tern's Copy only on Tern 0.9.38 and later; older Terns, which do not read `hidden`, are not sent the item and keep their own Copy row.

#### Jobs and worker

- An adapter cron job whose `CRON_TZ=` or `TZ=` prefix names another zone than its time zone runs and reads in the prefix's zone, as kata runs it, instead of being set aside as invalid.
  - The Job card's preview tells you to put that zone in the Time zone field instead.
- A cron job whose expression kata refuses reads "Not a valid schedule" in the inspector's Schedule row.
- A Local cron job whose expression kata refuses is no longer labelled as running in the daemon's time zone.
- A job in the daemon's time zone no longer counts missed runs in the Pane's zone.
  - Its Missed row reads unknown whenever a run could have fallen after its progress in any time zone.
  - The Backfill card asks about it with the count unknown, and **Only the latest** applies to it.
- Searching `Local` finds a Local cron job.
- A cron job whose trigger the worker could not schedule starts at the moment it can be scheduled again, without catching up the days it could not run.

#### Daemons and Federation

- The Pane notices a daemon replaced by another kata release when the event stream subscribes again, and stops sending it requests only newer kata understands; the top bar's version follows.
- After the search-by-meaning restart, the Pane waits for the daemon to come back with a new start time before reconnecting, so it no longer keeps the old daemon's version.
- Saving a daemon entry that keeps its token is refused when another writer changed the entry's token since the card opened, and the Daemons Page then reads the list again.
- Saving a daemon entry whose token keys are quoted (`"token_file" = …`) replaces them as it does bare keys.

## [0.18.0] - 2026-11-29

### Added

#### Agents

- `Shift+S`, `Shift+T` and `Shift+G` on the Agent card start an agent in the Issue worktree, a working tree on a branch of its own that belongs to the Issue on this host: a git linked worktree or, with `ovnfs` on the Pane's `PATH`, an ovnfs checkout.
  - The first start makes it: the branch is `<teammate>/<short id>-<title slug>`, it starts at the commit the Issue's checkout has checked out and tracks that checkout's branch.
  - A branch that exists already keeps its commits and gets that upstream when it has none.
  - The Issue records the branch as `work.branch`; a later start, `S`, `T` and `G` included, starts in the worktree found by its folder or by the marker a `Shift` start writes in its git folder, or by the name a start would give it when the write failed.
  - The Notice says "in worktree <branch>" when a later start uses it; with no worktree, the plain keys start in the shared checkout as before.
  - A start that fails after making the worktree removes it, but never one another agent of this host works in.
  - When the Issue's `work.branch` names a branch this host lacks, the start makes it fresh here; the Notice says it also exists on another host only when an Agent record shows it.
  - The agent's prompt says where it works and never to switch branches or stash, reset or clean the checkout.
  - The agent's row on the card ends with the branch.
- A git Issue worktree sits in `<repository>-worktrees` beside the repository, or under `worktree_dir` in `agent.toml` (an absolute path), and gets a copy of the kata binding files.
  - A top-level `worktree_dir` holds a folder per repository, named for it and a short hash of its path, so Projects that share it never collide, nor do two repositories with one folder name.
  - A Project's own `worktree_dir` holds the worktrees directly.
  - A `Shift` start that makes or reuses a worktree writes the marker in its own git folder, so the worktree is still found, shown and removable after `worktree_dir` changes or the Issue moves to a Project with another one.
  - The marker goes with the worktree, so a worktree you make later at that folder is not taken on its account, nor is a branch copied with `git branch -c`.
  - A worktree in the folder a start makes for the branch is the Issue's, whoever made it; a linked worktree of yours anywhere else is never used or removed, and a `Shift` start beside it stops with git's error.
  - A worktree whose folder you deleted does not stand in the way of a new one.
  - Git runs with your own git configuration, so what your global ignore file ignores is not an uncommitted change.
  - The cleanup after an agent works in a bare-repository layout (a `.bare` folder with a `.git` file pointing to it), also with git's `safe.bareRepository=explicit`.
  - The worktree's branch is compared with the branch of the checkout it was made from.
  - A branch is deleted with its worktree only when it has all its commits in the checkout branch it was made from, also after `git push -u` points it at its own remote branch.
  - Only binding copies are ignored and removed with the worktree: those the Pane made and those a git hook of yours made with the same bytes, while unchanged.
  - Any other file stops a removal, including a file of other content at a binding path, and a submodule.
- With `ovnfs` on the Pane's `PATH` the Issue worktree is an ovnfs checkout, so ignored files (the kata binding, `.env`, dependencies, build output) are already there.
  - `isolation = "worktree"` in `agent.toml` (top level or per Project; `auto` is the default) forces git worktrees.
  - Any other value is refused, naming the key, by a start and by the Config Page's editor.
  - Once ovnfs is chosen its failure refuses the start with ovnfs's reason and never falls back to git.
  - A second start of the same Issue waits for the first one's checkout, however long its `ovnfs new` takes.
  - A plain start on an Issue that has had a worktree on this host also waits for the first start's checkout; one on an Issue that never had a worktree never waits.
  - A checkout name that another Issue's or folder's checkout holds refuses that Issue's start alone.
  - ovnfs not answering refuses the checkout, and a Team start pauses.
  - When the Issue's checkout is itself an ovnfs checkout, the start's Notice and the prompt say the merge lands in that ovnfs checkout and that `ovnfs land <name>` brings it to its folder.
  - An ovnfs checkout is found by its name, not by folder or mark.
  - An ovnfs checkout counts every untracked file as work, so one the agent made (a key, `.env.local`, credentials) is never removed with the checkout.
- An agent in an Issue worktree finishes by merging its own branch, and never pushes.
  - With git: it commits its own changes, rebases onto the checkout branch the worktree was made from, reruns the project's checks, fast-forwards the checkout that has that branch checked out and closes the Issue with the merged commit.
  - With ovnfs: it fetches and rebases onto the folder's branch, runs `ovnfs land` and closes the Issue with the landed commit.
  - Where another agent's uncommitted changes block the rebase or the land, it waits or hands the Issue off through the usual handoff, naming the branch.
- The Agent card shows the Issue worktree on this host as its own line (branch, backend, commits ahead, a rebase in progress, uncommitted changes) and `Shift+W` removes it after a y/n question.
  - The selected agent's facts gain a Worktree row with the backend and path.
  - The question words what removal does for the worktree's backend, and says removal is refused during a rebase and during a detached HEAD with commits the base lacks.
  - A removal never forces a tree with changes: one with changes that are not binding copies stays.
  - Every untracked file counts as a change, whatever your `status.showUntrackedFiles` says.
  - The branch goes with `git branch -D` only after the Pane checks it is merged into the recorded base, so an unmerged branch is kept.
  - A removal is refused while an agent of this host runs in the worktree.
  - `Shift+W` refuses, saying Tern did not answer, while Tern cannot list its blocks.
  - A removal, `Shift+W` and the cleanup alike, acts only on the Issue's worktree, the one in the folder a start makes for its branch or one carrying the marker.
    - They never touch your primary checkout or the folder you started in.
    - They never touch a linked worktree of yours anywhere else, also one you switched to the Issue's branch.
  - `W` on a closed Issue, and the Agents row of its menu, open the card when the Issue still has a worktree on this host, with the start and team keys off, so a leftover can be removed and a running agent still messaged.
  - The card reads the worktree again whenever an agent of its Issue goes.
  - While another start or removal is using the worktree the card keeps the last line with a `busy` note and reads again once the worktree is free, so the line reaches its final state.
  - While the worktree is busy, `Shift+W`, its `y` and `W` on a closed Issue say so and ask for a fresh read.
- The Issue worktree is removed with its branch when the last agent of this host in it goes and the tree is clean and its branch merged into the branch it was made from, by the same commands as `Shift+W`.
  - A worktree with uncommitted changes, an unmerged branch, a rebase in progress or a detached HEAD, or one the backend refuses to remove, stays as a leftover on the card; `work.branch` stays on the Issue.
  - A start whose agent may still run (Tern did not answer after the launch was asked, or did not name the block) keeps the agent's files and the worktree.
  - That worktree stays refused for removal for a day; a start that failed before it asked Tern to launch anything holds nothing.
- A Team can run in worktree mode, on by default in the start dialog beside the limit and switched with `W`.
  - Each child starts in its own Issue's worktree and merges its own branch, while the Coordinator stays in the checkout.
  - The mode is recorded in `teams.json`, so every Pane driving the Team starts children the same way; a Team recorded before it keeps the shared checkout.
  - A Team start in worktree mode is refused with the reason before the Coordinator starts when the checkout cannot host worktrees or ovnfs does not answer.
  - A refusal that belongs to the checkout pauses the Team with the reason in a Notice.
  - One that belongs to a single child (its branch name, a folder in its way) fails that child alone and the Team goes on.
  - The prompts say each child works and merges on its own branch, and the Coordinator still gives each child its own area.
- An agent's Agent record carries its branch, so the Agent card's row for an agent on another host reads `on <host> · <time> · <branch>`; older records and older Panes still read.

#### Issues and Pages

- The close of a parent's last open child raises a toast, "<ref> <title> has no open children left.", with an Open button for the parent, which can be in another Project.
  - It needs kata v0.24.
  - Older daemons raise nothing.
- `O` in the nested Issue list cycles the order of a parent's children through priority, topological and temporal, kata's own cycle, and says which it is ("Graph order is priority.").
  - Priority order lists P0 first and Issues without a priority last.
  - Ties keep the list's order, most recently updated first.
  - `O` does nothing where the nested list is not shown, flat or ranked by a search by meaning.
- The Dates card shows a date with a zone as `2026-12-10 Thu 09:00 America/New_York` and takes it typed that way or as `2026-12-10T09:00[America/New_York]`.
  - It refuses `Local` and a `Z` value with a zone, naming the field.
  - Saving a zoned date unchanged writes nothing.
  - The card also reads back the form it shows, with the weekday optional and in any case (`2026-10-24 Sat 09:00`, `2026-10-24 09:00`).
  - A weekday that is not the date's is refused, saying so.
  - Every kata daemon sharing the data must run v0.24 or newer before a zoned date is written.
  - On an older daemon the Dates and Create cards refuse a zoned value, naming the field.

#### Jobs and worker

- The Job card refuses a cron expression kata v0.24 refuses.
  - That is one that never fires, such as `0 0 30 2 *`, or the descriptors `@manual`, `@triggered` and `@none`, also behind a `CRON_TZ=` or `TZ=` prefix.
  - It says why, with kata's hints for `@reboot`, `L`, `W`, `#`, `H` and six- or seven-field expressions.
  - A Time zone field that is not an IANA name, or is `Local`, now gets `unknown time zone "…"` for any expression, including an empty one, a prefixed one and `@every`.
  - A prefix zone that does not exist, or is `Local`, shows the same `unknown time zone "…"`, with no advice on the fields.
  - An expression that never fires or has a hint for its syntax shows that reason alone. Only a parse failure without a hint gets the card's advice on the fields.
  - An expression that passes is still refused: when the prefix names another zone than the Time zone field, the card says "its cron expression names zone X but the trigger's timezone is Y".
  - When the prefix and the field agree, it says to put the zone in the Time zone field, not in a prefix.
  - The preview shows the same refusals.
  - The worker sets aside an existing job with such an expression and shows that reason.
    - Fix such a job with `kata cron job edit`.

#### Daemons and Federation

- The Federation Page shows why a spoke backs off from a hub that refuses it: its card warns "Backing off from hub" and its detail has a **Sync retry** row.
  - The row gives the reason, the hub's status, the attempts so far and the next attempt, as `kata federation status` words it.
  - A daemon older than v0.24 sends no back-off, so nothing shows.
- A daemon entry on the **Daemons Page** that keeps its token in a file (`token_file`, kata v0.24) connects with that file's token, and so do federation and agent routes.
  - A missing or unreadable file fails the connection naming it.
  - The token never falls back to `token_env` or to the Pane's `KATA_AUTH_TOKEN`.
  - An entry with `token`, `token_file` and `token_env` together works as in kata, in that order.
  - The **Edit daemon** card keeps the entry's `token_file` line and shows its token kind as File.
- Search by meaning restarts the kata daemon through kata v0.24's restart route once its setup is done, on a daemon the Pane's account may administer, also one on another machine or under a service manager.
  - The card shows kata's own reason when it refuses, or when the restart fails after kata accepted it, and offers the restart again.
  - The row offers no second restart until the status read after the first one answers.
  - That first answer ends "Restarting" even when it is an error, so a daemon that does not come back shows the Pane's own read error.
  - Only a restart this Pane asked for reports its failure, from kata's acceptance until the reads that follow it end.
  - Another client's failed restart shows on the row with its reason.
  - Older daemons keep `kata daemon restart` on this machine.

#### Command line

- `tern-kata agents` and `tern-kata team` have a `BRANCH` column, `-` for an agent in the shared checkout.

### Changed

#### Requirements

- tern-kata builds against kata v0.24.0 and Go 1.27.4.
  - Go 1.27.4 carries the `net/http` fix GO-2026-6859.
  - Daemons from kata v0.21.0 stay supported.

#### Agents

- The `kata` agent skill tells an agent how to work a Project's ready queue.
  - It builds the queue from `kata ready --unowned` plus `kata ready --owner <actor>`.
  - It resumes an Issue whose agent went quiet ("claim expired without hand-off").
  - It leaves every other `needs-human` or `stuck` hand-off to its person.
- The `kata` agent skill has a session running kata-plugin delegate through its todo plan instead of creating child Issues that its subagents claim.
  - Every other session delegates as before.
- The `kata` agent skill follows kata v0.24.
  - `kata edit --body-file`, moving several Issues at once and typed `kata cron job create` flags.
  - Dates with a zone, `needs-review` leaving an Issue when it closes, and an expired claim flagging its Issue `needs-human`.
- The `tern-kata` agent skill covers `tern-kata update`, `worker upgrade` and lifting a paused job with `worker resume <job>`.
- The `tern-kata` agent skill points to `kata schedule --repeat` when the `tern-kata` binary is missing, instead of saying kata cannot make an Issue recur.
- An agent's prompt follows kata v0.24's agent guide.
  - It says to comment only findings a later reader needs and to keep status in `work.attention_msg`.
  - It says to leave an Issue with an open PR open and labelled `needs-review`, and to renew the 24-hour claim when work runs long.
  - A coordinator's prompt says that a child flagged "claim expired without hand-off" went quiet rather than asked for help.
  - The worker's run contract has the same comment rule.
  - Older daemons keep the earlier wording.

#### Issues and Pages

- The Lanes card refuses `p0` to `p4` and `priority:` names as Lanes, since kata v0.24 will not add those labels to an Issue.
  - A saved Lane list that already holds one keeps loading.
- A Lane move, its undo and an agent's hand-off change the Issue's labels in one request that applies fully or not at all, so a refused change leaves the labels as they were.
  - The undo of a move reverts only the labels that move changed, not a label another actor changed meanwhile.
  - A move that found part of its change already made (the target Lane already on, or the old Lane already off) cannot be undone: the undo reports "issue changed since the Lane move" instead of leaving two Lanes.
  - Older daemons change labels one by one, and a move there that found part of its change already made cannot be undone either.
- Author, owner, claim and sender names show without the trailing member or token suffix a federated kata server adds.
  - This holds in the Activity lines, the Daemons Page's account and the Federation Page too.
  - Filters by owner, "mine" and every write keep the stored name.
- Saving a body, or undoing a body edit, is refused when the body changed after it was read: the conflict card opens (or the undo reports the change) and nothing is overwritten.
  - The refusal comes from kata itself and needs kata v0.24.
  - Kata v0.21 to v0.23 do no check of their own, so the Pane checks the body just before the write.
    - A body edit landing between that check and the write can still be overwritten.
  - A change to the title alone no longer counts as a conflict: the save or undo is tried again, up to three times while only the title moves.
  - A title that keeps changing through every try ends the save with the Draft kept, or the undo with a failure, saying the Issue kept changing.
  - Neither is called a body conflict.
  - On older daemons the undo restores the body as it was just before the save.
- A custom-ordered Lane's header menu shows only Reset order on Tern 0.9.38 and later, without Tern's Copy row.
  - Older Terns still show Copy.

#### Jobs and worker

- The **Runs Page** takes each Run's job, workflow and Issue short id from the Run, so a Run of a deleted job keeps its name.
  - It reads only the Issues on the page for their titles, a few at a time, and reads a title again after five minutes.
  - An Issue that cannot be read keeps the last title read, however old.
  - Older daemons keep listing every job, workflow and Issue.

### Fixed

#### Jobs and worker

- A cron job kept in the daemon's own time zone (`Local`) no longer shows next run times in the Pane machine's zone.
  - The Jobs Page and its inspector say it runs in the daemon's time zone, and its schedule reads that way.
  - The Runs Page lists such a job among the Project's next runs, below the Now line, as a row without a time.

#### Daemons and Federation

- An event too large to read no longer drops the event stream or loops the reconnect.
  - The Pane reads its Issues again and carries on.
  - The worker reads its jobs and workflows again, checks its Issue-date triggers again and carries on from that event.

## [0.17.0] - 2026-11-26

### Added

#### Issues and Pages

- On Tern 0.9.32 and later Board cards can be dragged onto another Lane to move their Issue there, as `<` and `>` do.
  - On older Terns cards do not drag; `<`, `>` and the card menu still move them.
  - On a touch screen, touch and hold a card, then drag; the Lane under the pointer lights up.
  - The dragged card floats over the other Lanes. While it is dragged, the Lane it came from shows from its top, and stays there after the drop if you had scrolled it down.
  - The selected card shows a `…` button that opens its menu, since a long-press now picks the card up. The menu floats over the Lanes; a press outside it, a second press on `…` or any key closes it.
  - `Esc` does not cancel a drag.
- The Lane view (narrow Panes and phones) lists every Lane as a chip with its card count in its header; a tap on another Lane's chip shows that Lane (a Lane with no cards has a muted chip).
- On Tern 0.9.32 and later dragging a Board card up or down inside its Lane gives that Lane a custom order, and the cards stay where you put them.
  - The Lane's header on the Board and the Lane view's (narrow Panes and phones) both say `custom order`, and both header menus (right-click, hold menu on a touch screen) have Reset order, which returns the Lane to the list's order.
  - Cards the order does not name (new to the Lane) show first, in the list's order.
  - A card that leaves a Lane with a custom order (moved, closed) loses its place there once a Pane showing that Project sees it gone, also later when a Pane opens; only a card that leaves and comes back while no Pane shows the Project, or one the filters hide, keeps its old place.
  - No lane can have a custom order too; only Done keeps its fixed order (newest closed first).
  - The Lane view shows the same order.
  - A card dragged from another Lane lands above or below the card you drop it on, or last on the Lane's empty space; a Lane without a custom order only moves the Issue.
  - The order is stored with the Lane list: in the Project (`tern.lane_order`) when the Project shares its Lane list, else in `lanes.toml`.
  - Once a Lane has a custom order, a drag keeps the places of the cards a filter hides.
  - The first custom order saved while filters hide some of the Lane's cards names only the shown ones, so after the filters are cleared the hidden cards show first, as cards new to the Lane do.
  - A failed save raises a Notice and the Lane shows the order as stored.
  - Every custom-order change is refused with a Notice while the daemon is disconnected, or while `lanes.toml` cannot be read for a Project that does not share its Lane list: a drag within a Lane, Reset order, and placing a card dropped from another Lane (the Move itself still happens).
  - They are also refused until the Pane has read the Project's Lane list once (after it starts or switches Project).
  - They are also refused when the Project could not be read, or for a Project that shares its Lane list and is archived.
  - A Lanes card left open while another Pane saves a custom order still saves its Lane list, without a conflict.

## [0.16.0] - 2026-11-20

### Added

#### Install and update

- The Pane's top bar shows a muted facts line (`local · kata v0.23.0 · tern-kata v0.16.0`), and a warning chip says when a restart or an update is owed on the session host.
  - "↑ kata v0.24.0" (or "↑ 2 updates") follows the title at every Pane width while a notice holds; the Menu lists each notice under Updates, and there is no toast.
  - After `tern-kata update`, or a new build copied over the binary, a running Pane says within a minute that the new version is available and the Pane must be reopened to use it.
  - A local kata daemon older than the kata on PATH gets a Menu entry that restarts the daemon after asking.
  - A newer kata release is named after a check made once an hour per machine (`kata update --check`); `TERN_KATA_NO_UPDATE_CHECK` turns that check off.
- The first Pane of a new tern-kata version opens its release notes in a split beside it, once per machine.
  - After a jump over several versions it shows each one, newest first, with every **Breaking** change listed at the top.

#### Issues and Pages

- A fifth default Lane, `waiting`, after `ready-for-human`: Issues parked on something outside the Project (an upstream answer or release) get their own column instead of No lane. Projects with their own Lane list are unchanged.
- Set priority and the Create card's Priority are one segmented row (None, P0 to P4) that shows every choice at once, replacing a select whose menu the card body clipped after its first options.
  - The Filter and View cards' Relationship is a segmented row for the same reason, and the Close reason stays tabs down to a 56-column Pane.
  - Set priority opens on the Issue's current priority; `!` then a digit or `-` still sets or clears it at once.
- On Tern 0.9.26 or newer the Issue body is edited in place: a double click on it edits, and leaving it saves at once, as the Edit Issue body card's Save does.
  - Someone else's edit made in between opens the same conflict card; if the save fails, the edit is kept as a Draft that `E` opens.
  - If you select another Issue mid-edit, the edit is saved to its own Issue.
  - A save of the Issue body or of a comment on a selection that fails or is refused (kata reconnecting, say) raises a Notice naming the Issue that says its Draft is kept.
  - A conflict that arrives while another Issue's card is open raises a Notice saying `E` on that Issue opens the conflict card; the line under that Issue's body says so too once the Notice is gone, whether the body is empty, has a picture or is text.
  - While the Issue holds a Draft the Issue body cannot take, the Issue body is read-only and offers no Comment button.
  - While the body is open for editing the Pane holds its updates, because Tern would close the edit on any that changes anything.
    - What arrives meanwhile (an agent's change, the clock moving) is drawn when you leave.
    - A click elsewhere, a key that reaches the Pane or a change in another field also ends the wait.
  - When Tern closes an edit at once anyway, because an update was already on its way as you double-clicked, a Notice says to double-click the body again, and for about two seconds the Pane ignores the printable keys and `Enter` that would run a key binding, so typing does not run one.
    - A click, a text selection, a field taking focus, a button press, a change to a dropdown or switch, an edit of the body, an edit that stays open longer than half a second, or the end of the two seconds lifts that guard and takes the Notice away. An agent changing state does not.
    - A card, a picker or a text field keeps its keys; the Menu is guarded like the list.
  - `E` and `$EDITOR` work as before.
  - A body with a picture (an `<img>` tag or a Markdown image) is drawn as before, so its pictures keep their size and open large on a click; edit it with `E`.
- On Tern 0.9.26 or newer, selecting text in the Issue body offers a Comment button; the note becomes a comment on the Issue that quotes the selection above it.
- On Tern 0.9.27 and later Board cards glide to their new place when an Issue moves to another Lane or a Lane reorders, instead of jumping there.

#### Jobs and worker

- The Workflows Page shows the selected workflow's steps beside the list from the first frame at 140 columns and wider, as the Issues Page does, instead of full-width cards until `Enter`.
- The Workflow card is a form, not a JSON file: name, about and input, then one step at a time with its name, kind, command or prompt (multi-line), the steps it waits for and its retries, and buttons to add, remove and move steps.
  - Rule problems show in the card's foot and the form keeps what you typed; options kata accepts but the form has no field for are kept through a save, and **Open in editor** (`Ctrl+E`) opens the whole workflow as JSON and reads it back into the form.
- On Tern 0.9.27 and later hovering the kata worker widget shows a card listing each held run under its Issue's id and title, with its job and how long it has been held below, then the hold reason on up to three lines, and at the end the worker's executor with what it runs and how many slots are in use ("1 running · 2 of 4 slots").
  - A click on a held run's Issue opens it in kata.
  - A **Resume** button on a run the worker would resume resumes it, as `U` on the Runs Page does, and toasts the worker's answer.
  - A run the worker can no longer resume, such as one whose omp session is gone, gets an **Abandon** button instead, as `Shift+A` on the Runs Page.
  - An older Tern keeps the tooltip.

#### Daemons and Federation

- The Daemons Page manages the entries of kata's client config: `N` adds one (name, remote with a URL or local, a token by environment variable or inline, and whether an insecure URL is allowed), `E` edits the selected one and `X` removes it after asking.
  - kata has no command for this, so the Pane edits `config.toml` as text: only the lines of the entry change, and the comments, `[tui]` and every other key stay as they were; the file is checked with kata's own rules and replaced in one step, and a refused change leaves it as it was.
  - An inline token is never read into the Pane: an edit shows its field empty and an empty field keeps the token. The entry this Pane uses keeps its name and cannot be removed.

### Changed

#### Agents

- An agent waiting on a closed Issue no longer raises an Attention request, as kata refuses requests on closed Issues.
- The Agent card, its cards and the Agent badge follow the Pane's design.
  - Agent rows read `working · 18:30 · split`, and the selected agent's Session and Last message are labelled rows.
  - The buttons sit in two labelled groups, New agent and Selected, with **Start a team…** opening a card with a Coordinator choice and a Children at once stepper.
  - An unread message shows as a second warning badge, `message unread`, beside the Agent badge, and the working badge is drawn in the pending tone.
  - Stop, Forget and the Message card ask in the warning tone with one muted line, and the Message card's head names the agent.
  - Notices name the Issue ("Started an agent on #12 in a split.") and failures read "Cannot …"; the Wrap-up sweep card heads "2 of 3 agents finished the wrap-up."

#### Attachments

- `Enter` on a video (`.mp4`, `.mov`, `.m4v`, `.webm`), audio (`.mp3`, `.wav`, `.ogg`, `.flac`, `.m4a`) or `.pdf` Attachment shows it in Tern's preview on Tern 0.9.26 and later, and Open beside takes them.
  - `.avi` and `.mkv` still go to the system app, as do all of them on an older Tern.
  - On a Windows window with Tern-managed ABKit installed the preview cannot play media and says it plays in the default app; Open with the system app (`O`) opens it.
- The Attachments tab lists each Attachment as `name · kind · size` (image, text, audio, video, PDF or file), with the media type in a hover.
  - The Copy card is headed Copy attachment, with the file's name, a Downloaded file field and a Command field.
  - The Notices for opening an Attachment say how it opened ("Opened shot.png beside the Pane.") and leave out its path, which stays behind Copy.

#### Issues and Pages

- Shell code blocks in comments, close messages and other Issue text the Pane draws offer no Run on Tern 0.9.29 and later, since agents, other people and other Projects write that text; Copy stays, as an icon.
- Lanes, Lane labels and priorities have colours that say what they are.
  - Default Lanes by name: `needs-triage` warning, `needs-info` user, `ready-for-agent` info, `ready-for-human` pending, `waiting` error, Done success and No lane muted; a Lane of your own cycles info, user, pending, warning and error in order.
  - A label that is one of the Project's Lanes is drawn in that Lane's tone in the Issue detail's Labels row, and its Lane fact is a badge in the same tone; every other label stays a neutral chip.
  - Priority reads P0 error, P1 user, P2 warning, P3 info and P4 muted on the list, the Issue detail and the Board.
- The Issues Page, the Board and their Popup cards follow one design: the same tones, wording, dates and keys everywhere.
  - Keys read in words, in the footer, the help sheet, buttons, the Page bar and the keys named in sentences.
    - `Ctrl+D`, `Ctrl+Space`, `Shift+N`, `Enter`, `Tab`, `Esc`, a letter as its capital and the arrows as glyphs; the Lettered Pages read `Shift+C`, `Shift+F`, `Shift+D` and `Shift+K`, and help rows start with a capital.
    - A toast whose button carries the key (`ABC is closed.`) and a Y/N question (`Quit tern-kata?`) name no key in the text.
    - Keys are drawn in the plugin's own keycap chip, because Tern's key style would rewrite them into `^D`.
  - A button shows one keycap, and the footer of every Page ends with `Esc`, `?` and `Q`.
  - Dates read `2026-11-18 18:21` (`18:21` today) in the Pane's zone, and a missing value reads `—`.
    - Narrow cells show a compact age such as `4m ago`.
    - The Date badge reads "overdue 3d", "due 2026-11-25" or "scheduled 2026-12-01"; in a narrow row it shrinks to the ISO date alone (`2026-12-01`), and the row's tooltip carries the full badge (`due 2026-12-01`).
  - Failures are drawn in the error tone, and every Notice that reports one starts with "Cannot" and holds one colon, before the reason; the selected row is filled with the accent colour, which marks nothing else.
  - A Popup card keeps its error or pending line above its buttons, so a failure stays in view; the Create, Close, Delete Issue, Move to Project, Dates, Recurrence and View cards word their fields, hints and buttons alike.
  - Dates, Recurrence, Lanes, Worker and Start a team set each label above its input in one tone, and the field cards and the View card carry a head icon.
  - The blocker card is headed "Block an Issue" with a "Blocked Issue" field, and a read-only Agents card ends in **Close**.
  - The Create card's discard question keeps the fields in view, and a recurrence error reads "Cannot save the recurrence: …".
  - The top bar shows the Project's name and a muted facts line with no prefixes, and the line under it is the context line, with the counts "5 open · 0 closed" and each active filter.
  - The list draws only the columns a row has a value for and shows an empty state with its action ("No Issues" with a New Issue button).
  - Board cards show a muted "also in" line, the Relationship as a line under the title and one muted row of facts on the selected card; a Lane's header and card ids take its colour (see the colours entry above), and the Lanes card names the list in use ("Using this machine's list").
  - The Menu groups its top level under Pages, Actions and Updates, and the right-click menu gains Owner…, Labels… and New child….
  - The Attention Page shows cards with the Issue's title, the sender and the age; the Credentials and Config Pages show label and value cards under a Page head (`Credentials 3 · as of 17:29`, `Config 8 · ~/.config/tern-kata`).
  - The help sheet opens with "Keyboard shortcuts" and a Close button, shows at most two keys per row and names the Emacs keys once.
  - When kata cannot be reached the Pane shows "Cannot reach kata" with **Retry** and **Daemons** buttons.
- The Issue detail's heading is the Issue's id and title; the status is in the facts panel below it, which is laid out with Tern's own rows and columns so it renders the same in every Tern build.
  - The panel always shows Status (a closed Issue reads `closed · done` in muted text), Priority, Owner and Labels, an empty one as a muted `—`.
    - It adds Agent, Lane, Scheduled and Deadline when set on the left, and Parent, Children (`4 of 101 open`), Work attention, Recurring, Cron jobs, Created (author and time) and Updated on the right.
    - A narrow Pane shows one column.
  - The panel and each comment sit on one soft rounded surface with the Pane's card radius and the normal text tones, and the body and comments use the detail's whole width.
  - A Children table headed "Children 4" (the facts panel says how many are open) follows the body.
  - The Events tab no longer shows kata event codes and hides created and commented events; each tab shows its row count, and a close line reads `closed as done` with `Evidence: attachment report.pdf`.
  - An event's time sits left of a thin rule that runs down the whole event, and the sentence follows it, with the verb and object in the verb's tone; a long sentence or a close's message and evidence wrap beside the time, never under it.
    - Events that looked alike now say what differs:
      - A child linked to the shown Issue names that child (`linked child kb01`).
      - A link into another Project reads `agent-skills#cpab`.
      - A priority change reads `set priority to P0`.
      - A close message and its evidence (`pull request`, `test run` and the like, with a command as typed) sit under the event inside its rule, and `closed as done` is plain text rather than green.
      - A comment's links line names targets (`dana's reply`, `dangerboi's comment`) and leaves the relation to the comment's head.
      - A metadata change names its new value (`set todo status to doing`, `set Work attention to needs human`, `cleared todo status`).
  - The Links tab groups its rows under a heading per relation with a count (`Blocked by 1`, `Related 3`).
    - Every row carries the linked Issue's title, including Issues of other Projects and Issues the Pane has not loaded; kata is asked for those titles with the detail and with every live refresh of it, a few reads at once, and the answers are cached for five minutes.
    - A closed child or a link into another Project keeps its title after a refresh, including when the daemon is slow to answer.

#### Jobs and worker

- On Tern 0.9.24 the supervised worker has no time limit: Tern no longer ends it after 7 days, which interrupted whatever it was running.
- On Tern 0.9.24 the worker's own log lines appear in Tern's daemon log as `tern-kata worker: <line>` within a second.
  - They include a job paused after repeated failures, Project lease changes and a quarantined journal.
  - A worker a plugin reload left running logs only its last line, in its exit message.
- The Jobs, Runs and Workflows Pages, the Job card, the Worker card and the Backfill card follow the same design.
  - The Jobs Page shows `Jobs 4` and one line about this machine's worker (`Worker smoke-box` with `0 of 3 slots in use`); a job is a Recurring Issue, an Agent prompt, a Workflow or a Notification, and its schedule reads "on demand" for a manual trigger.
  - The Job card gives each field a one- or two-word label with its hint under it, focused or not, previews "Runs every day at 09:00 UTC" with a Next runs row, and names the field in a refusal ("Cannot save the job: Interval: …").
  - The Runs Page shows a run's reason in words ("Quota reached · the provider answered 429"), with ids and kata's internal rows behind a hovercard.
  - The Workflows Page shows cards (`Workflows 2`, `Used by Hourly report +1`) instead of rows.
  - The Worker card lists Project, Checkout, Config, Worker and Supervision as rows, and its restart question describes each choice in one muted line.
  - The Backfill card asks "Create 4 missed Issues?" with **Only the latest** first, **Create all** second and **Cancel** last.

#### Daemons and Federation

- The Daemons Page is a table (Name, Endpoint, Auth, State) and the Federation Page shows cards under a Page head (`Federation 2 · work · auth token`); the enrolling and leaving steps are headed and worded alike.
  - Insecure connections, quarantines, reset blockers and claim violations read as words in the warning tone.
  - The Name spoke and Adopt into hub cards ask in the warning tone with one muted line, and refusals read "Cannot …".

#### Tern window

- The palette commands carry shorter titles: **Open tern-kata**, **Show held runs**, **Go to waiting agent**, **Wrap up all agents**, **Add worker widget** (the worker widget is the only widget left), **Toggle update checks** and **Toggle Attachments panel**.
  - Key bindings name command ids, not titles, so existing bindings keep working.
- The update-available toast reads "tern-kata v0.7.0 is available (this window has v0.6.0). Run Update tern-kata."
- The kata worker widget shows a held run's hold in words ("Quota reached") and its age as `review · 2h`; the Resume and Abandon toasts read "Resumed the run." and "Abandoned the run.", and a failure reads "Cannot resume the run" with the reason.
- The window plugin checks for a new tern-kata release every hour instead of once a day; each release is still toasted once per machine.

### Removed

#### Tern window

- **Breaking:** The Waiting kata agents widget and the "N waiting" entry in the Plugin segments widget are gone: Tern's own Agents widget (on Tern 0.9.23) lists the waiting agents, with each one's question, how long it has waited and its tab.
  - If you placed the widget, remove `tern-kata/waiting` from the bar with the palette's Edit widgets….
  - **Go to waiting agent** (`Shift+F9`) still goes to the kata agent that began waiting last.

### Fixed

#### Agents

- On Tern 0.9.28 and later, which opens a new tab right of the current tab instead of last, an agent's tab that was not placed the moment it opened (a remote kata Pane's, say) again moves beside its kata Pane's tab.
  - The window looks for such tabs wherever Tern opened them, not only at the end of the session.
  - A tab Tern opens left of its kata Pane's tab now lands right after it.

#### Issues and Pages

- On a phone, or whenever the Issue detail is the only column, its scroll no longer stops short: the scroller fills the room below the header like a column card does, so the end of the body and the last comments can be reached.
- Every text field of the New job, Edit job, Create, Close, Filter and other form cards shows its label above the input again: Tern took the label text that sat directly before an input for the input's accessible name and did not draw it, so the label now sits in a row of its own.
- The Children table in the Issue detail names a closed child that the Pane's list leaves out: its Status and Title come from the title the daemon read with its Link, and Updated shows `—`, instead of a bare id.
- A refused Dates save no longer keeps one of the two dates: when a date changed elsewhere since the card opened, nothing is saved.
  - Undo of a Dates save restores both dates or neither.

## [0.15.0] - 2026-11-16

### Added

#### Command line

- `tern-kata agent --prompt-file <file>` names the agent's prompt file, beside which tern-kata writes the agent's session path; the plugin puts it in place of the `@<prompt>` word when Tern reopens an agent chat that is not a fork.

### Changed

#### Attachments

- The Detail footer names `U` "unlink by name", beside `z` "unlink…".

#### Jobs and worker

- The kata worker widget's tooltip says where the worker runs on its first line, puts each held run's reason before its Issue, and ends with the running count, process and executor.
  - A line longer than Tern's tooltip ends in an ellipsis, so the location and the hold are never the part cut off.

#### Tern window

- The Waiting kata agents widget's tooltip ends a title longer than Tern's tooltip line in an ellipsis.

### Fixed

#### Agents

- A Tern whose version reads `0.9.22-dev` or `v0.9.21` no longer counts as older than 0.9.21, so a kata Pane that starts no longer drops the agents in other Tern windows and deletes their private files.
  - When `tern --version` cannot be read, the Pane keeps every agent and says why.
- An agent Tern reopened after a restart on a route with no token, DSN or `token_env` values is still recognised: its badge, Agent card and tab placement follow it.
  - An `@<file>` word on a reopened line stays unless it names a tern-kata prompt file.
- A fork of an agent chat no longer shows its state on the original agent's badge and Agent card.
- A fork of a fork that Tern reopens starts again after the original agent is gone.
- A kill while tern-kata writes an agent's private token, DSN or env file, or a fork's copy of one, no longer leaves an empty file that a later start trusts.
- A kata Pane that starts removes forks' copies of the private files also when the state folder's path holds `[`, `*` or `?`.
- A kata Pane that starts no longer removes the private files of a fork that starts at the same moment.

#### Attachments

- Opening an Attachment with the system app reports an opener that fails, such as `xdg-open` with no display, and where the file is, instead of saying it opened.
- When Tern cannot preview an Attachment and the system app opens it instead, the message adds what Tern said.
- A `.docx` goes to Tern only on Tern 0.9.21 and later; on an older Tern, or one whose version cannot be read, it is saved and the message says why.
- An Attachment whose name holds `:` is never handed to the system app.
- A Copy answer that arrives while a card, a question or the help covers the Pane shows as a toast with the path and the command, instead of opening over them.
- A pick in an Attachment's menu does nothing once the detail shows another Issue.
- Save to Downloads says why it saved on the Pane's computer when Tern's version cannot be read.
- Opening or saving an Attachment through a `tern` that does not answer in time says so, instead of `signal: killed`.

#### Issues and Pages

- A choice in a Popup card's select picked with the pointer right after opening it is no longer lost, and the menu no longer opens again after the pick, when the Pane answers slowly (a loaded machine, a remote window).
- Opening a select's menu again keeps the search text typed into it.
- Picking a choice with the pointer clears the card's error, as picking it with the keys does.
- A select menu opened with the keys closes when a footer button is clicked.
- Jumping or going back to an Issue on another Activity tab no longer scrolls the detail against the old Issue's tabs.

#### Jobs and worker

- `worker doctor` finds kata-plugin's omp extension installed under its npm name `@dangerboi/kata-omp`, from npm or an upgraded marketplace install, and warns of a profile that loads omp's extensions as it does for `kata-omp`.
  - It stays quiet when omp would not load the extension: switched off, not fully installed, or disabled by omp's `disabledExtensions` setting or a checkout's `plugin-overrides.json`.
  - It checks runs without a checkout as well as each checkout's own plugins.
- The kata worker widget goes away when the running worker's `tern-kata` binary can no longer be found.
- The kata worker widget shows a worker's status about 2 s after the plugin starts it, instead of up to 10 s.
- A worker status answer the plugin cannot read is logged and no longer stops the worker supervision until the plugin reloads.

#### Tern window

- A kata link clicked in a tab whose kata quit back to the shell opens a new kata Pane, also when another kata Pane in that tab still runs, instead of sending the action nowhere.
- A kata link clicked in a tab where a `tern-kata` command other than the Pane runs, such as `tern-kata worker` typed by hand, opens a kata Pane instead of sending the action to that command.
- A kata link waiting for a Pane where kata never started shows an error toast instead of being dropped silently.
- An action for a kata Pane that fails to send no longer drops the actions queued after it.

## [0.14.1] - 2026-11-15

### Changed

#### Agents

- A fork of an agent chat has an Agent address of its own, `<actor>/<name>-<fork block>`, so its comments read as an agent's, not yours, and it gets blocker closes and forwarded comments like the original.
  - Only the original coordinates a team: the fork's line drops `--coordinating`.

### Fixed

#### Agents

- A fork of an agent chat on a route with a token, a DSN or `token_env` values starts again when Tern reopens it after the original agent is gone.
  - The fork copies those private files on its first start and reads its own copies from then on; a kata Pane deletes them when it starts and the fork's block is gone.
- An agent Tern reopened after a restart keeps the Agent card's model, tool and cost following its session after a `/new`, a session switch or a `/move`.

#### Jobs and worker

- A held run's detail shows the omp session of its prompt step also when omp named the session before the worker had recorded the agent's start.

## [0.14.0] - 2026-11-15

### Added

#### Attachments

- A `.docx` Attachment opens as a document in Tern (Tern 0.9.21 and later), in the floating view, the side panel or beside the Pane.
  - It is never handed to the system app: outside Tern it is only saved.

### Changed

#### Attachments

- Save to Downloads in a Tern Pane copies the file into the Downloads folder of the computer that shows the window, not the Pane's host, and the toast says so (Tern 0.9.21 and later).
  - With the window on the Pane's own computer, on an older Tern, or when Tern cannot copy it, the file goes into the Pane's own Downloads folder as before; after a failure the toast adds what Tern said.

#### Jobs and worker

- The kata worker widget is drawn by the session host on Tern 0.9.21 and later, so a window on another machine shows the session host's worker, and its tooltip says "on the session host".
  - Where window and session host both run an older Tern, the window still draws it from the worker of its own machine, and lists it in Edit widgets… only once a worker runs; a window and a remote host on different Tern versions may show no worker widget.
  - Its tooltip names each held run by its Issue and hold, and the worker's process on its last line, so no line is cut short.

### Fixed

#### Agents

- An agent that Tern opens again after its session daemon ended, such as after a reboot (Tern 0.9.21 and later), keeps running under `tern-kata agent`, with its Issue, daemon and messages, and is no longer sent its task prompt again.
  - A forked chat never takes the original agent's address.
  - An agent whose Pane passes it a token, a DSN or `token_env` values comes back too: the wrapper reads those private files and leaves them, and the Pane deletes them when the agent is gone.
- An agent whose block is in another Tern window, or parked, keeps its entry and badge when a kata Pane starts instead of being dropped.
  - Focus, Interrupt and Stop reach it in its window; Open and Send back say it is in another window.

#### Issues and Pages

- Switching the Activity tab of the Issue detail scrolls the new tab into view even while Tern is slow to draw, as on a busy machine; before, the detail could stay where the old tab ended.

## [0.13.0] - 2026-11-12

### Added

#### Install and update

- `tern-kata update` shows Tern's progress bar on the Pane it runs in while it downloads and swaps in the new release (Tern 0.9.18 and later).

#### Attachments

- A right-click menu on an Attachment row of the Issue detail, and the same list on a long press, offers Open, Open beside, Open with the system app, Save to Downloads, Copy… and Unlink…, each with a key (`enter`, `v`, `o`, `s`, `y`, `z`) while the cursor is on the row.
  - Open beside opens a split whatever the floating or side panel setting says, for the kinds Tern draws, and is greyed out with the reason for the others.
  - Open with the system app takes only images, video, audio, PDFs and text, the kinds `enter` hands to the OS, since the OS may run anything else.
  - Save to Downloads copies the file to the Downloads folder of the machine the Pane runs on, never overwriting (`name (1).ext`), and the toast names the path.
  - Copy… shows the downloaded file's path and the `kata docbank attachments get` command, each with a copy button that copies on the window's machine.
  - Unlink… asks first, with Unlink and Keep buttons.

#### Issues and Pages

- The Pane's yes/no questions (quitting after `q`, deleting a view, switching to kata's local Docbank) have a button for each answer, so they can be answered on a phone or tablet.

#### Jobs and worker

- A kata worker widget for Tern's widget bar shows how many runs the worker on this machine is running or, in the warning tone while runs are held for you, how many are held (Tern 0.9.17 and later).
  - Its tooltip names the worker and lists the held runs with their reasons; a click while a run is held shows the Attention Page.
  - A remote window shows the worker of the machine it runs on, not the session host's.
- `tern-kata worker status --json` gives each held run a `HoldLine`: the hold as one sentence, as the Issue comment and the Attention request word it.

#### Tern window

- A Waiting kata agents widget for Tern's widget bar shows "N waiting" while kata agents wait for you, names them in its tooltip, and goes to the latest on a click (Tern 0.9.17 and later).
  - The "N waiting" segment is still shown in the widget bar's Plugin segments widget.
- The palette command Add kata widgets to the widget bar places the kata widgets the bar lacks after the widgets already there.
- The palette command Show kata's held runs opens the kata Pane on the Attention Page, on every Tern version.
  - While a card, a question, the help sheet or a search is open in the Pane, the command shows a toast asking you to close it instead of switching Pages.

### Changed

#### Attachments

- An Attachment that opens in Tern (images, text, Markdown, JSON) shows in Tern's floating view over the tab instead of the side panel beside the Pane (Tern 0.9.16 and later).
  - A click outside or `esc` closes it, and dragging its header keeps it.
  - An Attachment you open another way, such as `tern open --tab` or Tern's Files explorer, opens where you asked.
  - The palette command Switch kata Attachments between floating and the side panel switches back to the side panel, and again to floating.

### Fixed

#### Tern window

- A kata link or Wrap up every running agent clicked while the kata Pane the plugin just opened is still starting now reaches that Pane once it is up, instead of being lost.

## [0.12.0] - 2026-11-12

### Added

#### Install and update

- The install scripts check this machine after installing and print a warning when the kata daemon is older than tern-kata needs or can't be reached, or `worker.toml` won't load.
  - The check is the installed release's own, the one `tern-kata update` runs before a swap, and the install goes ahead whatever it finds.
- `tern-kata update` and the install scripts warn when the kata daemon is older than kata v0.23.0, which attachments and search by meaning need.

#### Issues and Pages

- A long press on an Issue row or a Board card, on a phone or tablet, lists what its right-click menu lists, refused the same way.
- The search box, the Page search, the Menu filter and the Move to Project filter have a clear button (×) while they hold text, which empties them as `ctrl+u` does.

### Changed

#### Install and update

- `tern-kata update`'s warning that the kata daemon can't be reached names the kata version tern-kata needs.
- `tern-kata update`'s refusal of a too-old kata daemon says "upgrade kata" without "then run tern-kata update again", so it reads right after an install too.
- `tern-kata update`'s refusal of a `worker.toml` that won't load names the new version's `worker upgrade` and `worker edit` as the fix.

#### Attachments

- Opening an Attachment shows images (`.png`, `.jpg`, `.jpeg`, `.gif`), text, Markdown and JSON in Tern's preview block beside the kata Pane, with the focus staying in the Pane.
  - Video, audio, PDFs and the other files tern-kata opens still go to your OS's program, as does any file when tern-kata does not run in a Tern Pane or `tern open` fails; the notice then says it opened outside Tern.

#### Issues and Pages

- The kata Pane works from 40 columns, down from 80, so it fits a phone held upright, a phone held sideways beside an agent, and an iPad in a split.
  - Below 60 columns an Issue row takes two lines: id, priority, status and owner, then the title.
  - Below 80 columns the key legend folds to one line with a keys chip; tapping the chip shows every key of the current screen, and tapping one runs it.
  - Below 80 columns the Page bar shows the current Page by name and every other Page by an icon, with the Attention count beside its bell.
  - Below 80 columns the detail's tabs stay on one line without their counts, and the heading leaves out the counts and the Daemon chip rather than cutting them.
  - Below 40 columns the Pane still asks to be widened.

#### Jobs and worker

- The plugin starts a new worker at once, instead of within 10 seconds, when a worker that kept running through a plugin reload or a Tern update ends (Tern 0.9.16 and later).
  - Tern's daemon log says how the old worker ended.

#### Tern window

- Deleting an Issue, moving one to another Project, and the refusals that name a key show a toast with a button that does it, in place of the line under the kata Pane's columns.
  - "Deleted X. Press u to restore it." has Undo, "Moved X to Y." has Open, and "reopen it first (r)" and "X is closed; press r to reopen it." have Reopen.
  - "X is in the last Lane; press x to close it." has Close.
  - The key still works and the toast still names it; Tern before 0.9.14 shows the toast without the button.
  - The button acts on the Issue the toast names, as its key did when the toast came up, even after the selection has moved or the search line has opened; while a card, a question or help is open it does nothing.
  - Undo restores only the delete it reports, and does nothing once another change is newer.

### Fixed

#### Install and update

- Update tern-kata reports how the window machine's plugin step ended even when the step's install reloads the plugin before it finishes (Tern 0.9.16 and later).
  - A step that fails after that reload shows "tern-kata plugin was not updated" with its last error line, where tern-kata used to say the plugin was updated.

#### Attachments

- The attach field accepts the path Tern pastes for a copied file, which escapes spaces and parentheses with backslashes (`my\ file.txt`).
- Clicking an Attachment in the Attachments tab opens it, as Enter does, and its name shows as a link.

#### Issues and Pages

- The Issue row under the pointer is shaded darker than a striped row, so it stands out on plain and striped rows, one-line and two-line, where it used to look like the stripe or lose its shade.

#### Jobs and worker

- The worker reads a Project's job list again about 2 seconds after a failed read that a job change asked for, so a job created or edited while the kata daemon briefly failed is picked up then, not at the next periodic refresh minutes later.
  - A read that keeps failing is tried at doubling intervals, up to every 5 minutes.

## [0.11.0] - 2026-11-10

### Added

#### Issues and Pages

- The Config Page has a Search by meaning row for the kata daemon the Pane is connected to.
  - It says whether search by meaning is off (with the download size, or that your Ollama will be used), downloading, set up and waiting for a kata daemon restart, failed, indexing with its progress, or on with the built-in model, your Ollama or another provider.
  - It reads the status again every 2 seconds while a download or the indexing runs, follows a switch on the Daemons Page, and says so when kata cannot report it or when turning it on needs a daemon administrator.
  - `enter` on the row opens the Search by meaning card, and `s` opens it on its question while kata would take a turn-on from this account.
  - The card asks first, and only `y` sends the one request to kata that starts the setup job; `n` and `esc` send nothing.
  - Its question says "kata will use your Ollama; nothing to download", "kata will use its built-in model, already on the kata daemon's machine; nothing to download", or "kata downloads about N MB (shared by all Kenn apps) to the kata daemon's machine".
  - The card follows the job with the row's words and a progress bar for the download and for the indexing, and kata keeps going if you close it; opening the card again picks the job up.
  - A refusal shows kata's reason, and a failed job shows kata's error and `s` tries again.
  - When the job is done, search stays by words until the kata daemon restarts, and the card asks "Restart the kata daemon now? Other Panes, agents and the worker lose their connection for a moment and reconnect."
  - `y` runs `kata daemon restart` for that daemon once and reads the status again so the indexing shows, and shows kata's last error line when the restart fails; a card opened while a restart is owed opens on this question.
  - `n` closes the card and keeps "set up: needs a kata daemon restart" on the row, and `r` on the row asks again.
  - A daemon on another machine gets "run `kata daemon restart` on <host>" (on that machine when the host is unknown) on the row and the card instead, with no `r`.
- `ctrl+t` in the search box switches the search between by words and by meaning, inside one Project.
  - By meaning, `enter` runs kata's own search of the Project with the Status and Label filters and lists the best 50 Issues best first under Results.
  - Typing sends nothing, a live refresh does not run the search again, and a short id still jumps to its Issue.
  - Changing the Project, Status or Label filter afterwards, or switching Collection, ends those Results, and the list goes back to the words filter on the same text.
  - A search with no Status (always so on the Board, which ignores Status) whose Results kata did not cut at 50 keeps them under a Status set later, trimmed to that Status.
  - The search line says "kata searched by words: <reason>" when kata has no search by meaning to offer, or, without a reason, from kata's status why search by meaning is off on this daemon.
  - It shows kata's note, as "kata: <reason>", when an answer by meaning may be incomplete, for example because the filters left too few candidates.
  - Where this account may turn it on, that line comes with a Turn on… button and `ctrl+o` (in the search box and on its results) that open the Search by meaning card, and closing the card returns to the search.
  - When the setup waits for a restart, the line points at `r` on the Config Page, or at `kata daemon restart` on that machine for a remote daemon; for an account without daemon administration it says an administrator can turn it on, or can try again after a failed setup. The status is read once per such answer.
  - It also says "showing the best 50" when more Issues match, and that the Owner and Relationship filters don't apply.
  - Outside a single Project (the Inbox, Today, All Open) it says "search by meaning works inside one Project" and stays by words.
  - `esc` out of the query goes back to the search you had, and `/` on ranked Results continues by meaning; any other new search starts by words. A saved view and the default filter keep only the text.

### Changed

#### Requirements

- Setting attachments up needs kata v0.23.0 and Docbank 0.16.0 or newer.
- Turning search by meaning on from the Pane needs a kata v0.23.0 daemon; against an older one the Config Page's Search by meaning row says kata cannot report it.

#### Agents

- An omp agent the Pane starts, and an omp worker run, records its session on `kata close` unless kata's config decides.
  - When kata's `config.toml` has no `enabled` key under `[close.transcript]` and `KATA_CLOSE_TRANSCRIPT_ENABLED` is not set, the closes name the session as if `enabled = true`; `enabled = false` there turns it off.
- A folder bound from the New Project form gets kata's header pointing coding agents at kata's contract, as `kata init` writes it; a folder already bound keeps its file.
- The kata skill is written for kata v0.23.
  - It points at `kata docbank setup` for Docbank, notes that a multi-word `kata search` matches only issues containing every word and that `--lexical`, `--hybrid` and `--semantic` pick a search mode, and no longer repeats the contract kata injects into every agent session.

#### Issues and Pages

- The Config Page's Docbank row describes the `[docbank]` section of the default kata daemon's `config.toml`, whichever daemon the Pane is switched to, instead of the Docbank supervision marker.
  - It shows "not set up: `kata docbank setup` sets Docbank up", "the Docbank on this machine" for `local = true`, "Docbank at <url>", or the reader's error when the file cannot be read.
  - A loopback url whose port is Docbank's `[server]` `api_port` is tern-kata's old setup: the row says "pinned to <url> by tern-kata's old setup: kata does not start it".
  - On that form only, `s` asks "Switch to kata's local Docbank? kata restarts its daemon. y/n". `y` removes the `[docbank]` table from `config.toml`, keeping every other byte, and runs `kata docbank setup --yes --folder <your old folder>` for the default daemon.
  - When kata fails or does not answer within 2 minutes, the original file is put back and kata's error line is shown.
  - A file that changed after the switch wrote it is left as it is, and the Page says so.
  - The Pane does not quit, and does not close, before the switch has finished.

#### Command line

- A bare word that is not an issue reference (`<short_id>`, `<project>#<short_id>` or a ULID), or a second bare word, is a usage error instead of being passed to `kata tui`.

### Removed

#### Attachments

- **Breaking:** `tern-kata docbank setup`, `supervise` and `supervised` and the plugin's Docbank supervision are gone; `kata docbank setup` (kata v0.23) sets attachments up instead.
  - `tern-kata docbank` and its old forms are a usage error.
  - An install set up by tern-kata 0.10 has a `[docbank]` `url` that kata never starts, so attachments stop working after the next reboot.
  - Press `s` on the Config Page's Docbank row to switch it, or remove the `[docbank]` section from kata's `config.toml` and run `kata docbank setup` (see the Attachments guide); Docbank keeps its port and key.
  - `<KATA_HOME>/docbank.key` and `docbank.manual` in tern-kata's config folder can be deleted.

### Fixed

#### Issues and Pages

- Quitting a Pane no longer sometimes leaves the shell without its prompt on a heavily loaded machine.

## [0.10.0] - 2026-11-08

### Added

#### Agents

- The Agent badge appends " · message unread" in the warning tone, and the Agent card row shows "message unread: " and the message's first line, while an agent has a message at its address that it has not cleared.
  - An unread message at an agent's address is cleared when a finished Background agent is ended, and when the next Pane to start drops the entry of an agent whose block closed while no Pane was open.
- An omp agent is told of a person's comment on its Issue when `forward_comments = true` is set in `agent.toml`.
  - The text is "New comment on <ref> from <author>: <first lines> (c:<comment UID>)", sent once per comment, with the Pane closed.
  - `forward_comments` goes at the top level or per Project; comments from agents and from before the agent started are skipped.
- `m` on the Agent card messages the selected agent, whether it is working, idle or waiting and wherever its block is, including a Background agent, which stays in the hidden session.
  - It is off, with the reason, for an exited agent, one that is not omp, one started before agents had an address, and one another actor started.
- `m` on the Comments tab asks the Issue's agent to answer the comment under the cursor.
  - The Message card names the comment, and the message carries the comment.
  - The agent is told to answer with `kata comment --reply`, `--confirm`, `--refute` or `--supersede`, which clears the request and leaves a reply notice on the Attention Page.
- The Agent card shows, for the selected omp agent, its model, tool calls so far, the tool it is running now, its cost so far and the first line of its last message.
  - It reads them from the end of the agent's session file while the card is open, every 2 seconds.
  - A non-omp agent or a session with no file says why in a muted line.
  - A session file longer than the part read (1 MiB) marks the count "at least" and the cost approximate (`~$`).
- `i` on the Agent card interrupts the selected agent's current turn and keeps its block.
- `x` on the Agent card stops the selected agent after asking: it closes the block, removes its entry and prompt file, and gives the Issue the hand-off an exiting agent gets.
  - While the Issue is open, the Pane that stopped the agent also sets `work.attention` to `needs-human` with a reason in `work.attention_msg` and swaps `ready-for-agent` for `ready-for-human` when the Issue has it, since a stopped agent cannot write them itself.
- `r` on the Attention Page and on the Agent card opens a picker of three quick replies to the agent, sent with `1`, `2` or `3` as a typed message would be.
  - It has the same refusals as `m` and asks the same question before replacing an unread message.
  - The replies are "continue", "wrap up: commit what you have and comment your status" and "commit and close if the acceptance criteria hold".
- An omp agent started in a block writes to kata as its own teammate: the wrapper sets `KATA_TEAMMATE` to `<agent.toml name>-<block id>` and drops an inherited one, so the agent's comments and requests carry that name.
- An omp agent gets a Blocker notice when an Issue that blocks its own closes, also with the Pane closed.
  - The notice has the blocker's title and how many other blockers are still open.
  - Only blocking links count; a close before the agent started is not sent.
  - A blocker in another Project counts too: the extension follows every Project's events it can read and keeps the ones about the agent's Issue, its children and its blockers.
- `S` on an Issue messages every running agent on it and on its open children from one Message card.
  - Each agent gets the message at its own address on its own Issue; agents on closed children and exited agents get none.
  - An agent that has not cleared its last message is skipped, never replaced; once every write has answered the card lists how many got it and each skipped agent with its reason.
- An agent can take messages from more actors than its own: `message_from` in `agent.toml` (top level or per Project) lists them.
  - The Pane passes `--message-from <actor>` to `tern-kata agent`, which sets `TERN_KATA_MESSAGE_FROM`; the agent's first message names every such actor.
  - A message from an actor other than the agent's own needs kata's identity mode (`[auth] require_token_identity`); the Message card and `tern-kata message` say so when it is off. `tern-kata agent` checks the daemon at start and sets `TERN_KATA_VERIFIED_SENDERS=1`.
  - The extension delivers a message written with `kata meta set notify.*` only when the event that wrote it was by the actor in its `from`; the read at start, and after a gap the stream cannot resume, delivers only the agent's own actor's messages.
  - `tern-kata agent` asks the daemon its auth kind at start only when `--message-from` is given, so an agent started with only `--address-prefix` does not wait on an unreachable daemon.
  - On a daemon that verifies actors (`require_token_identity`), messages from the Pane and from `tern-kata message` are written as the token's account, and agents the Pane starts take that account in their Agent address, so the agent takes them.
- A team starts from the parent Issue's Agent card (`c`): a coordinator agent plus Background agents on its ready children, at most 1–8 running at once (default 2).
  - The next ready child starts when a running one exits, from any Pane open on the host under the actor that started the team; when no child is left to start and none runs, the coordinator gets one message naming the children closed and still open.
  - Closing, stopping or refreshing away a child's agent drives the team at once, so the next child starts or the end message is written without waiting for another event.
  - A team waits instead of ending while an agent on another machine, or one you started by hand, works on one of its ready children, and does not start that child.
  - The parent's Agent card shows the team: each child's agent and state, the queued and skipped children with the reason, the limit and the team's state; `p` pauses or resumes the queue, and a child's card names its parent and coordinator.
  - A child whose start claim is over 2 minutes old with no agent shows as `queued`, as `tern-kata team` does, and is not named a child of the team.
  - The coordinator's prompt names its children, `tern-kata team`, `tern-kata message --re`, its authority over its own children only, the shared checkout, the events it hears and how the team ends; a child's prompt names its parent and coordinator and tells it to report and ask by comment on its own Issue.
- A team's child takes its coordinator's messages, and its coordinator's comments on the child's Issue whatever `forward_comments` says, as the person's authority over that Issue only; it refuses and reports one that asks it to act outside the Issue.
- A coordinator hears its children's comments, closes, and `work.attention` turning `needs-human` or `stuck`, from when it started, including children added later.
- Each agent a Pane starts publishes an Agent record on its Issue, so Panes on other machines can find it.
  - A Host id, made once in tern-kata's state folder, names the machine in the record; `host` at the top level of `agent.toml` sets the name other machines show (default the machine's host name).
  - The record goes when the agent exits, its block closes, it is stopped or its Background run ends; a Pane at start writes the record of an agent that has none and removes its own host's records that no agent matches.
  - An agent whose address another machine already holds publishes no record and stays local; its Agent card row says which host uses the address.
- The Agent card lists agents running on other machines after this host's own, as "on <host> · started <time>", read from their Agent records; `f` forgets one, after a question, and clears any message left at its address.
  - The Agent badge counts them too; an Issue with only remote agents reads "agent on <host>" or "agents on N hosts".
  - `m` and `r` reach them from their Agent card row and, for a request no local agent raised, from the Attention Page, which picks the newest agent on that Issue with the request's name.
  - `S` and the wrap-up include them; the wrap-up lists each as "on <host>: finished" or "on <host>: not yet".
  - A daemon without identity mode, or an actor the agent does not list, is refused with the reason.
  - An Issue's list row drops a remote agent's badge once the Issue shows none.

#### Issues and Pages

- `u` on the Attention Page restores the Issue the Pane just deleted, as `u` does on the other Pages, and the Page reads its requests again; it is offered there only while a delete is the newest change in the undo history.
- `n` on the Runs Page switches to the since-you-last-looked mode: the runs that ended since you last marked them seen with `s` on this machine, newest first above a Now line, then the Project's next runs (native jobs with their next time, adapter jobs listed with no time).
  - More than eight new runs fold into one row per job; failed runs are never folded.
  - The mark and the mode are kept per Project in `seen.toml` beside `filters.toml`, so they survive a Pane restart.
  - `s` marks runs seen only while no job filter or search hides some of them; otherwise it says to clear them first.
- The Runs Page lists a job's skipped occurrences as one row (count, latest condition and reason, when) from this machine's worker status, narrowed by the job filter.
- The Job card shows an adapter job's conditions read-only, or the reader's error when they do not parse.
- `K` opens the Config Page, a Lettered Page (also in the Menu) that lists tern-kata's config files with their paths, whether each exists and loads, and a one-line summary.
  - The rows are `lanes.toml`, `filters.toml`, `views.toml`, `seen.toml`, `worker.toml` (with its supervision), `agent.toml` (with its actor, `host`, name, command and `message_from` actors), Docbank supervision and kata's own `config.toml`, read-only.
  - Each file is read by the reader its feature uses, so a file that does not load shows that reader's error on its own row.
  - `enter` on a row opens the card or Page that edits the file: the Lanes card on the Board Page, the Filter card, the Menu's Views level, the Runs Page for `seen.toml`, the Worker card on the Jobs Page, and the Daemons Page for kata's `config.toml`.
  - The Docbank supervision row says whether the plugin keeps a local Docbank running, else why not, and `s` turns supervision off or on as `tern-kata docbank supervise off|on` does.
- `e` on the Config Page's `agent.toml` row edits the file in `$VISUAL` or `$EDITOR`, starting from a commented starter that shows every key when there is no file.
  - The text is checked with the rules an agent start uses, and written only if it loads and the file did not change while you edited.

#### Jobs and worker

- The worker pauses an adapter job after repeated failed runs.
  - After `pause_after_failures` runs of one job in a row recorded `failed` (default 3, set under `[limits]` in `worker.toml`, 0 turns pausing off) the worker admits no more of its runs until you resume it; timeouts count, held runs and cancelled runs don't, and a succeeded run starts the count again.
  - The pause lives in the worker's own state, so kata's job is not changed and other machines keep their own counts. `tern-kata worker status` and the Jobs Page name it ("paused: failed runs"); `u` on the Jobs Page, or `tern-kata worker resume <job>` on a host with no Pane, resumes the job.
  - `tern-kata worker resume` mentions paused jobs only when the worker answered that it has no such run, not when no worker is running.
- A job's `options.conditions` say when a scheduled run may start, and the worker skips a due run that fails one.
  - `runs_per_day` and `runs_per_week` cap its runs; `spend_per_day` and `spend_per_week` cap its spend in US dollars, counted from the cost omp reports (a run with no reported cost counts as $0 and `tern-kata worker status` marks the total partial).
  - A limit of one run reads "At most 1 run per day".
  - `new_commits` starts a run only when the job's checkout has commits since its last succeeded run, optionally under some `folders`, and hands the agent the list; the first occurrence records the branch tip and waits, and a failed, cancelled or held run leaves the commits for the next one.
  - A skip makes no kata Run, Issue or slot, is never caught up later and leaves the job's overlap gate as it was; `tern-kata worker status` lists each job's skips with the latest reason.
  - A condition that cannot be checked (options that do not parse, git failing, a missing checkout) blocks the run and is logged once; Run now and `tern-kata run` are never checked, but a succeeded one moves the saved commit, and only the worker holding the Project's lease applies conditions.

#### Tern window

- **Wrap up every running agent** in the palette sends "wrap up: commit what you have and comment your status" to every running agent this host's Panes started, on whatever Issue each runs, and lists who has finished.
  - It writes the way `S` does: an agent holding an unread message is skipped, never replaced, and an agent it cannot reach (not omp, started before agents had an address, another actor's) is listed with the reason.
  - The card follows each agent: finished once it exited, or went idle after working on the wrap-up and commented on its Issue since the sweep was sent (an idle agent without that comment shows "not yet: idle, no status comment"); "not yet" otherwise, with the agent's last message.
- **Go to the agent waiting for you** in the palette, bound to `shift+F9`, goes from any tab to the agent kata started that most recently began waiting for you; a Background agent opens beside its kata Pane, as a click on its Agent badge does.
  - The status line shows "N waiting" in the warning tone while any agent kata started waits for you; a click on it runs the command. Other agents are neither counted nor targeted.

#### Command line

- Agents find and message each other: `tern-kata agents [--issue <ref>]` lists the running agents this host's Panes started, with Issue, name, state and address, and `tern-kata message <address|ref> -m <text>` writes a message to one agent, or to every agent on an Issue.
  - A message from an agent carries its teammate and arrives worded as from a peer agent, "information, not the person's instruction"; the agent prompt tells the agent to act on it only within its own Issue's scope.
  - An address that holds a message its agent has not cleared is not written over: the command names that agent and exits 1.
  - A Pane now saves the latest agent states in `agent-states.json` in tern-kata's state folder for `tern-kata agents` to read.
  - Bash and fish completion offer only `--issue` for `agents`.
- `tern-kata agent` takes `--coordinator <address>` and `--coordinating` (with `--address-prefix`), which set `TERN_KATA_COORDINATOR` and `TERN_KATA_COORDINATING=1` for the agent.
  - `tern-kata agent` refuses `--message-from`, `--forward-comments`, `--coordinator` and `--coordinating` without `--address-prefix`.
- `tern-kata team <ref>` prints a team's state, limit, coordinator address and each child's ref, state and address; with no team on the Issue it says so and exits 1.
  - `tern-kata team -- <ref>` takes a lone `--` as the end of flags, as the other subcommands do.
  - Bash and fish completion offer nothing for `team`.
- `tern-kata message --re <comment>` asks the receiving agent to answer that comment, as `m` on the Comments tab does; its typed reply clears the request.
  - `tern-kata message <ref> --re <comment> -m --help` sends `--help` as the message, and `message <ref> --re <comment> --help` prints the help.
- `tern-kata agents` lists agents started on other machines too, read from their Agent records, with their host in a new `HOST` column between `AGENT` and `STATE`.
  - `tern-kata message` reaches them by address or ref when kata's identity mode is on and the sender is the agent's actor or in its `message_from`.

### Changed

#### Agents

- `m` on the Attention Page messages the agent this actor started and passes over another actor's agent with the same name on the Issue.
  - Released 0.9.0 sent the message to the newest agent of that name, whose extension dropped it when another actor had started it.
- The kata skill is written against kata v0.22 and tells agents that `kata cron job edit` and `kata cron workflow edit` need a terminal, so they change a definition with `update --file`.
- The Agent card's buttons sit in two labeled rows: "New agent" (Split, Tab, Background, Team, Pause the team, and Cancel at the end) and "Selected" (Go to, Background, Message, Quick reply, Interrupt, Stop), in place of one row that wrapped onto three.
  - Forget appears in the Selected row only while the card lists an agent on another host, the only kind it acts on.

#### Issues and Pages

- The Page bar draws the Attention count as a badge after the name, not as text in it, and the compact Page bar keeps the badge.
- The Delete card also takes kata tui's confirmation, `DELETE <project>#<id>`, besides `<project>#<id>`; anything else is refused with both forms named.
- An account whose credential is limited to one Issue is no longer offered `X` (the Delete card) or the Menu's "Restore a deleted Issue", both of which kata refuses to it.
  - The Pane asks the daemon's auth capabilities when it connects and after a daemon switch, and offers both until the answer is in.

#### Jobs and worker

- A job whose workflow the worker cannot run is reported in `worker status` and the Pane with the run's own reason, `it runs workflow "<name>", which the worker does not run: <reason>`, also for a profile the job does not run with, a command step in a Project without `commands = true` and a step profile the Project cannot use.

### Removed

#### Command line

- **Breaking:** `tern-kata run` no longer takes `--as`, and a call that passes it fails with an unknown-flag error: drop `--as` from scripts that run jobs.
  - The flag never did anything: the worker never recorded who asked for a run.

### Fixed

#### Agents

- An agent for an Issue in a Project whose name starts with `--` starts instead of leaving a dead block: the Pane passes the agent wrapper its value flags as `--flag=value`.

#### Attachments

- `tern-kata docbank setup` recognises a running Docbank bound to `0.0.0.0` instead of calling its port in use by something else.
- The restart command `tern-kata docbank setup` prints for you to run shell-quotes its `KATA_HOME`, `KATA_DB` and `KATA_POSTGRES_SCHEMA` values, so a path with a space or a quote pastes as it is.
- The restart command `tern-kata docbank setup` prints works in PowerShell on Windows (`$env:KATA_HOME='…'; kata daemon restart`).
- `tern-kata docbank setup` makes Docbank's `config.toml` owner-only when it adds the API key to it, and says so.
- On Windows, `tern-kata docbank setup` (local, and `--key-file -`) stores `docbank.key` readable only by you, with no inherited access, as kata requires; kata used to refuse the file, so every attachment failed with "Docbank refused the API key" while setup reported success.
  - Running setup again rewrites a stored key file kata would refuse, on any system, and says so.
- Opening an attachment whose name is long (up to kata's 255-byte limit) no longer fails with "file name too long".
- `tern-kata docbank setup --key-file` refuses, with kata's reason, a key file kata would reject (readable by group or others, on Windows an access list that admits others or inherits access, over 64 KiB, not yours, not a regular file); it used to report success while every upload failed.
- Running `tern-kata docbank setup` again while Docbank is stopped starts it, instead of saying it is already set up.
- The Attachments tab, its count, the `U` picker and the Close card no longer list a reference kata rejects (an extra member, or a `docbank_version` that is not a UUID); opening one used to fail with a wrong reason about its name.

#### Issues and Pages

- The Delete card's reason is kept: the Pane adds it to the Issue as a `Deleted: <reason>` comment just before the delete.
  - kata's delete records no reason, and the Pane deletes nothing when that comment fails.
- Retrying a timed assignment after a refused write works: the card keeps the duration you typed instead of refusing it as not a whole number of seconds.
- Cancelling the Close card clears its validation message instead of leaving it under the list.
- The field card and sharing a Lane list refuse with "Daemon disconnected; reconnect before …" while the daemon is gone, as the other cards do, instead of ignoring enter or sending the write.
- A label list that loads late no longer clears or replaces the error the New Issue card or a field card shows.
- A Lane, filter, view or agent file that is a symlink (a dotfiles repo) is written through the link instead of being replaced by a regular file.
  - A chain of links keeps every link, and a link loop is refused naming the file.
- All Open orders its Project groups by Project name, as kata's web UI does, so `app` comes before `app 2` and `tern` before `tern-kata`.
- The Events tab words timed-assignment events as kata tui does, naming the owner and the expiry time.
- A daemon that accepts a request and never answers no longer leaves a card in Saving for good: each daemon call gives up after 30 seconds and reports that the outcome is unknown.
- A delete whose reason comment fails no longer clears the Undo history: nothing was deleted.
- A close whose answer was lost and resent no longer lets `u` undo an older, unrelated change; the Undo history is cleared instead.
- Editing an Issue body that kata stores with CRLF line endings no longer leaves a stray carriage return in it, and a body saved unedited stays as stored.
- Closing vi, vim or nano without a change no longer adds a trailing newline to a body or a blank line to a comment.
- Backspace, Delete and the arrow keys move over a whole visible character (a flag, a family emoji, an accented letter) in Drafts and text fields; they used to split it.
- The Recurrence card starts a new recurrence on the Issue's scheduled date, as documented, instead of today, so kata no longer moves that date.
- Where daylight-saving time skips midnight (Havana, Santiago), the Pane's day rolls over at the first moment of the next date; Today and the date badges used to stay on the old day.
- Every Collection reads planning dates in your local day: an Issue due tomorrow on the Board no longer shows under Today in Deadlines.
- An empty Lane in the Lane view says "This Lane is empty" instead of describing the Collection.
  - The status filter, which the Board ignores, no longer makes it say filters leave nothing.
- The Lanes card's refusals name its fields, "Days back" and "Most cards".
- Changing only a Done limit on the Lanes card no longer writes the default Lane names to `lanes.toml` or the shared list, so a later change of the default still reaches the Project.
- The Issues Page keeps its selected Issue after a visit to the Board, even when that Issue is not on the Board.
- Saving a Workflow that the Workflows search hides selects a visible row instead of leaving nothing highlighted.

#### Jobs and worker

- On Windows, a worker whose runs folder is a file instead of a folder refuses work and says why, as on Linux and macOS; it used to read the file as no runs and go on.
- Saving a job from the Job card keeps the line breaks of its per-run Issue body unless you change the Body field; it used to save the body as one line.
- Saving a notify job from the Job card keeps its overlap; it used to reset `forbid` to `allow`.
- `worker doctor` reports a quarantined run or an unreadable journal once, not once per served Project.
- A run held while a cancel was pending starts when you resume it; it used to be cancelled at launch instead.
- A `run` request made as a run settles is no longer refused with "run … is not settled".
- Retiring a Project, the pin check and resume work when the worker's state folder path contains `[`, `*` or `?`.
- A step that prints a secret it was given no longer puts it in the run's summary, the step summary, a hold's detail or the journal.
  - The worker writes values of 8 bytes or more as `***` there.
  - The run folder's own output files keep what the step printed.
- A secret read from an environment variable (`env = "GITHUB_TOKEN"`) reaches only the jobs that name it; every step of every Project used to inherit it.
- A secret's `file` may start with `~\` on Windows, as `~/` already worked.
- Issue events arriving less than 2 s apart no longer make the worker re-read a Project's cron job list on every event; the 2 s debounce applies again.
- A worker whose wall clock ran ahead and was then corrected back (a VM restore, a bad clock step) schedules again at once; it used to run nothing until the old time came back.
- Saving, archiving or restoring a job that kata stored reports success even when the read of its parent Issue that follows fails; a retry used to meet "changed meanwhile".
- `worker add`, `worker edit`, `worker upgrade` and the Worker card keep a symlinked `worker.toml` a link and write the file it points to; they used to replace the link with a plain file.
- The Job card offers only the profiles and checkouts the Project's `profiles` and `checkouts` lists allow.
  - It offers no checkout key it cannot save, and `worker doctor` warns of such a key.
- A notify job on an Issue date with a message of its own is sent by the worker; it used to be skipped as kata's reminder, so the message never arrived.
  - kata's own reminder still arrives too.
- A `[limits] max_timeout` under 2 hours with no `default_timeout` loads: the default follows it down instead of refusing the file.
- An explicit `capacity = 0`, `max_run_prompts = 0` or `max_active_runs = 0` in `worker.toml` is refused instead of silently meaning the default.

#### Daemons and Federation

- The hub picker and the hub browser say a catalog daemon with an inline `token` has a token, as the active daemon's line already did.
- A late Lane list from the daemon you just switched away from no longer replaces the new daemon's Lanes on the Board.
- When creating a token ends in an unclear answer (a 5xx, a timeout), the Pane says the token may exist and to check the Credentials Page.
- A `.kata.local.toml` `[server].url` pin shows its URL on the Federation Page and in the recovery join command, instead of "remote".
- The hub step no longer offers the Pane's own daemon, and enrollment refuses it, when the Pane reached it through a url pin or `KATA_SERVER`.
- An enrollment or leave no longer starts while a daemon switch is still connecting; the switch's answer used to drop the run's result, recovery token included.
- Hub calls find the hub's catalog entry, and send its token, when the entry's URL differs only in scheme or host case, a default port or a trailing slash.
- The spoke detail shows the embedding status (state, reason, last error, producer, recipe, artifact counts, inventory) above the Project, as kata tui does.

#### Tern window

- On Windows, the programs tern-kata runs in the background (`tern` opening a run's session tab, `git config user.name`, docbank setup, the update steps and the file opener) start without a console window, so none flashes up.
- An agent block whose command Tern leaves unset no longer stops the window plugin from relaying agent states to kata Panes, counting waiting agents or opening a hidden agent's tab.
- **Update tern-kata** from a window on another machine says the window's plugin is linked and left as it is, instead of saying nothing.

#### Command line

- fish offers `--as` only where a subcommand takes it.
- `--as` is refused where nothing reads it (the `views` forms other than `show`, and `worker upgrade`, `stop` and `edit`).
- The usage lists `--as` where it is read (`worker`, `worker init`, `worker doctor`).
- `tern-kata docbank supervised` refuses the route flags (`--home`, `--daemon`, `--db`, `--schema`, `--server`) instead of ignoring them and answering for the default kata daemon.
- `tern-kata docbank supervise on|off` says supervision was already on or off when nothing changed, instead of reporting a marker it did not remove or create.
  - When the marker file cannot be read (an error other than not existing), it reports that error instead of claiming supervision was already on.
- `tern-kata recur` starts a new recurrence on the Issue's scheduled date instead of today.
- `tern-kata recur` keeps an existing schedule's weekdays, month day and month when you change only `--every` or `--frequency`.
- The help names `VISUAL` beside `EDITOR` for Draft editing and `worker edit`, as tern-kata already reads it first.
- `tern-kata agent --ref <ref> --help` and `--version` print the help or version instead of asking for a command after `--`.
- A second `tern-kata worker` no longer prints a "serving" line before it is refused because one already runs.
- fish completes the `views add` flags only after `views add`; `views show` and `views rm` refuse them.
- A saved view's name can no longer hold a control character such as a newline or a tab, which broke the one-line-per-view list.
- `tern-kata recur` with an empty or half-formed ref (`""`, `demo#`, `#`) says `"<ref>" is not a valid issue ref`, as kata does, instead of a 404.

## [0.9.0] - 2026-11-06

### Added

#### Attachments

- `tern-kata docbank setup` makes attachments work, either on this machine or against a [Docbank](https://github.com/kenn-io/docbank) someone else runs.
  - Without `--url` it sets Docbank up on this machine: it appends a `[server]` section (`bind_addr` 127.0.0.1, a fixed `api_port` from `--port`, default 8080, a new random `api_key`) to `<DOCBANK_HOME>/config.toml`, stores the key in `<KATA_HOME>/docbank.key` and restarts Docbank.
  - It requires `docbank daemon status` to name the address before touching kata's config, and prints that Docbank reports usage unless `DOCBANK_TELEMETRY_ENABLED=0` is set in its daemon's environment.
  - An existing `[server]` with `api_port` and `api_key` is reused, and so is an existing key file, tightened to mode 0600 when others could read it. A different `--port`, a `[server]` missing one of them, a busy port, a missing `docbank`, a different `[docbank]` section or a `config.toml` symlink whose target is missing is refused before anything is written.
  - A `config.toml` that changes while setup runs is not overwritten: setup stops and asks to be run again.
  - With `--url <url> --key-file <file>` (or `--key-env <NAME>`) it points kata at a Docbank someone else runs; `--key-file -` reads the key from standard input. No flag takes the key and the command never prints it.
  - Either way it checks that Docbank answers with the key, appends a `[docbank]` section to the kata daemon's `config.toml`, and asks before restarting the kata daemon (`--yes` skips the question, `--no-restart` prints the command).
  - It finishes by checking that the kata daemon has attachments on; with `--key-env` it says that daemon reads the variable from its own environment.
  - A rerun on a finished setup says "already set up" and changes nothing; if the earlier restart was skipped, it offers the restart again.
  - `--folder` and the route flags `tern-kata agent` takes choose the vault folder and the kata daemon; plain `http://` to another machine and a remote kata daemon are refused.
- The plugin keeps a local Docbank running while Tern runs, and `tern-kata docbank supervise on|off` turns that on or off.
  - Its host half runs `docbank daemon start` when no Docbank runs, checking every 10 seconds. After a failed start it waits 1 s, then 2 s, doubling to 60 s, and logs one line per start or failed start.
  - It does so when kata's `[docbank]` url is on this machine, Docbank's `[server]` `api_port` is that port and tern-kata's config folder has no `docbank.manual`; `tern-kata docbank supervised` answers whether that holds.
  - `supervise off` creates `docbank.manual` and `on` removes it. Only the default kata daemon's Docbank is kept running; for a profile, local setup says how to keep it running.

### Changed

#### Issues and Pages

- The Page bar draws each Page's key as a keycap, like the footer's key hints: `[1] Issues  [2] Jobs  …  [6] Attention`.
  - A Lettered Page shown in the bar draws its letter (`[C] Credentials`). The current Page keeps its accent name, the compact bar still shows the keycap alone for the other Pages, and a click on an entry still presses its key.

### Fixed

#### Install and update

- `tern-kata update` no longer replaces a plugin that is newer than the binary with the binary's older release.
- On Windows, `tern-kata update` removes the old binaries it set aside also when the install folder's path holds `[`.

#### Issues and Pages

- The help sheet lists the `/` search lines of the Issues, Board, Jobs, Runs and Workflows Pages again.
- A Project title of wide characters (Chinese, Japanese, emoji) no longer pushes the Menu button off the top bar.
- A view saved and then cancelled on the View card says whether the save went through, instead of nothing.
- On Windows, saving views, Lanes, agents, `worker.toml` and other tern-kata files retries for up to a second while another program has the file open, instead of failing.

#### Jobs and worker

- The Workflows Page shows a refused workflow save or archive also when the Project changed before the answer came.
- A job whose `adapter` option has spaces around `tern-kata` runs, and one whose option is blank runs on any adapter, instead of never.
- The worker no longer crashes when a notify run's journal cannot be read while it looks up whom to tell.
- Run details of a damaged journal that lists more steps than its workflow no longer crash the worker.
- On Windows, command steps get no `KATA_` or `TERN_KATA_` variable in any letter case, and a secret can't be mapped to one.
- On Windows, `tern-kata worker edit` opens `worker.toml` in your editor also when the temporary folder's path holds `%`.
- On macOS, the worker checks a recorded agent's start time as it does on Linux, so after a crash or reboot it no longer signals another process that reused the agent's process id.

#### Daemons and Federation

- Switching to a remote daemon while kata's `config.toml` can't be read reports that error, instead of connecting through kata's own lookup with `KATA_AUTH_TOKEN`.
- A wrong value under `[tui]` in kata's `config.toml` no longer hides the daemon list: the Pane ignores it and keeps the default, as kata does.
- Pressing esc while a spoke leaves no longer hides a leave that went through: the list refreshes when it ends.
- Choosing another hub while enrolling a Project no longer keeps the actor the previous hub reported.

#### Command line

- `tern-kata agent` exits 1, not 3, when it refuses the daemon or route.
- `tern-kata recur --start` with spaces around the date picks the date's weekday or day as the default, as without spaces.
- Text printed to the terminal shows invalid UTF-8 bytes as `�`, so a stray byte can't start an escape sequence.

## [0.8.0] - 2026-11-05

### Added

#### Agents

- `m` on the Attention Page sends a message to the omp agent that raised the selected request.
  - It reaches the agent at once, through an omp extension tern-kata loads into every omp agent it starts. A waiting or idle agent starts a turn on it, a working one gets it at its next step without being stopped, and a pending `ask` or tool approval stays until you answer it.
  - Each omp agent has its own Agent address, `<actor>/<name>-<block id>`, set as its `KATA_INBOX_USER`. Only messages from you are delivered, and the agent's first message tells it to act only on those.
  - The Message card asks before replacing a message the agent has not cleared, and says why when the agent cannot receive one (exited, not omp, or started by an older tern-kata).
  - When an agent exits, the Pane clears what is left at its Agent address. Agents that load the extension run with `KATA_OMP_LIVE_INBOX=0`, so kata-omp leaves live delivery to it.
- A `kata close` run by an omp agent the Pane started, or by a worker run whose profile `command` is omp, names that agent's omp session.
  - With `[close.transcript]` enabled in kata's config the close records the session; with `agentsview_url` it also records a link to it in AgentsView.
  - Worker runs now load tern-kata's omp extension for this, also under `--no-extensions`.

#### Attachments

- The Close card for a `done` close can cite one or more of the Issue's Attachments as evidence.
  - The Events tab names a cited Attachment, marks it `[removed]` once it is unlinked and `[changed]` when the Issue now holds another version of it.
- `tern-kata migrate-attachments` moves the old attachments stored on this machine to [Docbank](https://github.com/kenn-io/docbank), deletes the local copies, and lists the ones held on other machines.
  - It leaves a file, an Issue folder or the store that is a symlink, and lists it with its reason, so it never uploads what a link points to.

#### Issues and Pages

- `/` on the Jobs, Runs and Workflows Pages searches their rows by a case-insensitive part of the row's text, as kata tui does.
  - The search shows above the list, `esc` ends it, and an empty result says so.
- Issue list rows show the Date badge of an open Issue with a scheduled date or deadline, after the title, as kata tui does.
  - A row that can't fit its whole title and the badge drops the badge.
- The Dates card and the Create card take kata's date-time forms, `YYYY-MM-DDTHH:MM[:SS]` and `YYYY-MM-DDTHH:MM:SSZ`; the preview shows the time.

#### Jobs and worker

- The Jobs Page inspector lists a job's next three runs with their time zone abbreviations.
  - It says why there are none when the job is paused, its parent is closed, it only runs when started, or its runs can't be worked out.
- `tern-kata worker status` names the installed binary's version when the running worker runs another one, and says how `tern-kata worker stop` moves it there.

#### Daemons and Federation

- `N` on the Federation Page names a spoke.
  - On the enrollment preview it sets the name the hub records with the enrollment; on a spoke, in the list or its detail, it renames it on the hub, and an empty name clears it. The name shows on the spoke's card and detail.
  - The card refuses a name that breaks kata's rule, in kata's words, before anything reaches the hub, and shows the hub's reason when it refuses a name another spoke holds.

### Changed

#### Requirements

- **Breaking:** tern-kata requires kata v0.21.0 or newer.
  - kata v0.21 upgrades its database to schema 43 on first start, which older kata binaries cannot open; kata keeps a backup from before the upgrade.
  - A PostgreSQL store needs `kata storage postgres migrate` with the daemon stopped.

#### Agents

- The kata skill is written for kata v0.21.
  - It starts, changes and stops a recurrence with `kata schedule --repeat`, moves an Issue with its open descendants, and closes with Docbank or attachment evidence.

#### Attachments

- **Breaking:** Attachments are kata's own, with their bytes in [Docbank](https://github.com/kenn-io/docbank).
  - `@` uploads a file, the Attachments tab lists each with its media type and size, and `U` unlinks one (its bytes stay in Docbank).
  - `enter` downloads one to a cache folder and opens it when it is an image, video, audio, PDF or text file; anything else is only saved, and the Pane says where.
  - The daemon needs a `[docbank]` section in kata's `config.toml`; a daemon without one says so plainly in the Pane.

#### Issues and Pages

- The Pages are numbered as in kata tui: `1` Issues, `2` Jobs, `3` Runs, `4` Workflows, `5` Board and `6` Attention.
  - `b` still toggles the Board and `T` still opens Attention.
- The Move card moves an Issue with its open descendants, as kata does.
  - The preview names the Issues that move, the **Only this Issue** switch (`o`, or a click) moves the Issue alone, and the Notice says how many Issues moved.
  - When kata refuses because of a descendant (archived, or held back for another reason), the card names it and keeps **Only this Issue** within reach; a subtree that changed during the move shows in words too.
- The Comments tab shows a discussion as a reply tree.
  - Replies nest under the comment they answer, four levels deep at most, and a reply from another Issue is a line under its target.
  - Confirm and refute show as tags, reading "(before edit)" when the evidence predates an edit of the comment.
- When an Issue's date changed elsewhere since the Dates card opened, the card writes none of your changes, refills that field with the current value and keeps your other edits; it used to ask you to close and reopen it.
  - A date that changes elsewhere during the save itself stops it there, and the card names the fields already saved.

#### Jobs and worker

- **Breaking:** an Agent profile with no `extensions` key now runs omp with `--no-extensions`, where it used to load whatever omp discovers.
  - A worker run no longer loads omp's native extension modules, ambient hook files or installed plugins such as kata-plugin. Explicit `-e`, `--hook` and `--trusted-extension` paths in its `args`, skills, rules and MCP servers still apply.
  - Add `extensions = "ambient"` under the profile to get the old behaviour back. A run already in progress when you upgrade uses the new default from its next attempt or step.
- `worker doctor` warns of kata-plugin's todo takeover only for an Agent profile that sets `extensions = "ambient"`.

#### Daemons and Federation

- Switching to a stopped local daemon on the Daemons Page starts it through kata's client, with the Pane's own environment: `KATA_DSN`, `KATA_DB` and `KATA_SERVER` are no longer removed first.
  - A switch to a remote entry still sends only that entry's own token.
- When the daemon doesn't know the Project a folder is bound to, the message names that Project, or the alias kata matched.

### Removed

#### Attachments

- `tern-kata attach` and `tern-kata detach`: use `kata docbank attachments add`, `ls`, `get` and `rm`.
- The `.kata-attachments` folder store and its pointer keys (`tern-kata.attachment.<name>`, and from 0.3 `attachment.<name>` holding `{host, path}`).
  - `tern-kata migrate-attachments` moves what they hold.

### Fixed

#### Agents

- When an agent's block starts but the Pane cannot record it, the Pane closes the block and says the agent was stopped.
  - It used to leave the agent running with no Agent badge and invite a retry that started a second one. If the block cannot be closed, the error names it.

#### Issues and Pages

- `u` shows the outcome of an undo, and takes the undone change out of the Undo history, when another change landed or the history was cleared while the undo was out.
  - Before, the answer was dropped without a word and the change stayed in the history.

#### Jobs and worker

- A cron expression whose `CRON_TZ=` or `TZ=` zone is quoted, such as `CRON_TZ="Europe/Berlin"`, is read with that zone.
  - The worker no longer sets the job aside as naming another zone than its trigger's, and the Jobs Page shows its runs.
- Supervision no longer starts a second worker for `worker.lock` to refuse, all day long, after a plugin reload or a Tern update.
  - The host half leaves the worker that is still running alone, logs one line naming it, and starts a worker within 10 seconds of its end.

#### Command line

- Fish completion offers all of `tern-kata agent`'s flags, as bash and zsh do, not only `--ref`.
- `tern-kata worker init`, `views add` and `recur` refuse a flag-like word as a flag's value (`--search --all`), as `agent` already did; `--search=--all` still passes it.

## [0.7.2] - 2026-11-02

### Fixed

#### Install and update

- **Update tern-kata** no longer reinstalls a window plugin that is already at the latest release, and no longer toasts that it was updated: it toasts "tern-kata plugin vX is up to date".

#### Issues and Pages

- The Issue detail's Owner, Priority, Labels and date badges no longer touch the badges in the rows above and below them.
- A mono badge (a priority, a date, an Issue ref, also on Board cards) no longer has larger text than the badges beside it.

## [0.7.1] - 2026-11-02

### Fixed

#### Install and update

- **Update tern-kata** updates the plugin on a Windows window machine after updating a session host on another machine. It used to fail in two ways.
  - Windows could take over half a second to start the PowerShell when the script was on its command line, which ran the plugin step past Tern's time limit; the script now goes to PowerShell on its standard input, which starts in a few milliseconds.
  - The step ran inside the plugin's own folder, which Windows won't let the install replace ("tern-kata plugin was not updated"); it now runs in your home folder.

#### Jobs and worker

- On a Windows session host, a supervised Worker no longer stops `tern-kata update` and the install scripts from reinstalling the plugin while it runs: the plugin starts it in your home folder, not in the plugin's folder.

## [0.7.0] - 2026-11-02

### Added

#### Install and update

- `tern-kata update` brings the session host to the latest release.
  - It reads `version.txt`, downloads the OS archive and checks its SHA-256 against `checksums.txt`, then swaps the running binary (on Windows the old file is renamed to `.old`, and one still held by a running Pane or Worker is renamed aside, so nothing has to be closed first).
  - It says when the binary is already up to date, never downgrades, refuses a build that is not a release with the command for its kind of install, refuses to run twice at once, and prints the new version, a reminder to reopen Panes and the skills update command; `--pause` waits for Enter after a success.
- `tern-kata update` also updates this machine's plugin and restarts a supervised Worker when idle.
  - An installed copy whose `plugin.toml` version differs is updated through `tern plugin install --force`, also when the binary is already up to date; a linked copy or a missing `tern` is only noted.
  - A supervised Worker is stopped when idle, and the plugin answers the idle stop with a fresh Worker. A Worker started by hand, or with `worker.manual`, is not stopped and is told to restart.
  - After a forced refusal (a `worker.toml` one, or a pre-flight that could not check this machine) the Worker is left running, with the steps to fix `worker.toml` (`worker upgrade` or `worker edit`), then `worker stop`.
- `tern-kata update` runs the downloaded binary's pre-flight check before swapping and refuses a release that this machine's kata daemon or `worker.toml` can't run, naming the versions or the config error.
  - `--force` prints the refusals as warnings instead.
  - A kata daemon that does not answer within 10 seconds is only a warning.
- The **Update tern-kata** palette command runs `tern-kata update --pause` in a Pane on the focused Pane's machine.
  - When that machine is not the window's and the update succeeded, it reinstalls the window machine's plugin from the same release without a terminal, then toasts "tern-kata plugin updated to vX" (or the script's last error line).
  - The startup failure toasts and the worker log now say tern-kata may be older than the plugin and name Update tern-kata or `tern-kata update`.
- The window plugin checks for a new release once a day (at window start and every 24 hours while the window stays open) and toasts once per version when one is out, naming Update tern-kata.
  - The **Turn tern-kata update checks off/on** palette command or `TERN_KATA_NO_UPDATE_CHECK` turns the check off, and a plugin linked with `tern plugin link` never checks.
- The window plugin is installed from the release, next to the binary, not from the `main` branch on GitHub.
- Window machines get a plugin-only one-liner: `TERN_KATA_PLUGIN_ONLY=1` makes `install.sh` and `install.ps1` install just the plugin.
  - There is no binary, `PATH` or skills step; the install fails when `tern` is not on `PATH` and leaves a linked copy as it is.

#### Agents

- `w` on an Issue opens the **Agent card**, with or without agents.
  - It lists the agents with state, start time and where each is; `enter` goes to one, and `b` sends one to the background.
  - `s`, `t` and `g` start a new interactive omp agent in the Issue's checkout, in a split right of the kata Pane, a tab (right of the kata Pane's tab, in that Pane's Tern session, with the plugin's window half) or the background.
  - `agent.toml` sets the actor, command and agent name for every Project or one, and a closed Issue refuses `w` with a Notice.
  - The agent runs through `tern-kata agent` (the `tern-kata` on the PATH of Tern's shell, so it must be this version) with its Issue as `KATA_REF`, so kata-plugin's todo plan hangs under that Issue, and without your `KATA_INBOX_USER`.
  - It renews its claim when it already owns the Issue, and finishes or drops its todo children before closing.
  - When it stops without closing it comments why, sets the Issue's **Work attention** to `needs-human` with its reason and labels it ready-for-human.
- The **Agent badge** on an Issue's list row, Lane row, Board card and detail shows "agent working", "agent waiting for you", "agent idle" or "agent exited", with " · N" when the Issue has several agents.
  - On the Board card and in the detail a click focuses the agent.
- A **Background agent** opens beside the Pane when you click its Agent badge in any kata Pane or focus it in the hidden "kata agents" session, as Tern's notification for an agent waiting for you does.
  - The Pane that started it moves it back into the hidden "kata agents" session when it works again after waiting for you, wherever it was opened.
- A **Background agent** ends once its Issue is closed and it is idle or has exited.
  - The Pane that started it closes its block with `tern close` and drops its entry and prompt file, unless you have it open in any kata Pane; a close that fails shows Tern's words in a Notice and leaves the entry.
  - An agent in a split or tab is closed this way only once a kata Pane has sent it to the background.
- While an agent you started waits for you, the Issue holds an **Attention request** for your Inbox address with the agent's last message, also when the Pane finds the agent already waiting.
  - It clears when no agent on the Issue waits and when the Pane quits, and a newer request someone else wrote stays.
  - The request names the agent's `agent.toml` name (by default its program, such as `omp`) as its teammate, so the Attention Page shows `actor/<name>`; an Issue holds one request for you, so the agent that waited last is the one named.
  - An agent that exits while its Issue is still open, also when you quit it with `/exit`, leaves the request "agent exited without closing <ref>" until the Issue closes, another agent on it waits or the Pane quits.

#### Issues and Pages

- Saved views: a name for a base fixed Collection or Project with the Filter card's fields and a search text, kept in `views.toml` beside `filters.toml`.
  - The Menu's Views level lists them by name after the fixed Collections and ends with **New view**, which opens the View card.
  - Opening one makes its base current with its filters applied (`@me` is the Pane's actor), and the filter line ends with "view <name>" while the Collection and filters are still the view's.
  - `f2` edits the view under the cursor, `ctrl+d` deletes it after "Delete view <name>? y/n", and a view whose Project is gone or archived says so.
  - See [Pages and the Board](docs/guide/pages-and-board.md#saved-views) and [Views from a shell](docs/guide/views.md).
- A Project can share its Lane list through kata: **Save to: The Project** on the Lanes card writes it to the Project's `tern.lanes` metadata.
  - Every tern-kata on the daemon shows it before its own `lanes.toml`, and a change from another machine reaches an open Board at once.
  - The Board and the Lanes card say whether the list in use is shared, this machine's or the default.
  - `ctrl+x` on the card stops sharing, and a Project changed since the card opened keeps your text and names the list it shares now.
  - An archived Project's Board shows its shared list, which the card can't change until the Project is restored.
- Date fields in the Dates, Create and Recurrence cards open a calendar beside the field on `ctrl+d`.
  - The arrows move it by a day or a week, `enter` or a click picks the day and `esc` closes it unchanged.
  - Typed dates, `today`, `tomorrow`, `+Nd` and `+Nw` work as before, and the card's other date is marked on the calendar.
- A right-click on an Issue row, a Lane row or a Board card opens a menu of Open, Agent…, Close, Priority…, Dates… and Move to Project, plus Reopen on a closed Issue.
  - Each item shows its key and does what that key does on that Issue.
  - On a closed Issue, Close and Agent… are disabled and say why, and `x` says the Issue is already closed instead of opening the Close card.
- Hovering an Issue reference (the Relationships line, Comment links, Links and Events rows, the detail's parent and the Blocked marker) shows a card with its ref, title, status, owner with the claim's expiry and updated time.
  - A Children row's ticket shows the same facts as a tooltip.
  - A reference that isn't loaded shows only what its link carries.
- An open Issue's **Work attention** (`work.attention` set to `needs-human` or `stuck`, by an agent, kata-plugin or anyone else) shows as "needs human" or "stuck".
  - It sits beside the Agent badge on list and Lane rows, as a badge on the Board card, and with its message as a Work attention property in the Issue detail.

#### Jobs and worker

- The worker reference explains how to back up and restore the worker's local state: what to copy, what to leave out, and what a restore on another machine means.
- A worker profile's `extensions` key (`"ambient"`, the default, `"none"` or a list of absolute paths) chooses which omp extensions its runs load.
  - `worker doctor` warns when kata-plugin's omp extension is installed and a profile still loads ambient extensions, which gives its headless runs kata-plugin's todo takeover.
- When a run succeeds but leaves its per-run Issue open, the worker also sends the Issue's owner (else its author) an **Attention request** naming the Issue, beside the comment and the `needs-review` label.

#### Tern window

- A kata Pane's icon in Tern's tab bar is kata's mark, the katakana カ, in place of the terminal icon.
  - It is tinted like the icons beside it, also in a window attached to the Pane's host from another machine.

#### Command line

- `tern-kata views` lists the fixed Collections and saved views, all without Tern and with the View card's checks and messages.
  - `views show <name>` prints the Issues as the Pane groups them (`--json` for one object per group, `@me` from `--as`).
  - `views add <name>` and `views rm <name>` save and delete a view.

### Changed

#### Requirements

- tern-kata needs Tern 0.9.9 or newer, which draws the buttons, tables, selects, calendars, menus and empty states the Pane now uses.

#### Install and update

- `install.ps1` says that new Tern tabs and Panes see the `PATH` it changed at once; only shells already open and other programs already running need restarting.

#### Issues and Pages

- The filter line under the top bar shows each active filter as a chip after a funnel ("status open", "owner me", a Relationship in the Filter card's words such as "relationship has parent"), and the muted note "default" or "view <name>" at its end, in place of the plain `status=open (default)` text.
- The help sheet (`?`) lists the global keys and the keys of the Page it is opened over, each group of keys as a card.
  - The cards are set in one to three equal-width columns as the Pane allows and balanced so the columns end close together.
  - The keys are in an accent mono column that lines up down each column, a long action wraps inside its card, and the agent key `w` sits on one short line.
  - The last line names both keys that close the sheet: "press ? or esc to return".
- The Menu's top level is short: the bound Project, **Views**, **Projects**, the Lettered Pages, Restore a deleted Issue and New Project.
  - The fixed Collections (Inbox, Today, Upcoming, Deadlines, All Open, Logbook) moved into a **Views** level, which Back, `esc` or `backspace` leave for the top with the cursor on Views.
  - The Views row names the current fixed Collection or saved view, typing still finds every Collection from the top, and an unbound directory's Menu sidebar shows the Views level.
- The Issue detail's creation line no longer says "creation: legacy", which every Issue and comment on a Project without federation carries.
  - A legacy Issue or comment shows "source: <actor> / <teammate>" only when it has a teammate or was created by someone other than its author, and no line otherwise; verified and pending lines are unchanged.
- Inbox, Upcoming and Deadlines read kata's all-open snapshot and pick their Issues in the Pane, as kata's web does, instead of the daemon's inbox, upcoming and deadlines views that kata keeps only for older web UIs.
  - They list the same Issues in the same groups; a Deadlines row's start date now reads in the Pane's time zone, as it does in every other Collection.
- The Pane is drawn in Tern's interface face (sans).
  - Issue refs, dates, counts and times stay in mono, the key line at the bottom is a key legend, and the Issue detail's properties line up in either face.
- Popup card and Menu buttons are Tern's own buttons, with their keys drawn as keycaps.
  - A card's buttons sit in a footer bar that stays in view while a tall card scrolls.
  - Its head names the card with its subject (the Issue, Collection, view or workflow) as muted text after it.
  - A destructive confirm is red, and a button whose action can't run now, such as Go to agent with no agent on the Issue, is disabled with the reason as its tooltip.
- Choice fields in Popup cards are Tern's controls: a yes/no field such as Worker Trust is a switch, a short choice such as the Filter card's Status is segmented tabs, and the others are selects.
  - `down` opens a select, typing searches a long list, and `enter` picks.
  - `left`, `right` and `space` still step a choice, a click picks, and Recurrence weekdays are unchanged.
- The Issue detail's Children is a table that sizes its columns and drops the least important ones when narrow; a click on a row still goes to that child.
- Empty Pages and lists (Attention, Runs, Jobs, Workflows, an Issue list with no Issues and the detail with nothing selected) say what is missing and what to do, with a button when one key fills them.
  - A Lane with no cards says so, and words that wait on someone use Tern's pending colour.
- The Issue detail with many comments, the Issue list and the Board draw faster.

#### Jobs and worker

- A workflow's prompt step no longer inherits kata-plugin's steering variables (`KATA_REF`, `KATA_TEAMMATE`, `KATA_INBOX_USER` and the rest) from the worker's environment: of kata's variables it keeps only those that reach and sign in to the daemon.
- A cron trigger whose expression names a `CRON_TZ=` or `TZ=` zone other than the trigger's `timezone` no longer runs in the expression's zone.
  - The worker sets the job aside with "its cron expression names zone X but the trigger's timezone is Y", shown by `worker status`, `worker doctor` and the Job card.
- A job can name its adapter in `options.adapter`.
  - The Job card has an **Adapter** field and puts `tern-kata` on new adapter jobs.
  - The worker neither schedules nor runs a job that names another adapter, listing it in `worker status`, `worker doctor` and the Jobs Page with that reason; `worker upgrade` grants such a job no secrets or command steps.
  - A job without the key runs as before.
- The Worker card lists its facts (Project, Checkout, `worker.toml`, Worker, Supervision) as an aligned grid, each value leading with its state in that state's colour, and names the checkouts `worker.toml` maps only when they differ from the Checkout row.
- The Worker card's restart and supervision-off questions list **when idle** and **now** each beside what it does to the runs in flight, and no longer say a run is held `interrupted` when none is in flight.
- `e` on the Worker card, `ctrl+e` in the Draft editor and the Workflow card, and `tern-kata worker edit` open `$VISUAL`, else `$EDITOR`, else `vi`, as kata's own TUI does.
- A Project's `capacity` defaults to 3, so one hung run no longer holds its only slot until its timeout.
  - `worker init`, `worker add` and the Worker card's Set up and Serve this Project write `capacity = 3`; a `worker.toml` that says `capacity = 1` keeps it, and one with no `capacity` line gets 3 after the upgrade.
  - Every run's contract now tells the agent that other runs may be working in its checkout, and to make a git worktree when it needs a tree of its own.
- A held run's summary in kata starts with the line `reason: <code>` and has the detail on the next, kata's convention for a machine-readable cause, instead of `<code>: <detail>` on one line.
  - The Runs Page shows `reason: <code>` on the card and a Reason line in the detail for any run whose summary leads with one, another executor's too, and for runs held by an earlier tern-kata.
  - The Jobs Page and a Workflow's inspector word such a run as `<code>: <detail>`.
- Supervision is decided by tern-kata itself: the window plugin's host half asks `tern-kata worker supervised` whether to start the worker, so update tern-kata and the window plugin together.
  - A tern-kata too old to answer leaves the worker unstarted, and the plugin logs this once per daemon with the advice to update.
- A run's detail reads its output tail in bounded memory, and the worker no longer lists every Cron job on each Issue event while an occurrence waits nor reads every run journal to admit a job that forbids overlap.

#### Tern window

- New kata Panes on Windows no longer wait for the PowerShell profile: the kata Pane, Update tern-kata and Install tern-kata's Windows choice start PowerShell with `-NoProfile`, while your own shells and other Panes still load it.
- **Open kata**, `F9` and kata links no longer fall back to a new tab when Tern can't split the focused Pane: the Tern that tern-kata now needs lets plugins split and find a remote host's Pane.
- Tern closes a kata Pane without asking only when kata's `[tui] confirm_quit = false`, as it stands when the Pane starts; with the default it still asks.

#### Command line

- `tern-kata views` words dates (`scheduled X · due Y`) and the filter summary (`status=open · owner=dana · search=x`) the way the Pane does.

### Removed

#### Issues and Pages

- A click on the top bar's Project heading no longer opens the Menu; the Menu button and `esc` from the list do.

### Fixed

#### Install and update

- `install.ps1` works in Windows PowerShell 5.1, the `powershell` the README one-liner and the palette's Install and Update commands run: it no longer stops with "You cannot call a method on a null-valued expression" before downloading anything.
- `install.ps1` no longer fails with "Cannot create a file when that file already exists" when the previous install's `tern-kata.exe.old` is still held by a running tern-kata.
  - Reinstalling on Windows works while an older tern-kata still runs, and the next run removes the leftover `tern-kata.exe.old-*` files once those processes have exited.

#### Agents

- The **Attention request** of an omp agent waiting for you says what it waits on: the question of its pending ask call, else its last message, no longer the cut-off start of a thinking block ("Thinking…\nI'm checking who owns the claim on").
  - An omp agent with no text to show gets "agent waiting for you", and an agent that is not omp keeps its last message.
- An agent started from a Pane on another daemon (by `KATA_HOME`, by `KATA_SERVER` or after a switch on the Daemons Page) runs its `kata` commands against the Pane's daemon.
  - Its `KATA_REF` Issue is claimed, commented on and closed there, and kata-plugin registers nothing on Tern's default daemon.
  - The Pane's token, the `token_env` values its `config.toml` names (each reaches only the daemon kata scopes it to) and a Postgres DSN reach the agent through private files, never the command line, and the block's own `KATA_DB`, `KATA_DSN` and `KATA_POSTGRES_SCHEMA` no longer mix with the Pane's home.
  - A switch to a local daemon that the checkout's `.kata.local.toml` pin or `active_daemon` would override, or to a remote entry without a token while `config.toml` has an `[auth]` credential, is refused with the reason in the "Cannot start an agent" Notice.
  - A Pane on the default daemon starts agents as before.
- Agent mapping (`agents.json`) changes from two Panes at once no longer lose one: a save applies on top of another Pane's save, or is refused with the reason shown on the card.
- Sending an agent back records it as a background agent even when a later move step fails, and the Notice still shows Tern's error.
- A Pane reading live agent blocks waits only until its own deadline instead of behind another read's `tern ls`.

#### Issues and Pages

- Lane list (`lanes.toml`) and Default filter (`filters.toml`) saves from two Panes at once no longer lose one: a save applies on top of another Pane's save, or is refused with the reason shown on the card.
- Popup cards draw their error, pending, warning and success lines in the theme's colours instead of the plain text colour, as do the worker notes of a Workflow's inspector.
- With Tern 0.9.8 on a high-density display, the Issue list, the detail and the other column lists no longer run past the bottom of the Pane and scroll the top bar away: each list now fills its column and scrolls inside it at any display scale or Pane height.
- Stopping a Recurrence from its card or with `tern-kata recur --stop` writes nothing when its rule, start date or time zone changed since you read it and shows the schedule as it stands.
  - A stop that got no answer says the Recurrence may have been stopped.
- A Lane list answer sent before a save no longer replaces the saved Lanes, and saving the Lane list to the Project keeps the Undo history.
- Undoing a body edit after someone else changed the body writes nothing and says why.
  - Undoing a label add or remove that someone else already changed says so; a change to another field no longer blocks either.
- `ctrl+u` on an empty Popup card field keeps the card's error.

#### Jobs and worker

- `worker doctor` no longer tells you to create `worker.toml` when the file exists but does not load, and after a warning it says nothing is missing and how many warnings it printed.
- A notify job with a zero lead, the current-owner-or-author recipient and an Issue-date trigger is skipped by the worker only when it notifies the trigger's own Issue; one that names another Issue to notify is now sent by the worker to that Issue's owner or author.
- An `execute` job on an existing Issue no longer starts while the Issue is `someday` or scheduled for later.
  - The scheduled occurrence waits without taking a slot until the Issue is ready, past its catchup grace and across worker restarts (the 7-day catchup window still applies).
  - `worker status` says why, and a manual run is refused with the reason; `deadline_on` never defers it.
- `e` on the Worker card and `ctrl+e` no longer only blink when neither `$VISUAL` nor `$EDITOR` is set, as in a Pane started by **Open kata**: they open `vi`, and with no `vi` either the card says to set one without leaving the Pane.
- Re-enabling a disabled Cron job runs nothing for the time it was off, whatever its `catchup`, with or without a worker restart in between.
- A succeeded run whose per-run Issue can't be read when the worker reports it sends its final observation and waits to comment and label until the Issue can be read, so a closed Issue no longer gets the final message comment and `needs-review`.
- During an idle stop, `worker abandon` of a Held run is accepted; `run` and `resume` are still refused while the worker stops.
- `worker resume` of a Held run whose output can't be set aside, for example because another program has it open on Windows, is refused with the reason and the run stays held as it was, instead of the new attempt overwriting that output.
- A finished turn whose `agent_end` line passes 64 MiB is recognised, live and on recovery (`no_receipt`, not `interrupted`), while a non-terminal one still is not.
  - A single write over the line limit that contains a newline is checked too.
- The Job card lists no next runs, and says why, for an existing interval job whose start point is unknown, instead of runs counted from now.

#### Command line

- A failed write of tern-kata's output (`--version`, help, completion or a subcommand's output, for example to a full disk) exits 1, not 3.

## [0.6.0] - 2026-10-26

### Added

#### Issues and Pages

- A double click on a card of the Jobs, Runs, Workflows or Attention Page opens it as Enter does: the job's inspector, the run's detail, the workflow's steps, or the request's Issue.

### Fixed

#### Attachments

- Attaching a file keeps the stored copy when kata's answer to the pointer write is lost, so the Issue never points at a deleted file.

#### Issues and Pages

- Undoing a Lane move whose second label write was refused can be retried to completion instead of reporting a conflict forever.
- Undoing a Lane move refuses when another actor moved or relabelled the card since, including a card that had no Lane before the move.
- An absolute `TZ` path such as `:/etc/localtime` gives the Pane its local date instead of UTC.
- Restore notices name an Issue of a Project the Pane's catalog does not list by its short id, not `#abcd`.
- Recurrences refuse the zone `Local`, which kata would evaluate in the daemon's zone.
  - A new recurrence, or an existing one stored as `Local`, opens on the Pane's zone (UTC when that is `Local` too), and the card and `tern-kata recur` say when saving replaces a stored `Local`.
- Relative ages read "0s ago" instead of a negative age when the daemon's clock runs ahead.
- Searching by short id resolves in the bound Project when a saved filter names a Project the catalog no longer lists.
- A change you make while the Pane is reading its list, such as moving a card, is read again once that read lands, so the card does not stay where it was when no change event follows (for example while the event stream is down).
- Issue and Children lists keep their owner column aligned for names in CJK or emoji: the columns are fixed-width boxes, so names drawn in another font no longer shift.

#### Jobs and worker

- A worker run whose agent finished its turn is no longer recorded `failed` with "no agent_end" when omp's output carries a message the worker does not read, such as a late LSP diagnostic: the worker now reads the turn's end and final message past it.
- A run that finished while the worker was stopped is held `no_receipt`, not `interrupted`, when its output passed 8 MiB: the saved `output.jsonl` keeps omp's `agent_end` line past the cap.
- A long run whose agent finished its turn is no longer recorded `failed` with "no agent_end" when omp's final `agent_end` line passes 8 MiB; lines up to 64 MiB are read.
- A run journal the worker cannot read for a passing reason, such as too many open files, is no longer quarantined for good; only a journal that does not decode is.
- While a run journal cannot be read, the worker keeps serving the other runs, and a Project whose runs are not all recovered admits nothing until they are, so it never runs past its capacity.
  - `worker status` and `worker doctor` name the unreadable run and say how to clear it.
- A run whose agent's last message cannot be read is recorded `failed` with no stop reason instead of taking an earlier turn's result.
- A run or command step that exits 0 while a process it started in the background still holds its output is recorded by its real exit status, not `failed` with "exited with status -1".
- A run's final report no longer counts as delivered when kata already holds the same status with another summary; the run is left for inspection instead.
- A run's Stderr in the Pane shows the end of a long stderr as plain text, for prompt jobs and concluded workflow steps alike, instead of text from its first 64 KiB.
  - A retried step shows its current attempt's stderr, not the previous one's.
- `worker resume` renews the Project's lease first and refuses when another machine has taken the Project over, instead of starting the agent on a lease that may be gone.
- Saving a new adapter job again after its first answer was lost reports it created, not changed.
- A Workflow conflict whose current version another actor archived offers only Discard Draft, in the card and its key hints; Overwrite would have silently restored it.
- A Workflow conflict shows its choices above the two texts, so they stay visible in a short window, and an archive or restore conflict keeps the selection at its row.
- A foreground `tern-kata worker` stopped by ctrl+c or a signal exits with 128 plus the signal number instead of 0.

#### Daemons and Federation

- A workspace pinned to a daemon in `.kata.local.toml` is labelled with that daemon and marked Current on the Daemons page, and federation enrolment uses its credentials, not the active daemon's.
  - The Pane reads the pin by kata's rules: within the workspace, not when git tracks it, and a `url` pin with no catalog credentials.
- Switching daemons or loading a Project no longer hangs when the daemon answers but stalls reading its instance; it gives up after the connect deadline.

#### Tern window

- The Pane ends cleanly when it is told to stop while it is still connecting or while an editor it opened is running.

#### Command line

- A lone `--` ends tern-kata's own flags: what follows, such as `--issue`, goes to kata's TUI as plain arguments; `--issue` together with another argument for kata's TUI is refused, as it takes one.
- `-h`, `--help` and `--version` given as a flag's value, as in `tern-kata worker init --command -h`, are taken as that value instead of printing help.

## [0.5.0] - 2026-10-25

### Added

#### Jobs and worker

- `tern-kata worker status --json` prints the worker's status as JSON for scripts, in the shape the worker's control socket answers it.
- `tern-kata worker upgrade` gives the jobs you have today what they had before secrets and command steps became per-Project.
  - For each `[[projects]]` table without `secrets` or `commands`, it adds the secrets its jobs use and `commands = true` when one of its workflows runs a command step, leaving every other line as it was.
  - A key you already wrote stays; what the jobs need beyond it is printed.
  - `worker doctor` suggests it when a job is set aside for either reason.

#### Command line

- `tern-kata completion bash|zsh|fish` prints a shell completion script for the subcommands, the worker forms and their flags: `source <(tern-kata completion bash)` (or `zsh`), or `tern-kata completion fish | source`.

### Changed

#### Attachments

- Attaching and detaching refuse an Issue uid from kata that is not a ULID, so a daemon's answer cannot point the Attachment store outside its folder.

#### Issues and Pages

- The Pane responds faster in large Projects.
  - Moving the selection in the list, the Issue detail or the Board reuses the rows already worked out instead of rebuilding them on every key, and a live refresh builds them once.
  - The Jobs Page counts each cron job's "about N Issues a day" warning once per job revision when the jobs are read, instead of on every key, which kept it slow with a job that fires every minute.
  - The Collection and Issue detail reads from a local daemon over its Unix socket now arrive uncompressed, so neither the daemon nor the Pane spends time on gzip for each refresh.

#### Jobs and worker

- A worker serving several Projects keeps each one's secrets to itself: a Project's jobs may use only the `[secrets]` names its `[[projects]]` table lists in `secrets = [...]`, and an empty or missing list allows none.
  - A job naming an unlisted secret is set aside, and is held `secret_unavailable` if run anyway.
  - Run `tern-kata worker upgrade` once to list the secrets your jobs use today.
- Workflow command steps (`sh -c`) run only for a Project with `commands = true` in `worker.toml`; without it, a job whose workflow has a command step is set aside with that reason.
  - `tern-kata worker upgrade` adds the switch where a workflow needs it.
- The worker writes an Issue's title into the agent's prompt as one line, so a title with line breaks cannot pass for another section of the prompt.
- The worker's control socket answers only its own user.
  - The socket is mode 0600, the state folder (followed through a symlink) is narrowed to 0700 when open to others and refused when it is someone else's, and on Linux and macOS a connection from another user is closed.
  - A run or Project uid that is not a ULID is refused before it names a file.

#### Daemons and Federation

- The live event stream fails, and reconnects, on a line or an event over 1 MiB, instead of holding however much a daemon sends.
- Leaving a federated Project sends the hub's token over plain HTTP only when your own catalog entry for the hub sets `allow_insecure`; the binding's flag, which the spoke's daemon reports, no longer counts.

#### Command line

- A command line tern-kata refuses exits 2, as Unix tools do: a subcommand's usage error (a missing ref, an unknown flag) no longer exits 1, and the Pane's own refusals no longer exit 3.
  - A subcommand that fails while running still exits 1.
- Inside Tern, `tern-kata` refuses arguments only `kata tui` takes, naming them, instead of opening the Pane as if they weren't there; outside Tern they still go to `kata tui`.
- Ctrl+c, a terminate or a hangup stops a subcommand cleanly and it exits 128 plus the signal's number (130 for ctrl+c); a second one ends it at once.
  - A terminate or hangup closes the Pane cleanly, and the foreground worker stops on a hangup as on ctrl+c.
- After a lone `--`, `--help` and `--version` are names, not flags, so `tern-kata attach <ref> -- --help` attaches a file called `--help`.
- Subcommands and the foreground worker show control characters in text from kata (titles, attachment names, a daemon's error message) as `�`, so an escape sequence in it cannot reach the terminal.

## [0.4.0] - 2026-10-25

### Added

#### Agents

- The Page bar gains an Attention Page (`6`) listing every request kata holds for your Inbox address.
  - It covers `KATA_INBOX_USER`, else the actor the Pane writes as, in every Project on the daemon, newest first.
  - A row names `project#id`, the title, who asked (`actor` or `actor/teammate`), a tag (request, reply kind or broadcast), the comment a request names (`c:abc123`) and the first line of the message.
  - The selected row shows the whole message, and the header reads "for dangerboi · 3 requests".
  - A request kata would not read is counted as skipped, a failed read keeps the rows, and an address kata would refuse shows why.
  - Enter opens the Issue on the Issues Page, in any Project; `ctrl+r` reads again.
- `c` on the Attention Page clears the selected request, guarded on the value the Page showed.
  - A request rewritten meanwhile is kept, with "The request changed meanwhile; nothing was cleared" and the new request shown, and the row leaves the list on success.
- The Page bar's Attention entry shows how many requests wait and stays current from any Page.
  - It reads "Attention 3", plain at zero.
  - The Pane reads the requests again after it connects and on every Issue or Project event of the daemon, at most one read in flight and one after it.
- Enter on an Attention request that names a comment opens the Issue on its Comments tab with that comment under the cursor, so `R` answers it and kata clears the request.
  - A reply notice opens on the Reply, and a comment that is gone opens on the first comment.
- The kata skill covers kata v0.20.
  - It covers reply requests (`notify --re`), `wait --until reply`, broadcasts (`notify --broadcast`) and repeatable close evidence (`--commit`, `--pr`, `--test`), and no longer carries the v0.19 workarounds.

#### Issues and Pages

- `M` in the list, on the Board, in the Lane view and in the Issue detail opens the Move card, which moves the selected Issue to another Project through kata's move action, as kata web does.
  - The card lists the Collection snapshot's Projects, without the Issue's own and the archived ones, and filters them as you type.
  - `enter` on one previews the move with kata's dry run, and `enter` again moves it, guarded on the revision the card opened with. kata names the Project it moves to, not the new short id, which it assigns only on moving, or shows its refusal, such as "moves are unsupported for federated Projects".
  - When the Issue changed meanwhile the card stays open and offers a fresh preview.
  - A Notice names the new `project#id` as a link that opens the Issue, the selection goes to the neighbouring row once the Collection no longer shows it, and the move clears the undo history.
  - The help sheet and the footer list `M`.
- `X` in the list, on the Board, in the Lane view and in the Issue detail opens the Delete card, which soft-deletes the selected Issue through kata's delete action, as the CLI does.
  - The card names the Issue's `project#id` and title, says a deleted Issue can be restored, and sends the delete with kata's confirmation (`DELETE <project>#<id>`) and an optional reason only once the typed `project#id` matches.
  - kata's refusals show on the card, and purge is not offered.
  - A delete enters the undo history, so `u` right after restores the Issue (refused as "already restored" when kata no longer holds it deleted).
  - The Menu's "Restore a deleted Issue" takes a short id, `project#id` or ULID, reads that Issue with deleted Issues included, shows its title and that it is deleted, and restores it on `enter`.
  - The help sheet lists `X`.
- `u` in the list, on the Board, in the Lane view and in the Issue detail undoes the newest change the Pane made, as in kata tui.
  - It undoes a close, reopen (opening the Close card when kata requires evidence), owner, priority, label, body edit, added link, Lane Move or Dates card change, up to the last 20, newest first, after kata tui's checks ("daemon instance changed", "issue owner changed since the action", "issue dates changed since the action" and the rest).
  - Creating an Issue, a comment or Reply, a timed assignment, a Recurrence change or stop, attaching or detaching a file and an unknown outcome clear the history, and `u` then says "nothing to undo: <reason>".
- `q` outside text fields asks "Quit tern-kata? y/n", as in kata tui.
  - `y` quits, `n` or `esc` stays, and `ctrl+c` quits at once.
  - `q` typed into search or a Popup card stays text, and kata's `[tui] confirm_quit = false` makes `q` quit at once.
- kata tui's other keys work too, and the help sheet lists them.
  - `ctrl+j`/`ctrl+k` change Issue detail tabs, and backspace goes back where `esc` does outside text fields.
  - `ctrl+alt+<`/`ctrl+alt+>` go to the first and last row.
  - `!` then `0`-`4` or `-` sets or clears the priority at once (any other key closes the field and is handled as usual).
  - `T` opens the Attention Page from any Page and the Menu.
- `]` and `[` on a comment in the Issue detail's Comments tab step through its Comment links, as in kata tui.
  - The links are the comment it answers, then the Replies to it on any Issue.
  - The chosen link wraps around and is marked on the comment ("link 2/3: fay refutes in #bbbb"), and `enter` jumps to it, across Issues and Projects, landing on that comment; a comment without links keeps `enter` as it was.
  - The help sheet and the detail footer list both keys.
- The Issue detail shows kata tui's creation line for the Issue (under its properties) and for each comment: "creation: verified · accountable: alice · source: agent / bot".
  - The state reads verified, pending or legacy (an unknown state reads legacy).
  - "accountable" shows only when verified and set, and "source" is the source actor or the author with " / <teammate>" when there is one.
  - Nothing is shown when kata returns no verification state.
- The Close card takes kata's two other evidence types, "Reviewed paths, comma-separated" and "External account", sent as kata's typed evidence.
  - Either satisfies a done close, and reviewed paths may also accompany an audit-no-change rationale.
  - An empty value is not sent and a value of only commas is refused.
  - Activity names them ("reviewed-paths src/a.go, src/b.go", "external alice").
- `t` in the Issue detail gives the Issue a timed assignment, as in kata tui.
  - The field "Assignment duration for #id (1m..24h, e.g. 1h)" takes a Go duration of whole seconds from 1m to 24h and refuses anything else with kata tui's wording, then claims the Issue for your actor for that long.
  - The owner and expiry show after the reload.
  - The help sheet and the detail footer list it.
- `b` in the Issue detail adds a Blocking link and `l` a related link to the Issue you name (a short id, `#id` or `project#id`), as in kata tui.
  - The link is worded by the direction kata records ("This Issue blocks"), and kata's refusal (an Issue to itself, an archived Project, scope) shows under the field.
  - `b` still toggles the Board on the Board and in the Lane view.
  - The help sheet and the detail footer list both keys.
- `o` in the nested Issue list switches siblings between creation order and blocking order, as in kata tui.
  - Blockers come first in blocking order; creation order breaks ties and cycles.
  - It says "graph order: topological" or "graph order: temporal".
  - The choice lasts for the Pane and is not saved; the help sheet and the list footer list it, and `o` on the Runs Page still opens the session.
- Activity names who was asked, told or cleared.
  - A notification request reads "asked bob: <message>", the notice a Reply left "told bob about a confirm" (reply, confirm, refute or supersede), and a cleared request "cleared bob's request".
  - A request sent to several people reads as one line naming three of them and counting the rest.
  - A metadata change that mixes notifications with other keys names each recipient instead of the encoded key.
  - When kata reaches an Issue's scheduled date, Activity says "reached the scheduled date <date>".
- A per-Project default filter: `ctrl+d` in the Filter card saves the card's values (never search text) as the default of the Project the Pane's folder is bound to, and applies them.
  - The default is kept in `filters.toml` beside `lanes.toml`.
  - A Pane starts with its Project's default already applied, the filter line ends with "(default)" while the active filters equal it, and `c` clears them for that Pane only.
  - An empty card removes the default; an unreadable file starts the Pane unfiltered with a Notice and is never overwritten.
- The top bar has a Page bar, "1 Issues  2 Board  3 Jobs  4 Runs  5 Workflows  6 Attention".
  - The digits or a click switch Pages.
  - A Lettered Page (Credentials `C`, Federation `F`, Daemons `D`) is drawn there only while it is shown, `b` still toggles between Issues and the Board, and each Page keeps its selection while another is shown (the Runs Page also its filter and the older runs it read).
  - The Board Page is what Board mode was. It shows the Pane's Project, the Project Collection if one is current, else the workspace's Binding (from Inbox or another fixed Collection in a bound workspace it switches to that Project), and with neither it says so and opens the Menu's Projects list.
- `b` in a Project Collection switches the list to a Board.
  - It has a column for No lane (open Issues with none of the Lane labels, even one labelled only `bug`), one per Lane (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, each with its card count) and Done (Issues closed in the last 14 days, at most 20, newest closed first; the header reads "Done 20 of 192" when more qualify).
  - Each Lane header is a badge in its own theme tone (No lane muted, `needs-triage` warning, `needs-info` error, `ready-for-agent` info, `ready-for-human` user, Done success; custom Lanes take the other tones in turn).
  - A card shows its short id as a badge in its Lane's tone, then its priority as a badge (`P0` error, `P1` warning, `P2` info, other priorities muted; none without a priority, kept on Done cards), its title over at most two lines (muted on a Done card; a recurring Issue's starts with "↻ ", as in the list) and its labels that aren't Lane labels as info badges.
  - An Issue with several Lane labels shows once, in the first Lane, with "also: …", and a Done card says which Lane `r` reopens it into.
  - The selected card shows its full title, its owner as a user badge and every label.
  - `↑`/`↓`/`j`/`k` move within a Lane, `←`/`→` across Lanes (skipping empty ones), a click selects a card, and the Issue keys, `x`, `r`, the filters and the live refresh work as in the list.
  - The Board and its Lane view ignore the status filter, which stays set for the Issues Page: the Board's Filter card has no Status row and keeps its value, the filter line leaves it out and `s` is not bound there.
  - `b` again returns to the list with the same Issue selected, and `b` with no Project to show says the Board needs one and opens the Menu's Projects list.
  - The Lanes share the Pane's width, from 140 columns up, with card text wrapping to fit, and each Lane's cards scroll inside a list that fills the Lane down to the footer, sized from the Pane's rows, so the top bar stays in view.
  - The footer lists `+`, `-`, `a` and `A` for the selected card on the Board and in the Lane view.
  - An open card with a deadline or scheduled date shows one Date badge after its priority badge, for the most pressing date ("overdue 2d" error, "due today" warning, "scheduled 3d ago" warning, "scheduled today" accent, "due tomorrow" warning, "due 10-24" and "scheduled 10-28" muted; another year reads YYYY-MM-DD).
  - The selected card shows a Dates line ("scheduled 2026-10-28 · due 2026-11-02"); both read dates as the Today, Upcoming and Deadlines Collections do and move on at local midnight.
- `>` and `<` on the Board move the selected card one Lane right or left among No lane and the Lanes.
  - The target label is added first, then the other Lane labels are removed, so a failure leaves the Issue in two Lanes, never none; an Issue with two Lane labels ends with one.
  - The card shows in its new Lane at once, a failure leaves a Notice with the daemon's reason, and a Move is refused while the daemon is disconnected.
- An open Board card that an open Issue blocks shows a "blocked by 8gm4" line in the warning tone, on every card whether selected or not.
  - It lists every open blocker (qualified `project#id` outside the Project, cut to three and "+N"), counts blockers the Board doesn't draw, and never shows on Done cards or once the blockers are closed.
- Selecting a Board card highlights the cards related to it.
  - Each gets a badge beside its short id (`parent`, `child`, `blocks this`, `blocked by this`, `related`, as seen from the selected card) and a ring in the Relationship's tone (accent, info, error, warning, neutral).
  - Several Relationships show every tag, and the ring follows blocks this, blocked by this, parent, child, related.
  - The selected card keeps its ring, Done cards stay muted, and the Lane view shows no highlight.
- The selected Board card shows a Relationships line.
  - It lists its parent, its child count ("6 children, 2 open"), the open Issues it blocks, its open blockers and its related Issues, with empty parts left out and ids qualified outside the Project and cut to three and "+N".
  - Each id is clickable and selects that Issue's card, revealing it in its Lane; an Issue the Board doesn't draw opens in the detail beside the Lane view, and Esc goes back to the card.
  - `^` on the Board or in the Lane view selects the parent's card the same way, and leaves "<id> has no parent." without one. The help sheet's Board group lists `^`.
- Enter or a double-click on a Board card opens its Lane view.
  - It shows that Lane's Issues as a full-width list under a Lane header, with the Issue detail beside it at 140 columns and wider.
  - It has the list's keys; `←`/`→` switch Lanes, `<` and `>` Move the card and select the next card in the Lane, and Esc returns to the Board with the card kept.
- A Pane under 140 columns opens the Board Page in the Lane view, on the selected Issue's Lane, so `B` and the Move keys work there too.
- `B` on the Board or in the Lane view opens the Lanes card, a wide card with a Lane list section and a Done section.
  - The Lane list section holds the Project's Lane list as comma-separated names, with its help under it.
  - The Done section has "Days back" and "Most cards", with the defaults 14 and 20 as placeholders; `tab` moves between fields; blank restores the default 14 and 20, and anything but a positive whole number, at most 3650 days and 500 cards, is refused naming the field.
  - `enter` saves it to the Lane list file and the Board's columns change, and the card stays open, locked, until the save answers: it closes on success, or shows the reason with your text kept; `esc` cancels.
  - Names are tidied to labels (`In review` reads `in-review`), and an empty name, a name over 64 characters or a duplicate is refused with a message naming the entry. An empty field restores the default list.
  - A muted "Not Lanes yet" line under the Lane list names the labels on loaded Issues that aren't Lanes.
  - `B` waits, with a Notice, until the saved list has loaded, and opens nothing, with the file's error as the Notice, while the Lane list file is unreadable.
  - Saving never changes a label in kata.
- The Board's Lanes come from the Project's table in `lanes.toml` under tern-kata's folder of the user config directory.
  - It takes optional `done_days` and `done_cards` beside the labels, read each time the Board turns on or the Project changes; a done_days above 3650 or done_cards above 500 counts as unset.
  - A missing file or Project gives the default Lanes, and an unreadable one gives the default plus a Notice and is never overwritten.
- `d` on the selected Issue (list, Board, Lane view, Issue detail) opens the Dates card, with Scheduled and Deadline fields.
  - The fields are prefilled and take `YYYY-MM-DD`, `today`, `tomorrow`, `+Nd` and `+Nw` against the Pane calendar's date with a muted weekday preview; blank clears and anything else is refused naming the field.
  - Saving writes the changed dates only to the Issue's `scheduled_on` and `deadline_on` metadata, each guarded on the value the card opened with, so a date changed elsewhere is reported and not overwritten.
  - A date kata holds with a time is left alone unless edited.
- The Create card (`n`, `N`) has Scheduled and Deadline fields after Priority.
  - They take the same `YYYY-MM-DD`, `today`, `tomorrow`, `+Nd` and `+Nw` input with a muted weekday preview as the Dates card; an invalid date is refused naming the field and nothing is created.
  - The dates are sent in the one create request as the Issue's `scheduled_on` and `deadline_on` metadata, and none when the fields are blank.
- Every single-line text field has a movable caret.
  - The fields are Create, Close, Recurrence, New Project, the single-field forms, the Lanes card, the Dates card, the Filter form, the Menu filter and Search.
  - `←`/`→` move it a character, `Home`/`End` or `ctrl+a`/`ctrl+e` to the ends; typed and pasted text goes in at the caret, Backspace deletes before it, Delete after it, `ctrl+u` clears the field.
  - The Menu keeps `Home`/`End` for its entries (`ctrl+a`/`ctrl+e` move the caret), and the Filter and Recurrence cards keep `←`/`→` for their choice fields.

#### Jobs and worker

- Cron expressions read as kata v0.20 reads them, for the Jobs Page, the Job card, Backfill and the Worker alike.
  - `7` is Sunday, hour ranges may wrap (`22-2`), weekday steps work (`5/2`), a step as large as its span (`*/60`, `*/24`) and `@every 0s` are refused, and a time that does not exist on a spring-forward day runs later that day.
  - When both day fields are restricted a day matching either one runs.
  - Schedules without a phrase read "cron <expression>", and a stored job v0.20 refuses reads as unschedulable.
- The Workflow card and the Workflows Page say what this machine's Worker would refuse.
  - Under the text of a Workflow kata accepts, and in the inspector of each stored Workflow, a note names the refusals (`options.on_fail`, `options.on_failure: "park"`, a profile on a command step, a prompt budget over `max_run_prompts`) and why, or says the Worker would run it.
  - The note never stops a save; when `worker.toml` is missing or cannot be read it says the prompt budget could not be checked and why.
  - While you type, text kata would refuse shows kata's problem in the card instead of the note.
- `worker status` names why a run on Windows keeps its slot when its Job Object cannot be checked.
  - The resume and abandon refusals and the hold say the group "cannot be checked" with the cause, not that the process is still present.
  - The worker logs it once per cause and frees the slot as soon as a later check succeeds.
- `tern-kata worker edit` and `e` on the Worker card edit `worker.toml`.
  - The command opens `$VISUAL`, else `$EDITOR`; the card opens `$EDITOR`.
  - The text must pass the same strict check the worker applies at start before it replaces the file; a refusal reopens the editor with the problem as a comment at the top (the card names it and keeps your text).
  - An unchanged or empty result cancels (line endings alone are no change).
  - A file that changed while you edited is refused and your edit is kept (the command names the file holding it; the card keeps the text and reads the file again).
  - After a write the command says whether a worker runs and that `tern-kata worker stop` makes it reload, while the card offers its restart choice.
- `s` on the Worker card turns the plugin's supervision of the worker off or on.
  - Off creates `worker.manual` beside `worker.toml`, and with a worker running asks whether to stop it when idle or now, naming the runs in flight.
  - On removes the marker and says the plugin starts the worker within 10 seconds.
  - The card and the Jobs Page banner show whether supervision is off.
- `W` on the Jobs Page (list or inspector) opens the Worker card for the Project the Pane's folder is bound to.
  - It shows whether this machine's `worker.toml` exists, loads (or why not) and lists the Project with its checkout, whether a worker runs (process id, executor, runs in flight) and whether the plugin supervises it or `worker.manual` turned that off.
  - With no file it sets the worker up (executor, actor, command, model and thinking), prefilled as `tern-kata worker init` would except the Command field, which starts blank and shows the default command as a placeholder; a blank field is saved as the default, and a typed value, even the default's own text, is saved as typed.
  - With a file that does not list the Project it serves the Project.
  - Both need the trust choice set to yes, show the checkout and the trust note, and write through the same checked write as the commands, naming the field of a refusal and keeping the input.
  - After a save with a worker running it asks whether to restart it when idle or now (naming the runs in flight) and sends the worker its stop request; with none running it says the plugin starts one.
  - The Jobs Page banner now says per state (no file, file does not load, Project not listed, no worker running, worker.manual) what is missing and points at `W`.
- `tern-kata worker stop` stops the running worker.
  - By default it refuses new work (scheduled occurrences, `run` requests and resumes) with "the worker is stopping", lets the runs in flight finish and report, then exits 0.
  - `--now` ends it at once and holds the runs it interrupts `interrupted` and resumable.
  - `worker status` says it is stopping and how many runs it waits for, and the command says whether the plugin starts a fresh worker.
  - A change to `worker.toml` takes effect by stopping the worker so the plugin starts a new one.
- `tern-kata worker init` takes `--executor`, `--actor`, `--command`, `--model` and `--thinking` to set those values in the starter `worker.toml`.
  - One left out keeps today's value, and a value the worker's loader refuses is named and nothing is written.
- `tern-kata worker init` writes a starter `worker.toml` for the Project bound to the current directory, and `tern-kata worker add` adds another Project to it.
  - The starter has that checkout and the `omp` default profile.
  - `tern-kata worker add`, run in another bound checkout, adds that Project and its checkout to the existing file leaving every other line unchanged.
  - Both check the result with the worker's own loader before writing it and refuse an unbound directory.
- The worker runs agents and workflow command steps on Windows too.
  - Each run's processes join their own Job Object before they run, which proves them gone after the run and ends them if the worker dies, as the process group and parent-death signal do on Linux.
  - Command steps need `sh` on the worker's `PATH` (Git for Windows' `bin` folder).
- The worker checks its route to each Project and admits and reports nothing for a Project until a failed check passes again.
  - It checks cron capabilities, Project uid and daemon instance when its event stream reconnects, before each admission and report and every 5 minutes.
  - It pins the daemon instance and authenticated actor with the Project and serves no Project whose pin cannot be saved.
  - It makes at most four kata calls at once (60 seconds each, reads tried up to three times), starts two Projects at a time, and at start delivers the saved reports of and releases its lease on a Project removed from `worker.toml`.
  - A final observation is never sent over a newer observation by someone else (the run is marked as needing inspection in `worker status` and `worker doctor`).
  - A notify run and a held run's inbox request to the Issue's owner or author are worked out once and journaled before they are sent, and an all-command workflow on an existing Issue leaves no comment.
  - `worker status`, `worker doctor` and the Jobs Page list each job the worker sets aside with its reason and warn of a per-run Issue job that creates more than 24 Issues a day.
  - A secret may not alias kata's own credential or be a file owned by someone else.
- The worker's settling and cleanup rules changed.
  - `tern-kata worker abandon` also stops a running run (SIGTERM to its process group, SIGKILL after 10 seconds, then recorded `cancelled`).
  - It records a run kata shows running but this machine has no journal of as `unknown` ("local state lost", with an Issue comment) and acknowledges a quarantined journal (its folder stays and keeps its veto; `worker doctor` names the command and stops flagging it).
  - Like `run` and `resume`, it is refused while another worker owns the Project's lease.
  - `tern-kata run` and `R` read the Project's jobs again first and refuse when they cannot.
  - A notify job on a closed Issue still notifies.
  - Two requests for a job that forbids overlap, or two resumes of one hold, admit one.
  - A workflow run's time limit starts when it is prepared (a resume's when it is accepted), tokens are summed across retries and resumes, a client that sends nothing no longer delays the worker's stop, and settled, fully reported runs older than 14 days are removed daily.
- The Pane shows this machine's worker.
  - The Jobs Page says whether it runs and serves the Project (no worker, not served, admitting nothing and why, or its slots in use).
  - `R` asks it to run the selected adapter job now under the usual lease, overlap and capacity rules, refusing with the reason on a recurring-child job, an archived job, without a worker or for a Project it does not serve.
  - On the Runs Page a run of this machine's worker shows its local state: a `held` badge with the reason on its card, and in its detail why it is held and whether `u` would work, its steps, the tail of the agent's output and its omp session. While a run runs the page follows it every 2 seconds.
  - `o` opens a finished or held run's omp session in a new Tern tab (`tern new tab --cwd <checkout> -- omp --resume <session> --session-dir <folder>`), and `u` resumes and `A` abandons a held run through the worker's control socket, with refusals shown.
  - Runs of other executors show what kata holds. The help sheet lists the keys.
- The worker runs workflow jobs.
  - An `execute` job whose action names a workflow runs its steps one at a time in dependency order, a prompt step as one fresh headless omp process like a prompt job and a command step through `sh -c` in the job's checkout as the worker's user (output kept as its first 1 MiB and last 256 KiB), each retried up to its `retries` after a certain failure.
  - kata records one run for the workflow with every step's result in its summary, a step that fails after its retries fails the run and skips the steps that depend on it, and a timeout is shared by all steps.
  - The journal covers steps, so a crash mid-workflow holds the run at the uncertain step and `tern-kata worker resume` continues from it (a held command step runs its command again); `run-detail` lists every step.
  - Workflows with `options.on_fail` loops, `on_failure: "park"`, a mismatched profile or more prompts than `max_run_prompts` are refused with the reason.
- A run whose output log cannot be written or opened settles as its process ended, and `worker status` and the run detail say "output not recorded" with the reason.
- Reopening a parent (`r`), resuming a recurring-child job (`p`) and restoring one (`x` on an archived job) first open the Backfill card when the job's catch-up is every missed run and runs were missed.
  - It counts the child Issues that kata's daemon would create at once, job by job, and offers to create them, to switch the job to `latest` and go on (a Guarded write of the catch-up before the reopen, resume or restore), or to cancel and change nothing.
  - Nothing is asked when nothing was missed, the job catches up with `latest` or `skip`, or it would stay paused anyway.
- The worker fires `issue-scheduled` and `issue-deadline` jobs on the Issue's own planning date.
  - The date is read from kata as an instant (the Issue's time zone, else the recurrence's, else the daemon default, else UTC), a deadline `lead_seconds` earlier.
  - A job fires once per date value; when the Issue's date changes the worker follows its events and waits for the new instant instead.
  - A date set or moved into the past after the job was first seen (also after it was cleared) is treated like any missed occurrence under the job's `catchup`.
  - An `execute` job on an Issue date runs its prompt as any prompt job does.
  - The worker also delivers adapter `notify` jobs on an existing Issue, on any trigger: it puts the inbox request with the job's message (the Issue's id and title when blank) in the recipient's inbox, resolving `current-owner-or-author` from the Issue when it sends, and records a succeeded or failed run with no agent started.
  - A zero-lead `current-owner-or-author` notification on an Issue date stays with kata's own date sweeper.
- The worker runs agent prompt jobs on their schedule.
  - A `cron` trigger (five fields or descriptors such as `@daily`, in the trigger's time zone, read by kata's own parser), an `interval` or `@every` one (counted from the job's creation) and a `once` instant fire without a request, while `manual` jobs still run only on `tern-kata run`.
  - `overlap: forbid` holds a job's next occurrences until its earlier run has settled, `allow` starts them as slots free, and occurrences beyond the Project's capacity queue and start oldest first (`worker status` shows the next run and the queue).
  - After downtime or a pause, `catchup` `all` runs every missed occurrence in order, `latest` only the newest, and `skip` only the newest within `grace_seconds`; at most 7 days and 100 occurrences are kept per job, and the oldest overflow is dropped and logged.
  - A run over `timeout_seconds` is stopped and failed with "timed out".
  - Editing, disabling or re-enabling a job in kata changes its schedule within about a second, without restarting the worker, and a changed definition drops the occurrences still waiting.
  - A per-run Issue gets its `scheduled_offset_seconds` and `deadline_offset_seconds` as its Scheduled and Deadline dates, counted from the occurrence.
- `tern-kata worker` runs kata's agent prompt jobs on your machine with no Tern window open.
  - From `worker.toml` (executor label, served Projects with capacity, checkouts, Agent profiles, secret sources, limits) it runs each job's prompt through headless `omp` in the job's checkout, creates the run's Issue (or comments on the job's existing one), and records the run in kata as running, then succeeded or failed with the agent's final message and token counts.
  - The agent is told its Issue and to comment and close it with evidence; an Issue left open gets the final message as a comment and the `needs-review` label.
  - A run over its timeout is stopped and failed.
  - Native jobs and Projects not listed in `worker.toml` never run, a second worker on the machine is refused, and a Project whose lease another worker holds admits nothing.
  - A run whose agent may have started when the worker stopped is held as unknown, never sent again.
  - Anyone who can write jobs in a listed Project can run prompts and commands on your machine; see the README.
- A worker that is stopped or killed and started again on the same state folder never sends a run's prompt twice.
  - Each run's journal is saved before every step, and a run whose agent may have started and whose outcome the worker cannot prove becomes a Held run.
  - A Held run is recorded `unknown` in kata with the reason first in its summary and a comment on its Issue (`launch_unproven`, `interrupted`, `no_receipt`, `group_unproven`, `agent_login`, `agent_quota`, and the nothing-started reasons), with its job's overlap gate closed until you settle it.
  - `tern-kata worker resume <run-uid>` continues it as a new headless omp attempt on the saved session with a prompt that warns the previous turn may have partly run, and the run goes back to running.
  - `tern-kata worker abandon <run-uid>` records it `cancelled` ("abandoned by <actor>") and frees its slot.
  - `worker status` lists each held run with its reason and the commands that settle it, and the worker's control socket answers a run's detail (steps, session, output tail) and resume and abandon requests for a later Pane.
- The tern-kata plugin gains a host half (`host.luau`) that keeps the worker running with no Tern window open.
  - When `worker.toml` exists it starts `tern-kata worker` in Tern's session daemon and starts it again whenever it exits, waiting 1 second, then 2, 4 and so on up to a minute, and again whenever the daemon starts.
  - It finds `tern-kata` and `omp` even when Tern was started with a short `PATH`. With no `worker.toml` it does nothing.
  - `tern-kata worker status` says whether Tern supervises the worker or it was started by hand; an empty `worker.manual` beside `worker.toml` turns supervision off (README, "Supervision").
- `tern-kata run <job-uid>` asks the running worker to run an adapter prompt job now.
- `tern-kata worker status` says what the worker serves, runs and refuses (including a Project another machine's worker owns).
- `tern-kata worker doctor` checks `worker.toml`, checkouts, agent commands, secrets, kata and each Project's lease and says how to fix what is missing.
- The Page bar gains a Runs Page (`4`) listing the Pane's Project's kata runs newest first.
  - Each run is a card with a status badge (`running`, `succeeded`, `failed`, `cancelled`, `unknown`), the job's or workflow's name, the Issue, the executor, start, duration (so far while it runs) and the summary's first line, whoever the executor was.
  - Enter shows the detail: the whole summary message, token counts and the references kata holds; `i` opens the run's Issue on the Issues Page.
  - `r` on the Jobs Page opens the Runs Page on the selected job's runs and `f` narrows or widens the list to the selected run's job.
  - Kata lists 100 runs a page and filters only by job, so `m` reads the next older page.
  - The Workflows Page shows each workflow's latest run on its row and its latest runs in its inspector, from the Project's newest 100 runs.
- An Issue a Cron job made is marked in the list, on the Board and in its detail.
  - Its list row and Board card title start with "◷ " (after "↻ " when it also recurs).
  - Its detail has a Cron job property naming the job (its uid when the job is gone) and the run's scheduled time in the Pane calendar; Enter on the property, or a click, opens the Jobs Page with that job selected.
  - A parent's detail has a Cron jobs property listing its jobs with their state, pause reason and schedule, each one openable the same way, and a closed parent says its jobs are paused.
- The Page bar gains a Workflows Page (`5`) listing the Pane's Project's kata workflows with their step counts, archived ones hidden until `a` shows them.
  - Enter opens an inspector with each step's kind, command or prompt, the steps it waits for (`after review`) and its retries, and the live Cron jobs that run it (each row names them too).
  - `n` and `e` edit a workflow as JSON in the Workflow card or in `$EDITOR`, checked locally against kata's rules (unique step keys, `after` naming earlier steps, retries 0 to 100, command or prompt) before it is sent, with the problem named and the text kept.
  - A save is a Guarded write: a workflow changed meanwhile is not overwritten, and the card shows your text beside the new version with Overwrite and Discard Draft.
  - `x` archives and `r` restores; archiving a workflow a live Cron job uses shows kata's refusal.
- `3` shows the Jobs Page, listing the Pane's Project's Cron jobs, native and adapter, as cards.
  - A card has a state badge (`active`, `disabled`, `archived`, `paused: parent closed`, `paused: parent deleted` or `paused: Project archived`), name, kind (`recurring child`, `agent prompt`, `workflow`, `notify`), schedule in words ("every weekday at 09:00 Europe/Berlin", "every 15 minutes", "once at 2026-11-01 09:00 UTC", "manual", "2 days before the Issue's deadline"), agent profile and next run in the Pane calendar's zone.
  - A schedule that can't be read, or a next run that can't be worked out, is left off.
  - Archived jobs are hidden until `a` shows them, `ctrl+r` and daemon events read the jobs again, and the help sheet lists the Jobs keys.
  - At 140 columns and wider an inspector shows the selected job's full definition and, for a recurring child, its parent Issue and delivery progress; Enter on that parent opens it on the Issues Page.
  - Each card also shows the job's latest run (an adapter job: status, when and the summary's first line) or latest child Issue (a recurring child), and the inspector lists the five most recent.
  - A per-run Issue job that creates more than 24 Issues a day is marked "creates about N Issues a day; consider an existing Issue".
  - The Jobs Page keeps its selection, and the Runs Page its selection, older pages read and job filter, while another Page is shown, resetting them only when the Project changes.
- The Job card makes and edits the jobs a worker runs too.
  - Its Kind field gains Agent prompt, Workflow and Notify beside Recurring child (a job being edited keeps to its own side).
  - Agent prompt has a multi-line Prompt (Enter adds a line); Workflow a picker of the Project's live workflows.
  - Both have an Agent profile (`options.profile`, other options kept), a Checkout (`checkout_key`), Secrets (`ENV=source` pairs, `secret_refs`), the Run Issue policy (a new Issue per run with title, body and scheduled and deadline offsets such as `1d` or `-2h`, or an existing Issue by short id), Overlap and a Timeout.
  - Notify names an existing Issue, a recipient and a message.
  - The profile and checkout fields are pickers of this machine's `worker.toml` (read with the worker's own parser each time the card opens) and free text without one, or with one that can't be read, which the card says.
  - Every trigger is offered to a worker's job: cron, interval (no 60-second floor), once (a full RFC 3339 instant), manual, Issue's scheduled date and, for Notify only, Issue's deadline with a lead; the preview reads once and Issue-date triggers in words.
  - Catch up with grace applies to cron, interval and once triggers.
  - A blank prompt, a workflow that isn't a live one of the Project, an Issue-date trigger or existing-Issue policy with no Issue, a once instant without its offset, a malformed secret or checkout key, a named recipient without a message and a span out of kata's range are refused naming the field and nothing is sent; a target Issue that doesn't exist is refused the same way by the write.
  - The help sheet lists Enter (new line in the prompt) and the kata skill shows how to define the jobs.
- The Job card makes and edits recurring-child jobs.
  - `n` on the Jobs Page opens it for a new job, `J` on an Issue (list, Board, Lane view, Issue detail) for a new job with that Issue as its parent, `e` on the selected job, prefilled.
  - It has a name, a trigger (a cron expression with its time zone, or an interval of at least 60 seconds), the parent Issue's short id, a child title and body, an inbox recipient (blank is the parent's current owner or author) and message, a catch-up choice (latest, every missed run, or skip with a grace) and Enabled; fields that don't apply are hidden and skipped by `tab`.
  - Under the trigger a live preview reads the schedule in words and lists the next three runs.
  - `ctrl+o` saves; a bad cron expression, unknown time zone, interval under 60 seconds, skip without a grace or blank name or child title is refused naming the field and nothing is sent.
  - An edit is a Guarded write: a job changed meanwhile is not overwritten, the card shows the newer job and keeps your draft, and `o`, `u` or `d` save the draft over it, replace the draft with it or discard the draft.
- `p` on the Jobs Page pauses a running job or resumes one that is not, and `x` archives the selected job, or restores it when it is archived (listed with `a`).
  - Each is a Guarded write that leaves a job changed meanwhile alone and says so in a Notice.

#### Daemons and Federation

- `D` opens a Daemons Page, a Lettered Page also listed in the Menu, listing the daemons kata's `config.toml` names.
  - It has kata tui's columns (daemon, endpoint or "local", "token" or "no token", "current") and the selected daemon's name and endpoint under the list.
  - Enter switches this Pane to the selected daemon: the Pane starts over on it (Collection, Pages, caches, every card and form, undo history and event stream) and drops unsent drafts, the Notice saying how many. It changes nothing on disk and leaves other Panes alone.
  - A stopped local daemon is started first, as kata tui does: through `kata --daemon <name> daemon recover` for a profile, which refuses a profile whose storage is gone instead of creating an empty database, and through `kata daemon start` with `KATA_DSN`, `KATA_DB` and `KATA_SERVER` removed for a local entry without a `home`.
  - A failed switch shows `daemon "<name>": <reason>` and keeps the current connection, and with no named daemons the Page says how to add one.
  - The top bar names the current daemon by its catalog name and, when the daemon says who you are, the account.
- `F` opens a Federation Page, a Lettered Page also listed in the Menu, showing this daemon's spoke federations.
  - They sit under "Federation for active daemon: <name> <endpoint> instance <uid> auth <auth>", with each Project's hub, actor, push, pending pushes, last sync and badges, and the selected Project's hub URL and Project id, actor and credential under the list.
  - Enter shows the Project's detail (capabilities, push, credential, `allow_insecure`, cursors, claims, quarantines, violations, last pull, push and sync, last error), `r` reads the status again, and esc or backspace returns.
  - It says "loading federation status...", "no spoke federation enrollments" and "failed to load federation: <error>".
- `x` on a Project (in the list or its detail) opens kata tui's leave preview.
  - `d` switches between detaching (the Project stays standalone with all its Issues) and archiving, and `l` makes the leave local-only.
  - Enter runs it: the spoke's leave preflight, then, unless local-only, listing and revoking this spoke's enrollments on the hub (matched by spoke instance and hub Project; a grant for another instance blocks, a grant not limited to a Project is left and named), then the leave.
  - The hub's token is the one of the daemon catalog entry whose URL is the hub's, and the hub step is unauthenticated without one.
  - A failure shows kata tui's wording under the preview, including "hub revoke failed: … retry with local-only" and the `kata federation revoke <id>` hint, and Enter tries again; success shows a result and Enter or esc returns to the refreshed list.
- `b` on the Federation Page browses the Projects of the daemon catalog's hubs, read only.
  - The hubs are every entry that is neither the active daemon nor local, each read with that hub's own token; esc or backspace goes back, and it says "no catalog hub daemons configured" when there are none.
- `n` on the Federation Page enrolls a Project in a hub's federation, as kata tui does.
  - Choose a local Project (a new replica of a hub Project, or an existing Project to adopt), a hub (the active daemon and local entries are refused) and a hub Project, then a preview that names what blocks it. Adopting asks you to type the local Project's exact name first.
  - Enter runs it: on the hub the Pane ensures the Project (same-name adoption only), enables federation and creates the enrollment, reads the hub Project's federation metadata with the enrollment's token, and creates the replica on the spoke.
  - A result follows, and Enter or esc returns to the list.
  - A failure after the hub granted the enrollment keeps a recovery, where `R` shows the `kata federation join …` command with its token, only when asked.
- `C` opens a Credentials Page, a Lettered Page also listed in the Menu, listing the daemon's API tokens.
  - Tokens are newest first, with state, id, name, actor, scope, created, expires, last observed use and revoked in UTC under "N credentials · observed at <time>".
  - It says "credential audit unavailable for this connection" when your account lacks token audit read, and refreshes every 30 seconds; `r` refreshes at once or retries a failed check.
  - esc or backspace returns to the Page you came from. The Page bar draws a Lettered Page only while it is shown.
- `n` on the Credentials Page creates an API token, as `kata tokens create` does, in the Token card.
  - The card takes actor (prefilled with yours), optional name, "expires in" (a positive whole-second duration, such as `720h`; required for an Issue-subtree token), scope (`account`, or `issue` with an Issue given as a short id, `#id` or `project#id`, which the Pane resolves to its Project and root Issue), optional teams (names or uids, at most 256) and the token file.
  - The secret is written to that new file, which only you can read (on Windows only your account), and is never drawn, logged or kept in the Pane.
  - An existing path is refused before anything is sent, and the card then names the file and the token's id.
- `x` on a token on the Credentials Page revokes it.
  - It asks "Revoke token <id> (<name>, <actor>)? This cannot be undone." and `y` revokes it.
  - The list is read again after either create or revoke, and kata's refusals (identity mode off, scoped tokens unsupported, a spoke replica, no permission) show on the card.

### Changed

#### Requirements

- tern-kata requires the kata v0.20.0 daemon, for the Pane and the Worker alike.
  - kata v0.20 says cron peers must upgrade together and does not support v0.19 beside it.
  - Against an older daemon the Pane refuses to connect and says to upgrade, and the Worker and `worker doctor` name v0.20.0.

#### Install and update

- tern-kata builds against kata v0.20.0 and its lean Go client, so the release binary is smaller.
  - The release binary is about 27 MB instead of about 38 MB and its download about 13 MB instead of about 19 MB.

#### Attachments

- Attaching a file moves from `u` to `@` in the list, on the Board, in the Lane view and in the Issue detail, because `u` undoes now.
  - `U` still lists and removes Attachments. An Issue with no Attachments says "No attachments, @ to attach".
- An Attachment pointer is now the `tern-kata.attachment.<name>` meta key, because kata's native attachments claim `attachment.<id>`.
  - tern-kata moves pointers written under `attachment.<name>` by itself, once per Project and kata daemon on each machine, when a Pane for the Project starts or `tern-kata attach` or `detach` runs.
  - It leaves kata's own `attachment.*` keys and the files alone.

#### Issues and Pages

- Field filters (project, status, owner, label, relationship) now keep the Collection's grouping and headings.
  - Today with a status filter still shows Overdue and Today; only a text search shows the flat Results list.
- The Issue detail's heading is the bare `#id` in a Project Collection, since the top bar names the Project.
  - It names the Project, `project#id`, only in Collections that span Projects (Inbox, Today, All Open and the others).
- Following a ticket of another Project from a Project Collection switches the Pane to that Project instead of opening the ticket as a stranger in the current one.
  - The Pane keeps its Page and selects the ticket, the top bar reads "Project: <that Project>", and Esc goes back through the jump history to the earlier Collection, Page, Lane view, selection and focus, one step per hop.
  - This covers an id on a Board card's Relationships line, the detail's Links and children rows, `^`, and a `kata://` or `https://kata.invalid/` link; following inside a Project and from Collections that span Projects works as before.
- The top bar's title ("Project: tern-kata", or the Collection's name) keeps the accent colour whichever column has focus, so following a link into the detail no longer dims it.
  - The columns' borders show focus.

#### Jobs and worker

- `worker status` reasons for a Workflow that breaks kata's own rules (version, step keys, retries, `after`, step shape, options) now use the Workflow card's wording.
  - The worker also applies the step-key and options rules (no credentials or local paths) to the Workflow it reads.

#### Daemons and Federation

- The top bar names a local or remote daemon without `kata` on `PATH`.
  - The kind comes from kata's own discovery, and connecting starts no `kata` process.

#### Command line

- An explicitly empty `--as` (`--as=` or `--as ""`) is refused with "--as must be non-empty" for the Pane launch, `attach`, `detach`, `recur`, `run`, `worker resume` and `worker abandon`, where it used to act as the fallback actor.
  - Without `--as` the actor is still `$KATA_AUTHOR`, `$USER`, git `user.name`, then "anonymous", and an empty variable still counts as unset; `worker init --actor` is unchanged.

### Fixed

#### Attachments

- On Windows, two attaches that start at the same moment in a checkout with no Attachments yet both succeed.
  - One used to fail with "Access is denied" while the other wrote `.kata-attachments/.gitignore`.

#### Issues and Pages

- Beside each other, the Issue list and the Issue detail scroll inside their columns down to just above the footer at any Pane height, instead of stopping a little past half the window.
  - They also follow a Pane made taller or shorter without changing its width.
- Backspace with the caret at the start of the Search field does nothing; it no longer resets the selection and runs the search again.
- Scrolling the Issue detail (`↑`, `↓`, Page Up, Page Down) while it shows an error line or an Issue that is no longer available does nothing instead of ending the Pane with "Tern surface: unknown id main.columns.detail.viewport.content".

## [0.3.0] - 2026-10-20

### Added

#### Agents

- Two agent skills ship with tern-kata: `kata` for working with the kata CLI and `tern-kata` for reading and attaching Attachments.
  - `npx skills add Dangerboi/tern-kata -g` installs them (`bunx` works too).
  - The install scripts offer to run it when they run in a terminal, with `bunx` when Node.js is missing.
- The kata and tern-kata skills tell agents to use `tern-kata recur`.

#### Attachments

- `tern-kata attach <ref> <file>...` attaches files to an Issue from a shell or an agent, without Tern.
  - It prints each stored absolute path.
  - It needs the directory to be bound to the Issue's Project and exits 1 on any failure.
- `tern-kata detach <ref> <name>` removes an Attachment from an Issue from a shell or an agent, without Tern.
  - It needs the directory to be bound to the Issue's Project and exits 1 on any failure.
- An Attachment is a copy of the file in `.kata-attachments` at the root of the Project's primary checkout.
  - Every linked worktree shares that folder, and it stays out of git; an empty `.gitignore` there is rewritten with `*` on the next attach.
  - An `attachment.<name>` meta key on the Issue holds the copy's host and path.
- Detach clears the Attachment's meta key and deletes the copy.
  - It clears the key, including one with an unreadable value, and deletes the copy only when it is on this machine and in that Issue's folder, saying what became of the file.
  - It clears the key only while it still holds what was read: a pointer rewritten meanwhile survives with its file, and the refusal says the Attachment changed.
  - When the key is cleared but the copy can't be deleted, `U` closes the form and `tern-kata detach` prints "Removed <name>; could not delete <path>: <reason>" on stdout, then exits 1 with the error on stderr.
- The Issue detail has an Attachments tab after Links.
  - It lists the Issue's Attachments by name, each on its own row whatever the name.
  - A file held on this machine is a link to the file (one on a Windows network share links as `file://server/share/...`), one held elsewhere reads "<name> on <host>", and an Issue with none says "No attachments, u to attach".
- `u` on the selected Issue, in the list or the Issue detail, asks for a file's path and attaches it.
  - A successful `u` shows "Attached <stored name> to <short id>", so a file stored as `shot-2.png` is named.
  - Attaching is refused when this machine's host name can't be read, and a pointer with an empty host is never treated as on this machine.
- `U` on the selected Issue lists the Issue's Attachments by name and removes the one chosen, and says so instead of opening a picker when there are none.
- `u` and `U` explain why when the directory is not bound to the Issue's Project.
  - The footer and help sheet list them beside the label keys.

#### Issues and Pages

- `tern-kata recur <ref>` prints an Issue's schedule in words with the next Occurrence's date.
  - With `--frequency daily|weekly|monthly|yearly` (and `--every`, `--on`, `--day`, `--month`, `--until` or `--count`, `--start`, `--zone`) or `--rule <rrule>` it makes the Issue recur or changes its schedule, and `--stop` stops it, from a shell or an agent without Tern.
  - The flags go through the Recurrence card's own checks, so invalid input is refused with the card's messages and nothing is sent; a schedule changed meanwhile is printed, not overwritten.
  - Refs, `--as`, the Binding rule and exit codes match `attach`.

## [0.2.0] - 2026-10-19

### Added

#### Install and update

- Install scripts (`install.sh`, `install.ps1`) download the latest release, verify its checksum and install the window plugin when `tern` is on `PATH`.
- The **Install tern-kata** palette command runs the install scripts in a new Pane.

#### Issues and Pages

- `R` on a comment in the Comments tab opens the comment Draft as a reply.
  - `ctrl+r` cycles the kind (reply, confirm, refute, supersede), and a confirm or refute under 40 characters is refused before it is sent.
  - A duplicate reply shows kata's message and offers to send anyway.
- Replies in the Comments tab show their kind, whose comment they answer and, for a comment with replies, how many.
  - `enter` on a reply jumps to the answered comment, even in another Issue.
- `O` on the selected Issue opens the Recurrence card.
  - It makes an Issue recur with a form for frequency, interval, weekdays, monthly and yearly day, Start date, end (a date or a number of occurrences) and time zone.
  - It changes or stops the recurrence of an Issue that already recurs.
- The Recurrence and Filter cards respond to clicks on their choices, and the Recurrence card's Every field names its unit.
- The Issue detail reads a recurrence in words with the next date ("Weekly on Mon, Thu · next 2026-10-26"), or "stopped", and recurring Issues carry a marker in the list.
- An owner with a timed claim reads "owner until 14:30" wherever an owner shows (list, children table, Issue detail).
- `I` opens the Inbox. `ctrl+n` and `ctrl+p` move a row, and `ctrl+v` and `alt+v` page.
- The children table has an owner column, a header row and alternating shading.

#### Command line

- `tern-kata --help` lists the flags.

### Changed

#### Requirements

- tern-kata requires the kata v0.19.0 daemon.
  - Against an older daemon the Pane refuses to connect and says to upgrade.

#### Issues and Pages

- The Issue list draws each id in its Lane's Board colour (Done's for a closed Issue) and each owner in the user colour, as the Board does.
  - Where a list span has no such colour it takes the nearest text colour.
  - A Project's Lane list now loads when the Project opens, not only when the Board turns on.
- The Issue detail uses the Board's colours.
  - The heading's `#id` takes the Issue's Lane tone (Done's for a closed Issue), the owner is a user badge, and labels are info badges.
  - Scheduled and Deadline are badges toned by their own date under the Date badge rules (muted on a closed Issue or before the Pane calendar's date is known).
- Saving a Draft and posting a comment or reply conflict only when the Issue's text changed.
  - An agent claiming the Issue, a claim expiring or an owner change no longer causes a conflict.
  - Closing succeeds while the Issue is open, and if someone closed it first the Close card says so.
- The Logbook, Today, Overdue, Upcoming and Deadlines groups, detail times and the Recurrence card's Start date use your local time zone.
- Child counts arrive with the Collection, so a live refresh downloads nothing extra and a failed count no longer discards a Collection that loaded.
- The footer shows each place's hints in kata tui's order and words and wraps them into a grid instead of hiding the ones that do not fit.
  - The Issue detail footer adds label, owner, parent and priority hints.
- Going back after a jump returns to the tab and row you left.
- Compact activity lists the oldest entry first.
- Every card button names its keys, for example "Keep editing (n / esc)", including the Filter card's Apply and Cancel.
- Comments, replies, new Issues and closes can be sent again safely after a lost answer, without duplicating.
- A Recurrence change that keeps losing a race to another edit says so in plain words.

#### Daemons and Federation

- The Pane finds the daemon the way the kata CLI does, so it works without `kata` on `PATH`.
  - Connecting gives up after 10 seconds instead of hanging.
- A workspace bound to a Project the daemon does not know says to run `kata init`, for local and remote daemons alike.
  - Only an unbound workspace opens the Inbox.

#### Tern window

- A kata link opened in Tern reuses a kata Pane only in the current tab.

### Fixed

#### Install and update

- `install.ps1` parses, keeps `%VAR%` entries in `PATH` and says when it changes `PATH`, so programs started from Explorer, such as Tern, see it.

#### Issues and Pages

- Today and the other date groups move to the new day at local midnight, also when the machine slept through it.

#### Tern window

- **Open kata**, `F9` and kata links open tern-kata in a new tab, in the focused Pane's directory, when Tern can't split the focused Pane, instead of doing nothing.

#### Command line

- Text written in `$EDITOR` is kept in a file, and its path is printed, when Tern cannot be reached after the editor closes.
- `--as` and `--issue` refuse a value that is another flag, so `--as --issue x` no longer starts tern-kata as the actor `--issue`.

[Unreleased]: https://github.com/Dangerboi/tern-kata/compare/v0.29.0...HEAD
[0.29.0]: https://github.com/Dangerboi/tern-kata/compare/v0.28.1...v0.29.0
[0.28.1]: https://github.com/Dangerboi/tern-kata/compare/v0.28.0...v0.28.1
[0.28.0]: https://github.com/Dangerboi/tern-kata/compare/v0.27.1...v0.28.0
[0.27.1]: https://github.com/Dangerboi/tern-kata/compare/v0.26.2...v0.27.1
[0.27.0]: https://github.com/Dangerboi/tern-kata/compare/v0.26.2...v0.27.0
[0.26.2]: https://github.com/Dangerboi/tern-kata/compare/v0.26.1...v0.26.2
[0.26.1]: https://github.com/Dangerboi/tern-kata/compare/v0.26.0...v0.26.1
[0.26.0]: https://github.com/Dangerboi/tern-kata/compare/v0.25.0...v0.26.0
[0.25.0]: https://github.com/Dangerboi/tern-kata/compare/v0.24.0...v0.25.0
[0.24.0]: https://github.com/Dangerboi/tern-kata/compare/v0.23.0...v0.24.0
[0.23.0]: https://github.com/Dangerboi/tern-kata/compare/v0.22.0...v0.23.0
[0.22.0]: https://github.com/Dangerboi/tern-kata/compare/v0.21.0...v0.22.0
[0.21.0]: https://github.com/Dangerboi/tern-kata/compare/v0.20.0...v0.21.0
[0.20.0]: https://github.com/Dangerboi/tern-kata/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/Dangerboi/tern-kata/compare/v0.18.1...v0.19.0
[0.18.1]: https://github.com/Dangerboi/tern-kata/compare/v0.18.0...v0.18.1
[0.18.0]: https://github.com/Dangerboi/tern-kata/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/Dangerboi/tern-kata/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/Dangerboi/tern-kata/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/Dangerboi/tern-kata/compare/v0.14.1...v0.15.0
[0.14.1]: https://github.com/Dangerboi/tern-kata/compare/v0.14.0...v0.14.1
[0.14.0]: https://github.com/Dangerboi/tern-kata/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/Dangerboi/tern-kata/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/Dangerboi/tern-kata/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/Dangerboi/tern-kata/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/Dangerboi/tern-kata/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/Dangerboi/tern-kata/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/Dangerboi/tern-kata/compare/v0.7.2...v0.8.0
[0.7.2]: https://github.com/Dangerboi/tern-kata/compare/v0.7.1...v0.7.2
[0.7.1]: https://github.com/Dangerboi/tern-kata/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/Dangerboi/tern-kata/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/Dangerboi/tern-kata/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/Dangerboi/tern-kata/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/Dangerboi/tern-kata/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/Dangerboi/tern-kata/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Dangerboi/tern-kata/compare/v0.1.1...v0.2.0
