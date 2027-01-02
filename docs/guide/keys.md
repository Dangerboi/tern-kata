---
type: Reference
title: Keys
description: Look up keyboard shortcuts for the Pane and Tern window.
generated: { by: omp/claude-opus-5-6, at: 2027-01-02T17:37:26Z }
---

# Keys

Every key of the Pane, grouped as the help sheet groups them. `?` in the Pane opens the same list for the Page you are on, and `?` or `Esc` closes it.

Emacs keys also work: `Ctrl+N`, `Ctrl+P`, `Ctrl+V`, `Alt+V`, `Ctrl+Alt+<` and `Ctrl+Alt+>`. Keys tern-kata shares with `kata tui` are listed in [Compared with `kata tui`](kata-tui.md).

## In the Tern window

| Key | Does |
|---|---|
| `F9` | Open tern-kata (also **Open tern-kata** in the palette) |
| `Shift+F9` | Go to the agent that most recently began waiting for you |
| `Ctrl+Shift+F8` | New kata Issue: opens the [quick-create modal](pages-and-board.md#new-kata-issue) (also **New kata Issue…** in the palette) |

## Everywhere

| Key | Does |
|---|---|
| `?` | Show help |
| `Q` | Quit, asking first |
| `Ctrl+C` | Quit now |
| `Esc` | Open the Menu, or end the search |
| `Shift+L` | Switch the layout, on the Issues Page and the Board |
| `1`-`7` | Switch Page: Issues, Jobs, Runs, Workflows, Board, Attention, [Crunch](crunch.md#the-crunch-page) |
| `Shift+T` | Attention Page |
| `Shift+P` | Menu at the list of Projects |
| `Shift+I` | Inbox |
| `Shift+C` | Credentials Page |
| `Shift+D` | Daemons Page |
| `Shift+K` | Config Page |
| `Shift+F` | Federation Page |

The four Lettered Pages (`Shift+C`, `Shift+D`, `Shift+K`, `Shift+F`) are described in [Pages and the Board](pages-and-board.md#lettered-pages).

## Issue list

| Key | Does |
|---|---|
| `J`/`K` or `↓`/`↑` | Move down or up |
| `PgDn`/`PgUp` | Move a page |
| `G` or `Home` | First Issue |
| `Shift+G` or `End` | Last Issue |
| `Enter` | Open the detail |
| `Space` | Expand or collapse |
| `→`/`←` | Expand or collapse the Issue |
| `Shift+E` | Expand or collapse all |
| `N` | New Issue |
| `V` | Switch between flat and nested |
| `X` | Close the Issue |
| `R` | Reopen the Issue |
| `O` | Switch the graph order |
| `W` | Start or go to an agent |
| `Shift+Z` | Start or watch a [Crunch run](crunch.md) (also in the Issue detail and on the Crunch Page) |

## Search and filters

| Key | Does |
|---|---|
| `/` | Search Issues |
| `Ctrl+T` | Switch search between words and meaning |
| `Ctrl+O` | In a search: turn on [search by meaning](pages-and-board.md#turning-search-by-meaning-on), when the search line offers it |
| `S` | Cycle the status filter |
| `F` | Filter Issues |
| `C` | Clear the filters |
| `Ctrl+R` | Reset the filter form |
| `Ctrl+D` | Save the filters as the Project's default |

## Menu

| Key | Does |
|---|---|
| `F2` | Edit the saved view |
| `Ctrl+D` | Delete the saved view, asking first |

## Issue detail

| Key | Does |
|---|---|
| `Tab`/`Shift+Tab` | Next or previous tab (Comments, Events, Links, Attachments) |
| `Enter` | Open the linked Issue, job or attachment |
| `Esc` or `←` | Go back |
| `E` | Edit the body |
| `C` | New comment |
| `Shift+R` | Reply to the comment |
| `]`/`[` | Next or previous comment link |
| `P` | Set the parent |
| `Shift+N` | New child |
| `+`/`-` | Add or remove a label |
| `!` | Set the priority |
| `A`/`Shift+A` | Assign or clear the owner |
| `T` | Assign to yourself for a time |
| `D` | Set the dates |
| `Shift+O` | Set the recurrence |
| `B`/`L` | Add a blocking or related link |
| `Shift+B` | Turn the unblock notice on or off (turning it on needs kata v0.27 or newer; see [Pages and the Board](pages-and-board.md)) |
| `@` | Attach a file |
| `Shift+U` | Unlink an attachment by name |
| `M` | Ask the agent to answer |
| `Shift+S` | Message the Issue's agents |
| `Shift+J` | New job on the Issue |
| `Shift+M` | Move to another Project |
| `Shift+X` | Delete the Issue |
| `U` | Undo the last change |

With the cursor on a row of the Attachments tab:

| Key | Does |
|---|---|
| `V` | Open the attachment beside the Pane |
| `O` | Open the attachment in the system app |
| `S` | Save the attachment to Downloads |
| `Y` | Copy the attachment's path or command |
| `Z` | Unlink the attachment, asking first |

In the Children table, `J`/`K` move between children, `↑`/`↓` scroll the detail and `Enter` opens a child. Closed children are folded behind an "N closed" row after the open ones, which `J`/`K` stop on too: `Enter` or a click on it shows or hides them.

## Cards

| Key | Does |
|---|---|
| `Ctrl+O` | Save or apply |
| `Esc` | Cancel |
| `Tab`/`Shift+Tab` | Change field |
| `Ctrl+E` | Open the text in your editor |
| `Ctrl+R` | Cycle the reply kind (reply, confirm, refute, supersede) |
| `Ctrl+F` | Create anyway, after kata refuses a new Issue as a duplicate |
| `Ctrl+F` | Send the reply anyway |

## Crunch card

With no run in the Project:

| Key | Does |
|---|---|
| `Tab` or `Enter` | Next field |
| `Shift+Tab` | Previous field. From Label: to the Project field |
| `Ctrl+S`/`Ctrl+T`/`Ctrl+G` | Start with the lead in a split, a tab or the background |
| `Ctrl+R` | Preview what a run would work on |
| `Ctrl+Space` | In Label: fill in the suggested label |
| `↓`/`↑` | In Label: pick another suggested label. With a preview shown, scroll it |
| `→`/`←` or `Space` | Change a choice |
| `Esc` | Cancel |

While the Project has a run:

| Key | Does |
|---|---|
| `P` | Pause or continue |
| `S`/`T`/`G` | Continue in a split, a tab or the background, when the lead is gone |
| `X` | Stop the run (`Y` or `N` when it asks) |
| `Enter` | Go to the lead |
| `J`/`K` or `↓`/`↑` | Move down or up |
| `Esc` | Close |

## Crunch (`7`)

With no run in the Project shown, `↑`/`↓` move over the other Projects' runs and the earlier ones, and `Enter` opens the selected one.

| Key | Does |
|---|---|
| `↑`/`↓`, `J`/`K` | Move between the questions |
| `←`/`→`, `H`/`L` | Highlight another choice |
| `Enter` | Answer with the highlighted choice (your own words when the question has none) |
| `O` | Answer in your own words |
| `P` | Put the question off |
| `A` | Take all recommendations |
| `N` | Start a run, in any Project that has none |
| `S` | Show the next Project with a run |
| `Shift+Z` | The Project's run card, or the start card without a run |
| `Esc` | Open the Menu |

## Board (`5` or `B`)

| Key | Does |
|---|---|
| `J`/`K` or `↓`/`↑` | Next or previous card |
| `→`/`←` | Next or previous column |
| `>`/`<` | Move the card to the next or previous column |
| `^` | Select the parent's card |
| `Enter` | Open the column |
| `Esc` or `Backspace` | Back to the Board or the Menu |
| `B` | Back to the Issues Page |

## Jobs (`2`)

| Key | Does |
|---|---|
| `J`/`K`, `G`/`Shift+G` | Move through the jobs |
| `Enter` or `Tab` | Inspect the job |
| `Enter` | In the inspector: open the job's parent Issue |
| `Esc` or `Tab` | Back to the job list |
| `N`/`E` | New job, edit the job |
| `P` | Pause or resume the job |
| `X` | Archive or restore the job |
| `A` | Show or hide archived jobs |
| `R` | Show the job's runs |
| `Shift+R` | Run the job now |
| `U` | Resume a job the worker paused after failed runs |
| `Shift+W` | Set up this machine's worker |
| `/` | Search jobs |
| `Ctrl+R` | Read the jobs again |

## Runs (`3`)

| Key | Does |
|---|---|
| `J`/`K`, `G`/`Shift+G` | Move through the runs |
| `Enter` or `Tab` | Show the run's detail |
| `I` | Open the run's Issue |
| `O` | Open the run's session |
| `U` | Resume the held run |
| `Shift+A` | Abandon or cancel the run |
| `Shift+X` | Mark a stale run unknown |
| `F` | Filter runs to one job |
| `T` | Cycle the status filter |
| `N` | Show runs since you last looked |
| `S` | There: mark the runs as seen |
| `M` | Read older runs |
| `/` | Search runs |
| `Ctrl+R` | Read the runs again |

## Workflows (`4`)

| Key | Does |
|---|---|
| `J`/`K` | Move through the workflows |
| `Enter` | Show the steps |
| `N`/`E` | New workflow, edit the workflow |
| `X`/`R` | Archive or restore the workflow |
| `A` | Show or hide archived workflows |
| `/` | Search workflows |
| `Esc` | Close the steps, end the search, or open the Menu |

## Attention (`6`)

| Key | Does |
|---|---|
| `J`/`K` | Move through the requests |
| `Enter` | Open the request's Issue |
| `C` | Mark the Issue handled |
| `M` | Message the agent |
| `R` | Send a quick reply |
| `U` | Undo the delete, right after deleting an Issue |
| `Ctrl+R` | Read the requests again |
