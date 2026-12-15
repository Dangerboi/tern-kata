--!strict

-- The clock of the window half's watch of a Pane the plugin waits on (window.luau `pump`): how long it has been watched, in real
-- time. The watch is a chain of timers whose delay Tern keeps only as a lower bound (Tern 0.9.57 fires them far apart), so a count of
-- ticks is no measure of the 2 s startup window or the 10 s a shell-started Pane is waited for: both are judged by the elapsed
-- milliseconds of a monotonic clock. This file holds no Tern calls, so `luau test/panewatch_test.luau` tests it outside Tern;
-- window.luau gives it `tern.now()`.

local M = {}

-- A launched Pane that fails within this long of being watched means tern-kata is missing or failed at startup.
M.STARTUP_MS = 2000
-- A Pane found by its title is waited on for this long to go live or to be relayed to.
M.RELAY_MS = 10000

-- Delays between looks: a launched Pane in its startup window, a launched Pane after it, a Pane found by its title.
local STARTUP_POLL_MS = 100
local LAUNCHED_POLL_MS = 1000
local FOUND_POLL_MS = 200

-- `ranAt`: when the last look that saw the Pane still running was made, nil while none has.
export type Watch = { since: number, ranAt: number? }

-- A watch that begins at `now` (milliseconds).
function M.start(now: number): Watch
    return { since = now }
end

-- The delay before the next look. A launched Pane is looked at every 100 ms while its startup window is open, then once a second.
function M.delay(launched: boolean, watch: Watch, now: number): number
    if not launched then return FOUND_POLL_MS end
    if now - watch.since < M.STARTUP_MS then return STARTUP_POLL_MS end
    return LAUNCHED_POLL_MS
end

-- A look that found the Pane still running, made at `now`.
function M.sawRunning(watch: Watch, now: number)
    watch.ranAt = now
end

-- Whether a Pane seen exited failed at startup. The look that sees an exit may fall long after it (Tern pauses and delays timers), so
-- it is judged by the last look that saw the Pane running: the Pane failed at startup when that look fell inside the window or when
-- no look saw it running at all.
function M.exitedAtStartup(watch: Watch): boolean
    local ranAt = watch.ranAt
    return ranAt == nil or ranAt - watch.since < M.STARTUP_MS
end

-- Whether a Pane found by its title has been waited on for as long as it is.
function M.waitedLongEnough(watch: Watch, now: number): boolean
    return now - watch.since >= M.RELAY_MS
end

return M
