--!strict

-- Tests of the host half's Host state push, on fakes, outside Tern: `luau test/statepush_test.luau`.

local snapshot = require("../snapshot")
local statepush = require("../statepush")
local workersummary = require("../workersummary")
local codec = require("./jsoncodec")
local harness = require("./harness")

local test = harness.test
local json = codec.json

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

type Fake = {
    push: statepush.Push,
    sent: { { pane: string, url: string } },
    kv: { [string]: any },
    kvWrites: number,
    logs: { string },
    clock: number,
}

local function fake(): Fake
    local f: Fake = { sent = {}, kv = {}, kvWrites = 0, logs = {}, clock = 0, push = nil :: any }
    f.push = statepush.new({
        json = json,
        kv_set = function(key: string, value: any)
            f.kv[key] = value
            f.kvWrites += 1
        end,
        log = function(text: string) table.insert(f.logs, text) end,
        now = function(): number return f.clock end,
    })
    return f
end

local function cx(f: Fake, name: string, raises: boolean?): statepush.Cx
    return {
        open = function(_self: any, url: string)
            if raises then error("window gone") end
            table.insert(f.sent, { pane = name, url = url })
        end,
    }
end

local function worker(running: number): workersummary.Summary
    return { executor = "box", pid = 1, running = running, capacity = 2, inUse = running, held = {}, spend = {} }
end

local function sentTo(f: Fake, name: string): number
    local n = 0
    for _, s in f.sent do if s.pane == name then n += 1 end end
    return n
end

test("a change of a section goes to every kept window as a state url, and to tern.kv as the cut snapshot", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    f.push:keep(2, cx(f, "b"))
    f.push:section("worker", worker(1))
    eq(sentTo(f, "a"), 1); eq(sentTo(f, "b"), 1)
    local snap = snapshot.decode(f.sent[1].url, json)
    assert(snap ~= nil and snap.worker ~= nil)
    eq(snap.worker.running, 1)
    local stored = snapshot.read(f.kv[snapshot.KV_KEY])
    assert(stored ~= nil and stored.worker ~= nil)
    eq(stored.worker.running, 1)
end)

