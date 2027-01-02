--!strict

-- The state of the window half's watch of a Pane the plugin waits on (window.luau `pump`). The watch is a chain of timers whose delay
-- Tern keeps only as a lower bound (Tern 0.9.57 fires them far apart), so the looks' spacing is the clock's: the pace of the looks
-- (every 100 ms for the first 2 s of a launched Pane) and the 15 s a shell-started Pane is waited for are judged by the elapsed
-- milliseconds of a monotonic clock. Whether a launched Pane that exits failing failed at startup is judged by what the looks saw,
-- not by a clock (`failedAtStartup`): what counts is whether a look saw the Pane's surface or the Pane titled itself "kata tui", as
-- tern-kata does before it hands over to the fallback.
-- This file holds no Tern calls, so `luau test/panewatch_test.luau` tests it outside Tern; window.luau gives it `tern.now()`.

local M = {}

-- A launched Pane is looked at often this long, since it is the stretch in which it is likeliest to draw or fail.
M.STARTUP_MS = 2000
-- A Pane found by its title is waited on for this long to go live or to be relayed to. A shell titles the Pane with the command
-- line, so for a bare `tern-kata` the watch begins there, before tern-kata has said hello to Tern: the limit covers the longest
-- hello wait (paneHelloWait in cmd/tern-kata/handoff.go) and leaves the surface its own time after it. In tmux up to as much
-- again can go before the hello, which comes off the surface's time.
local HELLO_WAIT_MS = 5000
local SURFACE_WAIT_MS = 10000
M.RELAY_MS = HELLO_WAIT_MS + SURFACE_WAIT_MS

-- Delays between looks: a launched Pane in its startup window, a launched Pane after it, a Pane found by its title.
local STARTUP_POLL_MS = 100
local LAUNCHED_POLL_MS = 1000
local FOUND_POLL_MS = 200

-- `drew`: a look has seen the Pane's own surface live, so the Pane has drawn its screen. `handedOver`: tern-kata titled the Pane
-- FALLBACK_TITLE, as it does just before it hands the Pane to `kata tui`, the fallback, which never draws a tern-kata surface (a
-- failing quit of it is kata's, not a failed start).
-- `exitSeen`: a look has already seen the Pane exited before either, and gave the title event one more look to arrive.
-- `toasted`: the startup failure was said, so a look that finds the Pane still there closes it silently.
export type Watch = { since: number, drew: boolean, handedOver: boolean, exitSeen: boolean, toasted: boolean }

-- A watch that begins at `now` (milliseconds).
function M.start(now: number): Watch
    return { since = now, drew = false, handedOver = false, exitSeen = false, toasted = false }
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

-- A title the Pane set (Tern's title event, which carries the terminal's own title, not Tern's label for the Pane).
function M.sawTitle(watch: Watch, title: string)
    if title == M.FALLBACK_TITLE then watch.handedOver = true end
end

-- Whether a Pane seen exited with a failure failed at startup: no look saw its own surface and it did not hand over to `kata tui`.
-- A tern-kata (or the shell starting it) that is slow to fail, as on a loaded machine, is still one that failed at startup.
function M.failedAtStartup(watch: Watch): boolean
    return not watch.drew and not watch.handedOver
end

-- What a look that finds a launched Pane exited failing does: "silent" (close it) once it drew or handed over; else "wait" the first
-- time, one more look, since Tern delivers the title event on its own path and a `kata tui` that fails at once may exit before it
-- arrives; then "toast" (a startup failure, close it), until `M.saidFailure`.
function M.exitVerdict(watch: Watch): "silent" | "wait" | "toast"
    if watch.toasted or not M.failedAtStartup(watch) then return "silent" end
    if not watch.exitSeen then
        watch.exitSeen = true
        return "wait"
    end
    return "toast"
end

-- The startup failure was said. Told after the toast call, so a look stopped at the toast is followed by one that says it.
function M.saidFailure(watch: Watch)
    watch.toasted = true
end

-- One look at a launched Pane, given the Pane's info (`exited` is set once it exited) and `surfaceUp`, which asks whether its own
-- surface is live (called only for a Pane that has not exited). Returns what the caller does: "wait" (look again), "toast" (a
-- startup failure: say so, close the Pane), "close" (close the Pane silently) or "keep" (still running: deliver, look again). A
-- Pane that a look saw drawn, or that tern-kata handed over to `kata tui`, closes silently; any other failing exit toasts. The
-- surface is noted only after the exit check, as a Pane seen exited has no surface to see.
function M.launchedLook(watch: Watch, info: { exited: any? }, surfaceUp: () -> boolean): "wait" | "toast" | "close" | "keep"
    if info.exited ~= nil then
        local verdict = M.exitVerdict(watch)
        if verdict == "silent" then return "close" end
        if verdict == "wait" then return "wait" end
        return "toast"
    end
    if surfaceUp() then M.sawSurface(watch) end
    return "keep"
end

-- Whether a Pane found by its title has been waited on for as long as it is.
function M.waitedLongEnough(watch: Watch, now: number): boolean
    return now - watch.since >= M.RELAY_MS
end

-- A chain of looks made of one-shot timers. `on`: something is still waited for, which the look ends by setting it false; `armed`:
-- a timer for the next look is out; `turn` counts the armings, and only the newest one's timer runs; `stops` counts the looks in a
-- row that did not run to their end. Tern stops a plugin call after 500 ms of wall time (1.1.0), a blocked native call included:
-- every call after that raises, and nothing after it runs.
export type Looks = { on: boolean, armed: boolean, turn: number, stops: number }

-- How many looks in a row may be stopped before the chain ends: each stop pauses every timer of the plugin.
local MAX_STOPS = 3

function M.looks(): Looks
    return { on = false, armed = false, turn = 0, stops = 0 }
end

-- A chain about to be started, or one whose arming was stopped, waits from `now`; what its looks saw of the Pane stays.
function M.waitFrom(looks: Looks, watch: Watch, now: number)
    if not (looks.on and looks.armed) then watch.since = now end
end

-- Starts the chain of `looks`, or leaves the one already out to carry on. `arm` runs a function once, later. Each look arms the
-- next one before it does anything else, so a look that is stopped midway is followed by another. Should the arming itself be
-- stopped, the next call here starts the chain again. After `MAX_STOPS` stopped looks in a row the chain ends, and `giveUp`
-- runs in a call of its own; the next call here starts a new chain.
function M.keepLooking(looks: Looks, arm: (run: (cx: any) -> ()) -> (), look: (cx: any) -> (), giveUp: ((cx: any) -> ())?)
    local function armNext()
        looks.turn += 1
        local turn = looks.turn
        arm(function(cx: any)
            -- A stopped arming may have left its timer out, and a later one replaced it.
            if turn ~= looks.turn then return end
            looks.armed = false
            if not looks.on then return end
            if looks.stops >= MAX_STOPS then
                looks.on = false
                if giveUp ~= nil then giveUp(cx) end
                return
            end
            armNext()
            looks.stops += 1
            look(cx)
            looks.stops = 0
        end)
        looks.armed = true
    end
    if not looks.on then looks.stops = 0 end
    looks.on = true
    if not looks.armed then armNext() end
end

return M
