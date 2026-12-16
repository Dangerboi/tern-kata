--!strict

-- The state of the window half's watch of a Pane the plugin waits on (window.luau `pump`). The watch is a chain of timers whose delay
-- Tern keeps only as a lower bound (Tern 0.9.57 fires them far apart), so the looks' spacing is the clock's: the pace of the looks
-- (every 100 ms for the first 2 s of a launched Pane) and the 10 s a shell-started Pane is waited for are judged by the elapsed
-- milliseconds of a monotonic clock. Whether a launched Pane that exits failing failed at startup is judged by what the looks saw,
-- not by a clock (`failedAtStartup`): what counts is whether a look saw the Pane's surface or saw `kata tui` running, which the
-- Pane's title tells (tern-kata titles the terminal "kata tui" before it hands over, and kata may title it after).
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
-- and a failing quit of it is kata's, not a failed start. Only looks at the fallback count: a tern-kata (or the shell starting it)
-- that is slow to fail, as on a loaded machine, keeps the title "tern-kata" (Tern's own, from the command, or the one tern-kata
-- writes) and is still one that failed at startup.
local RUNNING_LOOKS = 2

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

-- Whether `title`, the title a look saw on a launched Pane, says `kata tui` runs there: any title but tern-kata's own (the program
-- name Tern titles a new Pane with, any path, `.exe` or arguments, or the title tern-kata writes as it starts) and none.
function M.isFallback(title: string?): boolean
    if title == nil then return false end
    local first = string.match(title, "^%s*(%S+)")
    if first == nil then return false end
    local name = string.lower(string.match(first, "[^/\\]+$") or first)
    return name ~= "tern-kata" and name ~= "tern-kata.exe"
end

-- A look that saw a launched Pane running under `title`, not yet exited; it counts only when the title is the fallback's.
function M.sawRunning(watch: Watch, title: string?)
    if M.isFallback(title) then watch.running += 1 end
end

-- Whether a Pane seen exited with a failure failed at startup: no look saw its own surface, and fewer than two saw `kata tui` running.
-- Once a look saw the surface, or two saw the fallback running, a failing exit closes silently.
function M.failedAtStartup(watch: Watch): boolean
    return not watch.drew and watch.running < RUNNING_LOOKS
end

-- Whether a Pane found by its title has been waited on for as long as it is.
function M.waitedLongEnough(watch: Watch, now: number): boolean
    return now - watch.since >= M.RELAY_MS
end

return M
