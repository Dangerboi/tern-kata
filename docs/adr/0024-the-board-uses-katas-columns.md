---
type: Architecture Decision Record
title: "The Board uses kata's four columns, and Lanes are gone"
description: "The Board shows Open, In progress, Needs attention and Closed by kata's own rules, moves cards with kata's If-Match plan, pages Closed through the daemon, and the Attention Page lists kata's reasons."
status: stable
generated: { by: codex/gpt-6.1-terra, at: "2026-12-19T18:50:45Z" }
---

# The Board uses kata's four columns, and Lanes are gone

The Board was tern-kata's own: its columns were **Lanes**, kata labels named in a Lane list kept in `lanes.toml` or a Project's `tern.lanes` metadata, with custom card orders beside it, and a Move swapped labels. kata v0.25.0's web UI has a Board of its own with four columns and rules for them (`columnFor`, `attentionReasons`, `planBoardMove` in its `web/src/lib/kata`), and a paged Done (`closed_limit`, `closed_total` and `comment_count` on the snapshot read). Two boards that place the same Issue in different columns, and move it by different writes, contradict each other on one daemon. The user decided on 2026-12-07 to drop the Lanes and follow kata's Board.

## Decisions

- **Columns: adopt kata's.** Open, In progress, Needs attention and Closed, in that order. *Amended 2026-12-09: the last column was titled Done and is titled Closed, as kata's web Board has it since v0.26; its element id stays `lane3`, and a closed card names its close reason (Done, Won't do, Duplicate, Superseded, No change needed) under the title.* An Issue is Closed when closed (its column id stays `done` and its element id `lane3`; kata-herdr's Board block reads only the `tern-kata.lane` role); else Needs attention when it has an Attention reason; else In progress when it has an owner whose timed claim has not run out; else Open. A blocked or parked Issue keeps the column its state gives it. The pure rules live in `internal/model/board_columns.go` and are tested against kata's own vectors.
- **Attention reasons: adopt, and use them on the Attention Page.** `work.attention` of `stuck` or `needs-human`, a request (a `notify.<address>` slot for the viewer's inbox, from someone else or a teammate, with a message, and not a reply, confirm, refute or supersede notice) or the `needs-review` label. The Attention Page reads one snapshot of every open Issue and keeps those with a reason, grouped Stuck, Needs a human, Requests, Needs review. Reply and confirm notices left the Page: they say a request was answered, not that an Issue needs attention. `C` there marks the Issue handled with the clearing step of a move.
- **Moves: kata's plan, applied with `If-Match`.** `<`, `>`, a drag or a card-menu row compute `PlanBoardMove` and run its steps in kata's order: reopen, one metadata patch, each label removed, claim, release. Each step but the claim carries `If-Match` with the revision the last step left, starting from the one the Board showed; a step answered 412, or a middle step whose answer is neither the revision it was sent nor the next, stops the move as a conflict and the Board reads again. The claim carries no guard, because kata refuses it for another's live claim. A move to Closed opens the Close card, and no move goes into Needs attention.
- **Closed: paged by the daemon.** From kata v0.25 the snapshot read carries `closed_limit` (30, then 30 more at a time, at most 1,000) and the answer's `closed_total`; Closed keeps every closed card the daemon sent and the header says `30 of <total>`. A daemon that sends no total keeps the local cut: the Board sorts the closed cards and shows the newest 30, and **Show more** only raises the local cut. The Board stays on the project view for this, never on `all-open`.
- **Lanes: removed.** The Lane list, the Lanes card, `lanes.toml`, the shared `tern.lanes` and `tern.lane_order` metadata, custom card order, Lane colours and the Board's undo are deleted. Existing files and metadata are left untouched: nothing reads them and nothing cleans them up.
- **Moves are not undoable.** kata's web Board has no undo for them either; claim and release have inverses, but the plan has several steps and a reopen with them, so an undo entry would need more than the history keeps.
- **A refused inbox matches no request.** kata's web UI counts every inbox for a viewer without one; the Pane does not, so a Pane whose inbox address is refused never lists, or deletes on a move, a request addressed to someone else (`AttentionViewer.NoInbox`).

## Considered and rejected

- **Keeping Lanes beside the four columns.** A card would sit in two places by two rules, and the Lane labels would compete with kata's own `needs-review` and `work.attention`.
- **Reading Closed through `all-open` with a limit.** That view carries every Project, and its closed total would count them all.
- **Writing a move as one request.** kata has no such route; the web Board's own steps are the contract.

## Consequences

- The Pane and kata's web UI place a card, and move it, alike, and `kata-herdr`'s Board block keeps working: the columns keep the element ids `lane0` to `lane3` and the `tern-kata.lane` role.
- The Board is ready for a daemon that does not page: the cut is local, and Show more costs no read.
- A move that kata refuses (another's live claim, a closed Project) shows kata's reason as a Notice and changes nothing the failing step had not already changed; the earlier steps stay.
