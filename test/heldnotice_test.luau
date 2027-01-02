--!strict

-- Tests of the held-run notice, on plain data, outside Tern: `luau test/heldnotice_test.luau`.

local snapshot = require("../snapshot")
local heldnotice = require("../heldnotice")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function held(uid: string, fields: { [string]: any }?): snapshot.Held
    local run: snapshot.Held = {
        uid = uid, job = "review", ref = "kata#" .. uid, title = "Review " .. uid, reason = "agent_quota: out of tokens",
        resumable = true, abandonable = false, heldAt = 0,
    }
    if fields then for key, value in fields do (run :: any)[key] = value end end
    return run
end

local function worker(runs: { snapshot.Held }, more: number?): snapshot.Worker
    return { executor = "box", pid = 1, running = 0, capacity = 3, inUse = 0, held = runs, heldMore = more or 0 }
end

test("runs held at a host's first push are not announced; a run held later is, once", function()
    local seen: heldnotice.Seen = {}
    eq((heldnotice.notice(seen, "A", worker({ held("a1") }))), nil)
    local notice = heldnotice.notice(seen, "A", worker({ held("a1"), held("a2") }))
    assert(notice ~= nil, "a newly held run makes a notice")
    eq(notice.title, "kata#a2 is held")
    assert(notice.body:find("Review a2", 1, true) == 1, "the body starts with the run's title: " .. notice.body)
    assert(notice.body:find("Quota reached", 1, true) ~= nil, "the body gives the hold in words: " .. notice.body)
    eq((heldnotice.notice(seen, "A", worker({ held("a1"), held("a2") }))), nil)
end)

test("a run that leaves the list and comes back with the same hold is not announced again", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "A", worker({}))
    assert((heldnotice.notice(seen, "A", worker({ held("a1") }))) ~= nil)
    heldnotice.notice(seen, "A", worker({}, 1))
    eq((heldnotice.notice(seen, "A", worker({ held("a1") }))), nil)
end)

test("a run resumed and held again, a later hold time, is announced again", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "A", worker({}))
    assert((heldnotice.notice(seen, "A", worker({ held("a1", { heldAt = 100 }) }))) ~= nil)
    heldnotice.notice(seen, "A", worker({}))
    assert((heldnotice.notice(seen, "A", worker({ held("a1", { heldAt = 900 }) }))) ~= nil)
end)

test("a push with no host id, keyed by its pane, announces nothing", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "?3", worker({}))
    eq((heldnotice.notice(seen, "?3", worker({ held("a1") }))), nil)
end)

test("several runs newly held in one push make one notice naming them", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "A", worker({}))
    local notice = heldnotice.notice(seen, "A", worker({ held("a1"), held("a2", { ref = "", job = "digest" }) }))
    assert(notice ~= nil)
    eq(notice.title, "2 runs are held")
    eq(notice.body, "kata#a1, digest")
end)

test("hosts are kept apart: one host's runs never count as another's", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "A", worker({ held("x") }))
    eq((heldnotice.notice(seen, "B", worker({ held("x") }))), nil)
    assert((heldnotice.notice(seen, "A", worker({ held("x"), held("y") }))) ~= nil)
end)

test("none is said only when the host holds no run, the ones the push left out included", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "A", worker({ held("a1") }))
    local _, none = heldnotice.notice(seen, "A", worker({}, 2))
    eq(none, false)
    _, none = heldnotice.notice(seen, "A", worker({}))
    eq(none, true)
end)

test("a push with no worker section changes nothing, and does not count as the host's first", function()
    local seen: heldnotice.Seen = {}
    local notice, none = heldnotice.notice(seen, "A", nil)
    eq(notice, nil)
    eq(none, false)
    eq((heldnotice.notice(seen, "A", worker({ held("a1") }))), nil)
    assert((heldnotice.notice(seen, "A", worker({ held("a1"), held("a2") }))) ~= nil)
end)

test("a notice whose posting was stopped is posted at the next push", function()
    local seen: heldnotice.Seen = {}
    heldnotice.notice(seen, "A", worker({}))
    assert(not pcall(heldnotice.notice, seen, "A", worker({ held("a1") }), function() error("stopped") end))
    local posted = 0
    for _ = 1, 2 do heldnotice.notice(seen, "A", worker({ held("a1") }), function() posted += 1 end) end
    eq(posted, 1)
end)

harness.finish()
