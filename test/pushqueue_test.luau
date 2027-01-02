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
    -- A url that starts with "k" is one a window already shows: placed without a decode.
    local queue = pushqueue.new(function(pane: number, url: string, cx: any, may_decode: boolean): string
        if url == "bad" then error("boom") end
        if url:sub(1, 1) == "k" then
            table.insert(handled, pane .. ":" .. url .. ":" .. tostring(cx))
            return "placed"
        end
        if not may_decode then return "deferred" end
        table.insert(handled, pane .. ":" .. url .. ":" .. tostring(cx))
        return "decoded"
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
    queue:add(2, "k2")
    queue:add(1, "new")
    eq(#timers, 1)
    timers[1]("cx")
    eq(#handled, 2)
    eq(handled[1], "1:new:cx")
    eq(handled[2], "2:k2:cx")
end)

test("a push naming a host replaces what waits for that host's other panes, so an older state is never read after it", function()
    local queue, handled, timers = setup()
    queue:add(1, "s?h=A&d=0")
    queue:add(2, "s?h=A&d=0")
    queue:add(3, "s?h=B&d=0")
    queue:add(4, "u4")
    queue:add(1, "s?h=A&d=1")
    timers[1]("cx")
    eq(handled[1], "1:s?h=A&d=1:cx")
    timers[2]("cx")
    eq(handled[2], "2:s?h=A&d=1:cx")
    timers[3]("cx")
    eq(handled[3], "3:s?h=B&d=0:cx")
    timers[4]("cx")
    eq(handled[4], "4:u4:cx")
end)

test("a deferred push takes its host's newer url added after the drain", function()
    local queue, handled, timers = setup()
    queue:add(1, "s?h=A&d=0")
    queue:add(2, "s?h=B&d=0")
    timers[1]("cx")
    eq(handled[1], "1:s?h=A&d=0:cx")
    queue:add(3, "s?h=B&d=1")
    timers[2]("cx")
    eq(handled[2], "2:s?h=B&d=1:cx")
end)

test("a tick decodes one push at most: the rest wait for the next timer, oldest first", function()
    local queue, handled, timers = setup()
    queue:add(1, "a")
    queue:add(2, "b")
    queue:add(3, "c")
    timers[1]("cx")
    eq(#handled, 1)
    eq(handled[1], "1:a:cx")
    eq(#timers, 2)
    timers[2]("cx")
    eq(#handled, 2)
    eq(handled[2], "2:b:cx")
    eq(#timers, 3)
    timers[3]("cx")
    eq(handled[3], "3:c:cx")
    timers[4]("cx")
    eq(#timers, 4)
    eq(#handled, 3)
end)

test("pushes that need no decode are placed in the same tick, before or after the one decode", function()
    local queue, handled, timers = setup()
    for pane = 1, 16 do queue:add(pane, if pane == 1 then "new" else "k") end
    timers[1]("cx")
    eq(#handled, 16)
    timers[2]("cx")
    eq(#timers, 2)
    eq(#handled, 16)
end)

test("a deferred push keeps its place, and a newer push of its pane replaces it", function()
    local queue, handled, timers = setup()
    queue:add(1, "a")
    queue:add(2, "b")
    timers[1]("cx")
    queue:add(2, "b2")
    queue:add(3, "c")
    timers[2]("cx")
    eq(handled[2], "2:b2:cx")
    timers[3]("cx")
    eq(handled[3], "3:c:cx")
    eq(#handled, 3)
end)

test("after a drain the next push arms a timer again", function()
    local queue, handled, timers = setup()
    queue:add(1, "a")
    timers[1]("cx")
    timers[2]("cx")
    queue:add(1, "b")
    eq(#timers, 3)
    timers[3]("cx")
    eq(#handled, 2)
end)

test("a push that raises is logged and the others are still read", function()
    local queue, handled, timers, logs = setup()
    queue:add(1, "bad")
    queue:add(2, "ok")
    timers[1]("cx")
    eq(#handled, 0)
    eq(#logs, 1)
    assert(logs[1]:find("boom", 1, true), logs[1])
    timers[2]("cx")
    eq(#handled, 1)
end)

test("a closed pane's pending push is dropped, so no tick reads it after the pane is forgotten", function()
    local queue, handled, timers = setup()
    queue:add(1, "a")
    queue:add(2, "b")
    queue:drop(1)
    queue:drop(9)
    timers[1]("cx")
    eq(#handled, 1)
    eq(handled[1], "2:b:cx")
    queue:add(1, "again")
    timers[2]("cx")
    eq(handled[2], "1:again:cx")
end)

-- Tern stops a call over its time: the read raises, and so does every call after it, the log's too.
local function stoppedQueue(stops: number): (pushqueue.Queue, { string }, () -> ())
    local handled: { string } = {}
    local timers: { (cx: any) -> () } = {}
    local function stopped() error("tern: timer exceeded 500 ms of wall time") end
    local left = stops
    local queue = pushqueue.new(function(pane: number, url: string): string
        if url == "slow" and left > 0 then
            left -= 1
            stopped()
        end
        table.insert(handled, pane .. ":" .. url)
        return "placed"
    end, function(run: (cx: any) -> ()) table.insert(timers, run) end, function() stopped() end)
    local function fireAll()
        while #timers > 0 do pcall(table.remove(timers, 1) :: any, "cx") end
    end
    return queue, handled, fireAll
end

test("a read stopped midway is made again, and the pushes behind it are read", function()
    local queue, handled, fireAll = stoppedQueue(1)
    queue:add(1, "slow")
    queue:add(2, "b")
    fireAll()
    eq(table.concat(handled, " "), "1:slow 2:b")
end)

test("a push whose read is stopped twice is given up, and the others are read", function()
    local queue, handled, fireAll = stoppedQueue(math.huge)
    queue:add(1, "slow")
    queue:add(2, "b")
    fireAll()
    eq(table.concat(handled, " "), "2:b")
end)

-- `stops` reads of a url are stopped, whichever pane they are for; `handled` is "pane:url" of each read that ended.
local function stoppedUrl(stops: { [string]: number }): (pushqueue.Queue, { string }, () -> (), () -> number, () -> ())
    local handled: { string } = {}
    local timers: { (cx: any) -> () } = {}
    local stopped = 0
    local queue = pushqueue.new(function(pane: number, url: string): string
        if (stops[url] or 0) > 0 then
            stops[url] -= 1
            stopped += 1
            error("tern: timer exceeded 500 ms of wall time")
        end
        table.insert(handled, pane .. ":" .. url)
        return "placed"
    end, function(run: (cx: any) -> ()) table.insert(timers, run) end, function() error("tern: timer exceeded 500 ms of wall time") end)
    local function fire() pcall(table.remove(timers, 1) :: any, "cx") end
    local function fireAll()
        while #timers > 0 do fire() end
    end
    return queue, handled, fireAll, function() return stopped end, fire
end

test("a url given up is given up for every pane that waits on it", function()
    local url = "s?h=A&d=0"
    local queue, handled, fireAll, stopped = stoppedUrl({ [url] = math.huge })
    for pane = 1, 4 do queue:add(pane, url) end
    queue:add(9, "b")
    fireAll()
    eq(stopped(), 2)
    eq(table.concat(handled, " "), "9:b")
end)

test("a url replaced after a stopped read gets its two reads when it comes again", function()
    local old, new = "s?h=A&d=0", "s?h=A&d=1"
    local stops = { [old] = 1 }
    local queue, handled, fireAll, _, fire = stoppedUrl(stops)
    queue:add(1, old)
    fire()
    queue:add(1, new)
    fireAll()
    queue:add(1, old)
    stops[old] = 1
    fireAll()
    eq(table.concat(handled, " "), "1:" .. new .. " 1:" .. old)
end)

harness.finish()
