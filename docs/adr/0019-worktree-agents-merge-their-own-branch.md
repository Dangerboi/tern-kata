# Worktree agents merge their own branch

Every agent started on an Issue runs in the same checkout: the Binding's workspace, else the Project's `checkout`, else the first checkout `worker.toml` lists. Two agents on one Project (two starts on the **Agent card**, or a **Team**'s children) trip over each other's branches, stashes, builds and commits, and the person's own uncommitted edits sit in that checkout too. An agent that makes a git worktree itself leaves the Pane blind to where the work is, and nobody cleans it up.

An agent can instead start in the **Issue worktree**: a working tree that belongs to one Issue on this host, on a branch of its own. The agent merges that branch itself when it finishes; the Pane merges nothing.

This builds on [ADR-0017](0017-a-team-is-a-coordinator-agent-and-a-queue-of-children.md) (a Team's children share the checkout; a later change reverses that for Teams in worktree mode) and on the **Work attention** handoff the agent prompt already has.

## Decisions

- **One module makes and finds Issue worktrees, behind a backend interface.** The Daemon gateway calls it and never runs git for worktrees itself. Its operations are Ensure (find or make the worktree for a start), Undo (take back what one start made), and, as later changes add them, Status, Remove and RemoveIfDone. The first backend makes a git linked worktree. A second backend, an ovnfs checkout used when `ovnfs` is on the Pane's PATH, plugs into the same interface; once ovnfs is chosen its failure refuses the start, with no fallback to git, so a person always knows which backend ran. `isolation = "worktree"` in agent.toml forces git.
- **`Shift+S`, `Shift+T` and `Shift+G` start the agent in the Issue worktree.** The first such start makes it. The plain `S`, `T` and `G` are unchanged: a start in the shared checkout stays the default, and a later change makes them use an Issue worktree that already exists on this host.
- **The branch is `<teammate>/<short id>-<title slug>`.** The teammate is agent.toml's `name`, else the program name; the slug is lowercase ASCII letters and digits with single hyphens, cut at a word boundary near 30 characters. A name git's own ref-format check rejects refuses the start with git's reason. The Issue's `work.branch`, when the Pane has read one, names the branch instead and decides which worktree is the Issue's, so the worktree is still found after the short id changes (a kata move or a Project merge).
- **It starts where the Issue's checkout is and tracks its branch.** The branch starts at the commit the Issue's checkout has checked out and has that checkout's branch (its symbolic HEAD) as its upstream, made with git's `--track`, so `git status` in the worktree says how far it is ahead. A detached HEAD refuses the start ("the checkout has no branch checked out"); so does a folder outside git and git missing from PATH. The person's uncommitted edits stay in the checkout.
- **Where git worktrees go.** `<parent of the primary checkout>/<primary checkout name>-worktrees/<branch with / as ->`, beside the primary checkout whichever linked worktree the Issue's checkout is. An absolute `worktree_dir` in agent.toml (top level or per Project, the Project's winning) replaces the `<parent>/<name>-worktrees` part. A relative one is refused by every start and by the Config Page's editor, naming the key.
- **An existing branch is reused.** A start finds the worktree that has the Issue's branch checked out and uses it. A branch of the derived name that exists without a worktree gets a new worktree on it. Two Panes making the same worktree at once end with one: the Pane whose `git worktree add` loses looks the worktree up again and uses it.
- **The kata binding comes along.** kata looks for `.kata.toml` only up to the nearest `.git`, which in a linked worktree is the worktree's own file, so the Pane copies `.kata.toml` and `.kata.local.toml` into a new worktree when git does not track them and the worktree has none yet (a copy a git hook made stays). The agent starts in the Binding's subfolder inside the worktree.
- **A refused start creates nothing, and a failed one removes what it made.** The kata route preflight runs on the Issue's checkout before the worktree is made. A start that fails after it made a worktree (prompt write, launch, agents.json write) removes that worktree, and its branch when that start made the branch, as it removes its prompt file; a worktree or branch that was already there is never removed by a failed start.
- **The Issue records its branch.** The Pane writes `work.branch` through the metadata patch the **Agent record** uses. A failed write is a note on the Notice, not a refusal: the next start finds the worktree by the branch's derived name. The **Agent mapping** entry gains the worktree path, the branch and the backend; older entries still read.
- **The prompt says where the agent is.** A worktree section names the path, the branch, the upstream and the checkout that has the upstream checked out; forbids switching branches and stashing, resetting or cleaning that checkout; says the tree is fresh, so ignored files are absent and the agent runs the project's setup when it needs to; and says other agents on the Issue may share the worktree. The prompt without a worktree is unchanged.
- **The agent merges its own branch.** It commits, rebases onto the upstream, reruns the checks, fast-forwards the upstream in the checkout that has it checked out, and closes the Issue with the merged commit as evidence. It never pushes. When the merge cannot be done safely (the upstream is no longer checked out, conflicts it cannot settle, failing checks, git refusing) it hands the Issue off through the existing Work attention handoff, naming the branch. Two agents finishing together both get in: the loser rebases and retries once.
- **Cleanup is conservative.** The Pane removes an Issue worktree when the last agent of this host in it goes, but only if it is clean and its branch is merged; anything else stays until the person removes it. Removal never forces, and `work.branch` stays on the Issue.
- **Worker runs are unchanged.** Only agents started from the Pane use Issue worktrees; a Worker run's prompt keeps its hint to make a git worktree.

## Considered and rejected

- **The Pane merges the branch:** it would need to know the project's checks and how to settle a conflict. The agent that wrote the change has both.
- **A worktree for every start:** nothing would change for people who want the shared checkout, and a start would make folders they did not ask for.
- **The branch name from a template setting:** the teammate name and the Issue already name an agent's work; a template is a second convention to learn.
- **Falling back to git when ovnfs fails:** a person would not know which kind of tree an agent runs in.
- **Removing a worktree by force:** a dirty tree holds the agent's work.

## Consequences

- A fast-forward changes files in the person's live checkout. That is the chosen trade: the work lands where the person works.
- A git worktree is fresh: ignored files (dependencies, build output, `.env`) are absent, and the agent runs the project's setup.
- Nothing in tern-kata confirms that Tern reuses a block's working directory when it reopens a chat, so cleanup runs only after the block is gone.
