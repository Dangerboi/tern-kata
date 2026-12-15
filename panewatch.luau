--!strict

-- The clock of the window half's watch of a Pane the plugin waits on (window.luau `pump`): how long it has been watched, in real
-- time. The watch is a chain of timers whose delay Tern keeps only as a lower bound (Tern 0.9.57 fires them far apart), so a count of
-- ticks is no measure of the 2 s startup window or the 10 s a shell-started Pane is waited for: both are judged by the elapsed
-- milliseconds of a monotonic clock. This file holds no Tern calls, so `luau test/panewatch_test.luau` tests it outside Tern;
-- window.luau gives it `tern.now()`.

local M = {}

-- A launched Pane is looked at often this long, since it is the stretch in which it is likeliest to draw or fail.
M.STARTUP_MS = 2000
-- A Pane found by its title is waited on for this long to go live or to be relayed to.
M.RELAY_MS = 10000

-- Delays between looks: a launched Pane in its startup window, a launched Pane after it, a Pane found by its title.
local STARTUP_POLL_MS = 100
local LAUNCHED_POLL_MS = 1000
local FOUND_POLL_MS = 200

-- `drew`: a look has seen the Pane's own surface live, so the Pane has drawn its screen.
export type Watch = { since: number, drew: boolean }

-- A watch that begins at `now` (milliseconds).
function M.start(now: number): Watch
    return { since = now, drew = false }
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

-- Whether a Pane seen exited with a failure failed at startup: no look ever saw its own surface, so it never drew its screen. A
-- failure after the Pane drew closes silently, however soon.
function M.failedAtStartup(watch: Watch): boolean
    return not watch.drew
end

-- Whether a Pane found by its title has been waited on for as long as it is.
function M.waitedLongEnough(watch: Watch, now: number): boolean
    return now - watch.since >= M.RELAY_MS
end

return M
