--!strict

-- The state of the window half's watch of a Pane the plugin waits on (window.luau `pump`). The watch is a chain of timers whose delay
-- Tern keeps only as a lower bound (Tern 0.9.57 fires them far apart), so the looks' spacing is the clock's: the pace of the looks
-- (every 100 ms for the first 2 s of a launched Pane) and the 10 s a shell-started Pane is waited for are judged by the elapsed
-- milliseconds of a monotonic clock. Whether a launched Pane that exits failing failed at startup is judged by what the looks saw,
-- not by a clock (`failedAtStartup`): what counts is whether a look saw the Pane's surface or saw `kata tui` running, which the
-- Pane's title tells (tern-kata titles the terminal "kata tui" before it hands over).
-- This file holds no Tern calls, so `luau test/panewatch_test.luau` tests it outside Tern; window.luau gives it `tern.now()`.

local M = {}

-- A launched Pane is looked at often this long, since it is the stretch in which it is likeliest to draw or fail.
M.STARTUP_MS = 2000
-- A Pane found by its title is waited on for this long to go live or to be relayed to.
M.RELAY_MS = 10000

-- Delays between looks: a launched Pane in its startup window, a launched Pane after it, a Pane found by its title.
local STARTUP_POLL_MS = 100
local LAUNCHED_POLL_MS = 1000
local FOUND_POLL_MS = 200

-- `drew`: a look has seen the Pane's own surface live, so the Pane has drawn its screen. `running`: the looks that saw `kata tui`, the
-- fallback, running in a launched Pane.
export type Watch = { since: number, drew: boolean, running: number }

-- Looks that saw `kata tui` running, after which a failing exit is no startup failure: the fallback never draws a tern-kata surface,
-- and a failing quit of it is kata's, not a failed start. Only looks at the fallback's title count: a tern-kata (or the shell
-- starting it) that is slow to fail, as on a loaded machine, has some other title (Tern's own from the command, which on Windows is
-- the shell's, or "tern-kata") and is still one that failed at startup.
-- One is enough: the title is tern-kata's own word that it handed over, not a guess from timing.
local RUNNING_LOOKS = 1

-- A watch that begins at `now` (milliseconds).
function M.start(now: number): Watch
    return { since = now, drew = false, running = 0 }
end

-- The delay before the next look. A launched Pane is looked at every 100 ms while its startup window is open, then once a second.
function M.delay(launched: boolean, watch: Watch, now: number): number
    if not launched then return FOUND_POLL_MS end
    if now - watch.since < M.STARTUP_MS then return STARTUP_POLL_MS end
    return LAUNCHED_POLL_MS
end

-- A look that saw the Pane's own surface live.
function M.sawSurface(watch: Watch)
    watch.drew = true
end

-- The title tern-kata writes before it hands its Pane to `kata tui` (data.FallbackTitle); kata does not title the terminal itself.
M.FALLBACK_TITLE = "kata tui"

-- Whether `title`, the title a look saw on a launched Pane, says `kata tui` runs there.
function M.isFallback(title: string?): boolean
    return title == M.FALLBACK_TITLE
end

-- A look that saw a launched Pane running under `title`, not yet exited; it counts only when the title is the fallback's.
function M.sawRunning(watch: Watch, title: string?)
    if M.isFallback(title) then watch.running += 1 end
end

-- Whether a Pane seen exited with a failure failed at startup: no look saw its own surface, and none saw `kata tui` running. Once a
-- look saw either, a failing exit closes silently.
function M.failedAtStartup(watch: Watch): boolean
    return not watch.drew and watch.running < RUNNING_LOOKS
end

-- Whether a Pane found by its title has been waited on for as long as it is.
function M.waitedLongEnough(watch: Watch, now: number): boolean
    return now - watch.since >= M.RELAY_MS
end

return M
