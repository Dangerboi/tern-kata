--!strict

-- Tests of the Pane watch's clock, outside Tern: `luau test/panewatch_test.luau`.

local panewatch = require("../panewatch")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

-- A clock that moves by `step` milliseconds per look: a step of 100 is a timer that fires on time, a step of 700 one that fires far
-- later than it was asked to, as Tern 0.9.57's do. Returns the milliseconds at which the watch stops being a startup watch and the
-- number of looks until then.
local function looksUntilStartupEnds(step: number): (number, number)
    local clock = 5000
    local watch = panewatch.start(clock)
    local looks = 0
    while panewatch.delay(true, watch, clock) == 100 do
        clock += step
        looks += 1
    end
    return clock - watch.since, looks
end

test("the startup window is 2 s of real time however far apart the looks fall", function()
    local timely, timelyLooks = looksUntilStartupEnds(100)
    eq(timely, 2000)
    eq(timelyLooks, 20)
    local sparse, sparseLooks = looksUntilStartupEnds(700)
    eq(sparse >= 2000 and sparse < 2700, true)
    eq(sparseLooks, 3)
end)

test("an exit before any look saw the Pane's own surface is a startup failure however late the look falls", function()
    local watch = panewatch.start(1000)
    eq(panewatch.failedAtStartup(watch), true)
end)

test("an exit after a look saw the Pane's own surface is not a startup failure", function()
    local watch = panewatch.start(1000)
    panewatch.sawSurface(watch)
    eq(panewatch.failedAtStartup(watch), false)
end)

test("an exit after the Pane titled itself kata tui, the fallback, is not a startup failure though it never drew a surface", function()
    local watch = panewatch.start(1000)
    panewatch.sawTitle(watch, "kata tui")
    eq(panewatch.failedAtStartup(watch), false)
end)

test("a failing exit seen before the hand-over is heard gets one more look, then toasts; one heard meanwhile closes silently", function()
    local late = panewatch.start(1000)
    eq(panewatch.exitVerdict(late), "wait")
    panewatch.sawTitle(late, "kata tui")
    eq(panewatch.exitVerdict(late), "silent")
    local failed = panewatch.start(1000)
    eq(panewatch.exitVerdict(failed), "wait")
    eq(panewatch.exitVerdict(failed), "toast")
    local drew = panewatch.start(1000)
    panewatch.sawSurface(drew)
    eq(panewatch.exitVerdict(drew), "silent")
end)

test("a Pane that titled itself anything but kata tui is still a startup failure when it fails before it draws", function()
    local watch = panewatch.start(1000)
    for _, title in { "tern-kata", "/home/me/bin/tern-kata", [[C:\Program Files\PowerShell\7\pwsh.exe]], "kata", "Kata TUI", "sh", "" } do
        panewatch.sawTitle(watch, title)
    end
    eq(panewatch.failedAtStartup(watch), true)
end)

test("a launched Pane is looked at once a second after its startup window", function()
    local watch = panewatch.start(0)
    eq(panewatch.delay(true, watch, 1999), 100)
    eq(panewatch.delay(true, watch, 2000), 1000)
end)

test("a Pane found by its title is looked at every 200 ms and given up on after 15 s of real time", function()
    local watch = panewatch.start(300)
    eq(panewatch.delay(false, watch, 300), 200)
    eq(panewatch.waitedLongEnough(watch, 300 + 14999), false)
    eq(panewatch.waitedLongEnough(watch, 300 + 15000), true)
end)

test("a shell-started Pane that goes live 9 s after a 5 s hello wait is still waited on", function()
    -- A shell titles the Pane "tern-kata" for that command line, so the hello wait is spent from the watch before tern-kata can draw.
    local watch = panewatch.start(300)
    eq(panewatch.waitedLongEnough(watch, 300 + 5000 + 9000), false)
end)

test("a launched Pane that fails between two looks that found it running toasts", function()
    local watch = panewatch.start(0)
    -- Look 1: running, no surface yet (the screen is not up). Look 2: it has exited failing.
    eq(panewatch.launchedLook(watch, { exited = nil }, function() return false end), "keep")
    eq(panewatch.launchedLook(watch, { exited = 1 }, function() error("an exited Pane has no surface to ask") end), "wait")
    eq(panewatch.launchedLook(watch, { exited = 1 }, function() return false end), "toast")
end)

test("a launched Pane that fails after a look saw its surface closes silently", function()
    local watch = panewatch.start(0)
    eq(panewatch.launchedLook(watch, { exited = nil }, function() return true end), "keep")
    eq(panewatch.launchedLook(watch, { exited = 1 }, function() return false end), "close")
end)

-- A window's timers: `arm` queues a run, `fire` runs the oldest one and says whether it raised, as Tern stops a call.
local function timers()
    local queued: { (any) -> () } = {}
    return queued, function(run: (any) -> ()) table.insert(queued, run) end, function(): boolean
        local run = table.remove(queued, 1) :: (any) -> ()
        return (pcall(run, "cx"))
    end
