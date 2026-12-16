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

test("an exit after two looks saw the fallback's title is not a startup failure though it never drew a surface", function()
    local watch = panewatch.start(1000)
    panewatch.sawRunning(watch, "kata tui")
    panewatch.sawRunning(watch, "acme-shop · kata") -- kata may title the terminal itself once it runs
    eq(panewatch.failedAtStartup(watch), false)
end)

test("an exit after one look saw the fallback's title with no surface is a startup failure", function()
    local watch = panewatch.start(1000)
    panewatch.sawRunning(watch, "kata tui")
    eq(panewatch.failedAtStartup(watch), true)
end)

test("a tern-kata seen running under its own title however long is still a startup failure when it fails before it draws", function()
    local watch = panewatch.start(1000)
    for _, title in { "tern-kata", "/home/me/bin/tern-kata", [[C:\bin\TERN-KATA.EXE]], "tern-kata --issue x", "", "  " } do
        for _ = 1, 5 do panewatch.sawRunning(watch, title) end
    end
    panewatch.sawRunning(watch, nil)
    eq(panewatch.failedAtStartup(watch), true)
end)

test("a launched Pane is looked at once a second after its startup window", function()
    local watch = panewatch.start(0)
    eq(panewatch.delay(true, watch, 1999), 100)
    eq(panewatch.delay(true, watch, 2000), 1000)
end)

test("a Pane found by its title is looked at every 200 ms and given up on after 10 s of real time", function()
    local watch = panewatch.start(300)
    eq(panewatch.delay(false, watch, 300), 200)
    eq(panewatch.waitedLongEnough(watch, 300 + 9999), false)
    eq(panewatch.waitedLongEnough(watch, 300 + 10000), true)
end)

harness.finish()
