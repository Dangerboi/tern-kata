--!strict

-- Tests of the window half's queue of state pushes, outside Tern: `luau test/pushqueue_test.luau`.

local pushqueue = require("../pushqueue")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function setup(): (pushqueue.Queue, { string }, { (cx: any) -> () }, { string })
    local handled: { string } = {}
    local timers: { (cx: any) -> () } = {}
    local logs: { string } = {}
    local queue = pushqueue.new(function(pane: number, url: string, cx: any)
        if url == "bad" then error("boom") end
        table.insert(handled, pane .. ":" .. url .. ":" .. tostring(cx))
    end, function(run: (cx: any) -> ()) table.insert(timers, run) end, function(text: string) table.insert(logs, text) end)
    return queue, handled, timers, logs
end

test("adding does no work: the route returns at once and a timer reads the push", function()
    local queue, handled, timers = setup()
    queue:add(1, "u1")
    eq(#handled, 0)
    eq(#timers, 1)
    timers[1]("cx")
    eq(handled[1], "1:u1:cx")
end)

test("many pushes arm one timer, and the newest url of a pane replaces its older one", function()
    local queue, handled, timers = setup()
    queue:add(1, "old")
    queue:add(2, "b")
    queue:add(1, "new")
    eq(#timers, 1)
    timers[1]("cx")
    eq(#handled, 2)
    eq(handled[1], "1:new:cx")
    eq(handled[2], "2:b:cx")
end)

test("after a drain the next push arms a timer again", function()
    local queue, handled, timers = setup()
    queue:add(1, "a")
    timers[1]("cx")
    queue:add(1, "b")
    eq(#timers, 2)
    timers[2]("cx")
    eq(#handled, 2)
end)

test("a push that raises is logged and the others are still read", function()
    local queue, handled, timers, logs = setup()
    queue:add(1, "bad")
    queue:add(2, "ok")
    timers[1]("cx")
    eq(#handled, 1)
    eq(#logs, 1)
    assert(logs[1]:find("boom", 1, true), logs[1])
end)

harness.finish()