test("the same state again sends nothing and writes nothing", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    f.push:section("worker", worker(1))
    f.push:section("worker", worker(1))
    eq(#f.sent, 1); eq(f.kvWrites, 1)
    f.push:section("worker", worker(2))
    eq(#f.sent, 2); eq(f.kvWrites, 2)
end)

test("no worker is a state too: the section goes, and the copy in tern.kv forgets the worker", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    f.push:section("worker", worker(1))
    f.push:section("worker", nil)
    eq(#f.sent, 2)
    local snap = snapshot.decode(f.sent[2].url, json)
    assert(snap ~= nil)
    eq(snap.worker, nil)
    local stored = snapshot.read(f.kv[snapshot.KV_KEY])
    assert(stored ~= nil)
    eq(stored.worker, nil)
end)

test("a window that is kept after the push has the current state sent to it, and again on every later event of its pane", function()
    local f = fake()
    f.push:section("worker", worker(1))
    eq(#f.sent, 0)
    f.push:keep(1, cx(f, "a"))
    eq(sentTo(f, "a"), 1)
    f.push:keep(1, cx(f, "a"))
    eq(sentTo(f, "a"), 2)
    f.push:keep(1, cx(f, "a"))
    eq(sentTo(f, "a"), 3)
end)

test("a window kept before any state is known is sent nothing", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    eq(#f.sent, 0)
    eq(f.kvWrites, 0)
end)

test("a pane that exited is no longer sent to", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    f.push:keep(2, cx(f, "b"))
    f.push:drop(1)
    f.push:section("worker", worker(1))
    eq(sentTo(f, "a"), 0); eq(sentTo(f, "b"), 1)
end)

test("a window that raises does not stop the others, and is logged once per failing text", function()
    local f = fake()
    f.push:keep(1, cx(f, "bad", true))
    f.push:keep(2, cx(f, "good"))
    f.push:section("worker", worker(1))
    eq(sentTo(f, "good"), 1)
    eq(#f.logs, 1)
    f.push:section("worker", worker(2))
    eq(sentTo(f, "good"), 2)
    eq(#f.logs, 1)
end)

test("no more than the cap of panes are kept: the oldest goes", function()
    local f = fake()
    for pane = 1, statepush.MAX_KEPT + 3 do f.push:keep(pane, cx(f, "p" .. pane)) end
    f.push:section("worker", worker(1))
    eq(#f.sent, statepush.MAX_KEPT)
    eq(sentTo(f, "p1"), 0); eq(sentTo(f, "p3"), 0); eq(sentTo(f, "p4"), 1)
end)

test("keeping a pane again replaces its context without making it the newest to leave", function()
    local f = fake()
    f.push:keep(1, cx(f, "old"))
    f.push:keep(1, cx(f, "new"))
    f.push:section("worker", worker(1))
    eq(sentTo(f, "old"), 0); eq(sentTo(f, "new"), 1)
end)

test("several sections set at once send one url, not one per section", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    f.push:section("worker", worker(1))
    f.push:sections({ bindings = { folders = { ["/a"] = { project = "alpha" } }, status = "ok" }, ready = { alpha = { total = 1, issues = {}, onDaemon = true } } }, {})
    eq(#f.sent, 2)
    local snap = snapshot.decode(f.sent[2].url, json)
    assert(snap ~= nil and snap.bindings ~= nil and snap.ready ~= nil and snap.worker ~= nil)
    f.push:sections({}, { "bindings", "ready" })
    eq(#f.sent, 3)
    local gone = snapshot.decode(f.sent[3].url, json)
    assert(gone ~= nil)
    eq(gone.bindings, nil)
    eq(gone.ready, nil)
    assert(gone.worker ~= nil)
    f.push:sections({}, { "bindings" })
    eq(#f.sent, 3)
end)

test("keep evicts the pane least recently kept: a pane that has an event again moves to the back", function()
    local f = fake()
    f.push:section("worker", worker(1))
    for pane = 1, statepush.MAX_KEPT do f.push:keep(pane, cx(f, "p" .. pane)) end
    f.push:keep(1, cx(f, "p1"))
    f.push:keep(statepush.MAX_KEPT + 1, cx(f, "p17"))
    f.sent = {}
    f.push:section("worker", worker(2))
    eq(sentTo(f, "p1"), 1)
    eq(sentTo(f, "p2"), 0)
    eq(sentTo(f, "p17"), 1)
end)

test("a held push sends and writes nothing until it is released, then sends the whole state once", function()
    local f = fake()
    f.push:hold()
    f.push:keep(1, cx(f, "a"))
    f.push:section("worker", worker(1))
    f.push:section("host", "feed0001")
    eq(#f.sent, 0)
    eq(f.kvWrites, 0)
    f.push:keep(2, cx(f, "b"))
    eq(#f.sent, 0)
    f.push:release()
    eq(sentTo(f, "a"), 1); eq(sentTo(f, "b"), 1)
    eq(f.kvWrites, 1)
    local snap = snapshot.decode(f.sent[1].url, json)
    assert(snap ~= nil and snap.worker ~= nil)
    eq(snap.host, "feed0001")
    f.push:release()
    eq(#f.sent, 2)
end)

test("an ask gets the url a window is sent: nil while unknown, and at the release while held", function()
    local f = fake()
    local got: { string } = {}
    local function answer(url: string?) table.insert(got, url or "none") end
    f.push:ask(answer)
    f.push:hold()
    f.push:section("worker", worker(1))
    f.push:ask(answer)
    eq(#got, 1)
    eq(got[1], "none")
    f.push:keep(1, cx(f, "a"))
    f.push:release()
    eq(got[2], f.sent[1].url)
    f.push:release()
    f.push:ask(answer)
    eq(#got, 3)
    eq(got[3], f.sent[1].url)
end)

test("the url names the host id outside the payload while it is known, and not before", function()
    local f = fake()
    f.push:keep(1, cx(f, "a"))
    f.push:section("worker", worker(1))
    assert(not f.sent[1].url:find("&h=", 1, true), f.sent[1].url)
    eq(snapshot.hostOf(f.sent[1].url), nil)
    f.push:section("host", "feed 0001")
    eq(snapshot.hostOf(f.sent[2].url), "feed 0001")
    assert(f.sent[2].url:find("&h=feed%200001&d=", 1, true), f.sent[2].url)
    -- the id is not read out of the payload text
    assert(snapshot.payloadOf(f.sent[2].url) ~= nil)
end)

test("a title event's context gets the state at once, then at most once per pane every GLANCE_MS, and every change at once", function()
    local f = fake()
    f.push:section("worker", worker(1))
    f.push:glance(1, cx(f, "chat"))
    eq(sentTo(f, "chat"), 1)
    -- An agent's spinner: many titles a second send nothing more.
    for i = 1, 20 do
        f.clock += 100
        f.push:glance(1, cx(f, "chat"))
    end
    eq(sentTo(f, "chat"), 1)
    f.clock += statepush.GLANCE_MS
    f.push:glance(1, cx(f, "chat"))
    eq(sentTo(f, "chat"), 2)
    -- A change goes to the kept context whatever the last glance was.
    f.push:section("worker", worker(2))
    eq(sentTo(f, "chat"), 3)
    -- Each pane counts its own sends.
    f.push:glance(2, cx(f, "other"))
    eq(sentTo(f, "other"), 1)
end)

test("a title event before the state is known keeps the context and sends nothing until it is", function()
    local f = fake()
    f.push:glance(1, cx(f, "chat"))
    eq(#f.sent, 0)
    f.push:section("worker", nil)
    eq(sentTo(f, "chat"), 1)
end)

test("busy chats never push a terminal pane's context out: a change still reaches it", function()
    local f = fake()
    f.push:section("worker", worker(1))
    f.push:keep(1, cx(f, "shell"))
    for pane = 2, statepush.MAX_KEPT + 10 do f.push:glance(pane, cx(f, "chat" .. pane)) end
    f.push:section("worker", worker(2))
    eq(sentTo(f, "shell"), 2)
end)

test("more chats than a pool keeps still send each one at most once per GLANCE_MS", function()
    local f = fake()
    f.push:section("worker", worker(1))
    local chats = statepush.MAX_KEPT + 8
    -- The chats take turns setting their titles, 50 ms apart, for less than GLANCE_MS: each is sent the state once.
    for round = 1, 3 do
        for pane = 1, chats do
            f.clock += 50
            f.push:glance(pane, cx(f, "chat"))
        end
    end
    assert(f.clock < statepush.GLANCE_MS, "the rounds took " .. f.clock .. " ms")
    eq(sentTo(f, "chat"), chats)
end)

test("a chat pushed out of its pool when the state changed is sent the new state at its next title", function()
    local f = fake()
    f.push:section("worker", worker(1))
    f.push:glance(1, cx(f, "one"))
    for pane = 2, statepush.MAX_KEPT + 1 do f.push:glance(pane, cx(f, "chat")) end
    f.push:section("worker", worker(2))
    eq(sentTo(f, "one"), 1)
    f.clock += 100
    f.push:glance(1, cx(f, "one"))
    eq(sentTo(f, "one"), 2)
end)

test("a chat out of its pool while the state changed and changed back is sent it at its next title", function()
    local f = fake()
    f.push:section("worker", worker(1))
    f.push:glance(1, cx(f, "one"))
    for pane = 2, statepush.MAX_KEPT + 1 do f.push:glance(pane, cx(f, "chat")) end
    f.push:section("worker", worker(2))
    f.push:section("worker", worker(1))
    f.clock += 100
    f.push:glance(1, cx(f, "one"))
    eq(sentTo(f, "one"), 2)
end)

test("a pane whose title came before its folder change is in one pool only: a change reaches it once", function()
    local f = fake()
    f.push:section("worker", worker(1))
    f.push:glance(1, cx(f, "p"))
    f.push:keep(1, cx(f, "p"))
    local before = sentTo(f, "p")
    f.push:section("worker", worker(2))
    eq(sentTo(f, "p"), before + 1)
end)

test("a title of a pane kept by its folder change refreshes its context and keeps the pane's place", function()
    local f = fake()
    f.push:section("worker", worker(1))
    for pane = 1, statepush.MAX_KEPT do f.push:keep(pane, cx(f, "p" .. pane)) end
    f.push:glance(1, cx(f, "p1 again"))
    -- Pane 1 was kept first and its title did not move it back, so the next folder change pushes it out.
    f.push:keep(statepush.MAX_KEPT + 1, cx(f, "p17"))
    f.push:section("worker", worker(2))
    eq(sentTo(f, "p1 again"), 0)
    eq(sentTo(f, "p2"), 2)
end)

test("a pane that left and comes back by its title is sent the state at once", function()
    local f = fake()
    f.push:section("worker", worker(1))
    f.push:glance(1, cx(f, "chat"))
    f.push:drop(1)
    f.clock += 100
    f.push:glance(1, cx(f, "chat"))
    eq(sentTo(f, "chat"), 2)
end)

harness.finish()