end

test("a look stopped midway is followed by another, which delivers the owed click exactly once", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local owed, delivered = { "click" }, {}
    local taken = 0
    panewatch.keepLooking(looks, arm, function()
        taken += 1
        if taken == 1 then error("tern: timer exceeded 500 ms of wall time") end
        while #owed > 0 do table.insert(delivered, table.remove(owed, 1)) end
        looks.on = false
    end)
    eq(fire(), false)
    while #queued > 0 do fire() end
    eq(#delivered, 1)
    eq(looks.on, false)
    eq(taken, 2)
end)

test("a Pane has one chain of looks, however often it is asked for and through a finished watch", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local taken = 0
    local function look() taken += 1 end
    panewatch.keepLooking(looks, arm, look)
    panewatch.keepLooking(looks, arm, look)
    eq(#queued, 1)
    fire()
    eq(#queued, 1)
    looks.on = false
    panewatch.keepLooking(looks, arm, look)
    eq(#queued, 1)
    looks.on = false
    fire()
    eq(#queued, 0)
    eq(taken, 1)
end)

test("a chain whose next look could not be armed is started again when asked", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local taken, stopped = 0, false
    local function armUnlessStopped(run: (any) -> ())
        if stopped then error("tern: timer exceeded 500 ms of wall time") end
        arm(run)
    end
    local function look() taken += 1 end
    panewatch.keepLooking(looks, armUnlessStopped, look)
    stopped = true
    eq(fire(), false)
    eq(#queued, 0)
    stopped = false
    panewatch.keepLooking(looks, armUnlessStopped, look)
    eq(#queued, 1)
    fire()
    eq(taken, 1)
end)

test("a startup failure is toasted once, though the look that said it was stopped before it closed the Pane", function()
    local watch = panewatch.start(0)
    eq(panewatch.exitVerdict(watch), "wait")
    eq(panewatch.exitVerdict(watch), "toast")
    -- stopped at the toast call: the next look says it
    eq(panewatch.exitVerdict(watch), "toast")
    panewatch.saidFailure(watch)
    eq(panewatch.exitVerdict(watch), "silent")
end)

local STOPPED = "tern: timer exceeded 500 ms of wall time"

test("an arming stopped after its timer was made leaves one chain", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local stopped, taken = true, 0
    local function armAndStop(run: (any) -> ())
        arm(run)
        if stopped then error(STOPPED) end
    end
    local function look() taken += 1 end
    eq((pcall(panewatch.keepLooking, looks, armAndStop, look)), false)
    stopped = false
    panewatch.keepLooking(looks, armAndStop, look)
    fire()
    fire()
    eq(taken, 1)
    eq(#queued, 1)
end)

test("a chain whose arming was stopped after its timer was made still looks, though nothing asks again", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local taken, stopped = 0, true
    eq((pcall(panewatch.keepLooking, looks, function(run: (any) -> ())
        arm(run)
        if stopped then error(STOPPED) end
    end, function() taken += 1; looks.on = false end)), false)
    stopped = false
    eq(#queued, 1)
    fire()
    eq(taken, 1)
end)

test("a look stopped three times in a row ends the chain, which gives up in a call of its own, and a later one starts anew", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local taken, gaveUp, stopping = 0, 0, true
    local function look()
        taken += 1
        if stopping then error(STOPPED) end
    end
    local function giveUp() gaveUp += 1 end
    panewatch.keepLooking(looks, arm, look, giveUp)
    for _ = 1, 10 do
        if #queued > 0 then fire() end
    end
    eq(taken, 3)
    eq(gaveUp, 1)
    eq(#queued, 0)
    eq(looks.on, false)
    stopping = false
    panewatch.keepLooking(looks, arm, look, giveUp)
    fire()
    eq(taken, 4)
    eq(gaveUp, 1)
end)

test("stopped looks with a whole one between them do not end the chain", function()
    local queued, arm, fire = timers()
    local looks = panewatch.looks()
    local taken = 0
    panewatch.keepLooking(looks, arm, function()
        taken += 1
        if taken % 3 ~= 0 then error(STOPPED) end
    end)
    for _ = 1, 9 do fire() end
    eq(taken, 9)
    eq(#queued, 1)
end)

test("a chain started again after a stopped arming waits from then, and one still out keeps its time", function()
    local _, arm = timers()
    local looks = panewatch.looks()
    local watch = panewatch.start(0)
    panewatch.sawSurface(watch)
    eq((pcall(panewatch.keepLooking, looks, function() error(STOPPED) end, function() end)), false)
    panewatch.waitFrom(looks, watch, 20000)
    eq(panewatch.waitedLongEnough(watch, 20001), false)
    eq(watch.drew, true)
    panewatch.keepLooking(looks, arm, function() end)
    panewatch.waitFrom(looks, watch, 90000)
    eq(watch.since, 20000)
end)

harness.finish()
