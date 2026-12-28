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

harness.finish()
