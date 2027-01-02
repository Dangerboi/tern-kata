--!strict

-- Tests of the window half's one-time state request, on fakes, outside Tern: `luau test/statepull_test.luau`.

local statepull = require("../statepull")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

type Sent = { id: number, done: (cx: any, answer: any) -> () }

local function setup()
    local f = {
        clock = 0,
        hosts = {
            { id = 1, kind = "local", panes = { 1 } },
            { id = 2, kind = "remote", panes = { 20, 21 } },
            { id = 3, kind = "remote", panes = { 30 } },
        } :: { statepull.Host }?,
        sent = {} :: { Sent },
        accepted = {} :: { string },
        focused = nil :: number?,
        timers = {} :: { { ms: number, run: (cx: any) -> () } },
        pull = nil :: any,
    }
    f.pull = statepull.new({
        now = function(): number return f.clock end,
        hosts = function(_cx: any): { statepull.Host }? return f.hosts end,
        send = function(_cx: any, id: number, done: (cx: any, answer: any) -> ()) table.insert(f.sent, { id = id, done = done }) end,
        accept = function(pane: number, url: string) table.insert(f.accepted, pane .. ":" .. url) end,
        focused = function(_cx: any): number? return f.focused end,
        later = function(ms: number, run: (cx: any) -> ()) table.insert(f.timers, { ms = ms, run = run }) end,
    })
    local function focus(pane: number?) f.pull:focus("cx", pane, f.hosts) end
    return f, focus
end

test("a focused Pane of a remote host asks it, and the answer is taken for that Pane", function()
    local f, focus = setup()
    focus(20)
    eq(#f.sent, 1)
    eq(f.sent[1].id, 2)
    f.sent[1].done("cx", { url = "u" })
    eq(f.accepted[1], "20:u")
end)

test("Tern's host list is asked from as it comes, its lists under a protected metatable", function()
    local f, focus = setup()
    local panes = setmetatable({ 20, 21 }, { __metatable = false }) :: any
    f.hosts = { { id = 2, kind = "remote", panes = panes } }
    focus(20)
    f.pull:drop(20)
    f.sent[1].done("cx", { url = "u" })
    eq(f.accepted[1], "21:u")
end)

test("the window machine's own Pane, a Pane no host lists, no Pane and an unread host list ask nothing", function()
    local f, focus = setup()
    focus(1)
    focus(99)
    focus(nil)
    f.pull:focus("cx", 20, nil)
    eq(#f.sent, 0)
end)

test("a host that pushed before is still asked: its pushes may no longer reach the window", function()
    local f, focus = setup()
    f.pull:pushed(21)
    focus(20)
    eq(#f.sent, 1)
end)

test("each later focus asks again, at most once every 5 s per host", function()
    local f, focus = setup()
    focus(20)
    f.sent[1].done("cx", { url = "u" })
    f.clock = statepull.SPACING_MS - 1
    focus(21)
    focus(30)
    eq(#f.sent, 2)
    eq(f.sent[2].id, 3)
    f.clock = statepull.SPACING_MS
    focus(20)
    eq(#f.sent, 3)
end)

test("a failed call does not hold the next focus off", function()
    local f, focus = setup()
    focus(20)
    f.sent[1].done(nil, nil)
    focus(20)
    eq(#f.sent, 2)
end)

test("a failed call is tried once more from a timer, and never a third time", function()
    local f, focus = setup()
    focus(20)
    f.focused = 21
    f.sent[1].done(nil, nil)
    eq(#f.timers, 1)
    eq(f.timers[1].ms, statepull.RETRY_MS)
    f.timers[1].run("cx")
    eq(#f.sent, 2)
    f.sent[2].done(nil, nil)
    eq(#f.timers, 1)
end)

test("the retry is one per host, and is not sent once the focus left the host or another ask went out", function()
    local f, focus = setup()
    focus(20)
    f.sent[1].done(nil, nil)
    focus(20)
    f.sent[2].done(nil, nil)
    eq(#f.timers, 1)
    f.focused = 30
    f.timers[1].run("cx")
    eq(#f.sent, 2)
    focus(20)
    f.sent[3].done(nil, nil)
    focus(20)
    f.focused = 20
    f.timers[2].run("cx")
    eq(#f.sent, 4)
end)

test("another host in the slot of a removed one is asked at once, and never given the old answer", function()
    local f, focus = setup()
    f.hosts = { { id = 2, kind = "remote", address = "a", panes = { 20 } } }
    focus(20)
    f.hosts = { { id = 2, kind = "remote", address = "b", panes = { 20 } } }
    f.sent[1].done("cx", { url = "old" })
    eq(#f.accepted, 0)
    focus(20)
    eq(#f.sent, 2)
end)

test("an answer is dropped when a push of the host arrived while it was out, even from a Pane closed since", function()
    local f, focus = setup()
    focus(20)
    f.pull:pushed(21)
    f.sent[1].done("cx", { url = "old" })
    eq(#f.accepted, 0)
    f.clock = statepull.SPACING_MS
    focus(20)
    f.pull:pushed(21)
    f.pull:drop(21)
    f.hosts = { { id = 2, kind = "remote", panes = { 20 } } }
    f.sent[2].done("cx", { url = "old" })
    eq(#f.accepted, 0)
end)

test("a push of another host while the ask is out leaves the answer to be taken", function()
    local f, focus = setup()
    focus(20)
    f.pull:pushed(30)
    f.sent[1].done("cx", { url = "u" })
    eq(f.accepted[1], "20:u")
end)

test("when the asking Pane closed, the answer goes to another of the host's, whether Tern's list has dropped it or not yet", function()
    local f, focus = setup()
    focus(20)
    f.pull:drop(20)
    f.sent[1].done("cx", { url = "u" })
    eq(f.accepted[1], "21:u")
    focus(30)
    f.hosts = { { id = 3, kind = "remote", panes = {} } }
    f.sent[2].done("cx", { url = "u" })
    eq(#f.accepted, 1)
end)

test("an answer with no url and a host that is gone take nothing", function()
    local f, focus = setup()
    for _, answer in { {}, { url = 3 } } :: { any } do
        focus(20)
        f.sent[#f.sent].done("cx", answer)
        f.clock += statepull.SPACING_MS
    end
    focus(20)
    f.hosts = {}
    f.sent[#f.sent].done("cx", { url = "u" })
    eq(#f.sent, 3)
    eq(#f.accepted, 0)
end)

test("a retry whose arming was stopped midway leaves the host one for the next failed ask", function()
    local f, focus = setup()
    focus(20)
    local arm = f.pull._env.later
    f.pull._env.later = function() error("tern: timer exceeded 500 ms of wall time") end
    pcall(f.sent[1].done, "cx", nil)
    f.pull._env.later = arm
    focus(20)
    f.sent[2].done("cx", nil)
    eq(#f.timers, 1)
end)

harness.finish()
