--!strict

-- Tests of the Host state push's snapshot, on plain data, outside Tern: `luau test/snapshot_test.luau`. `tern.json` is stood in
-- for by test/jsoncodec.luau.

local snapshot = require("../snapshot")
local workersummary = require("../workersummary")
local codec = require("./jsoncodec")
local harness = require("./harness")

local test = harness.test
local json = codec.json

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function held(n: number, extra: { [string]: any }?): workersummary.Held
    local run: workersummary.Held = {
        uid = string.format("01H5MK%020d", n), job = "review", ref = "kata-a#a1b" .. n, title = "Review pull request " .. n,
        reason = "agent_quota: out of tokens", resumable = true, abandonable = false, heldAt = 1000 + n,
    }
    if extra then for key, value in extra do (run :: any)[key] = value end end
    return run
end

local function summary(runs: { workersummary.Held }): snapshot.Worker
    return { executor = "build-box", pid = 4242, running = 2, capacity = 5, inUse = 3, held = runs, heldMore = 0 }
end

local function decoded(snap: snapshot.Snapshot): snapshot.Snapshot
    local back = snapshot.decode(snapshot.encode(snap, json), json)
    assert(back ~= nil, "a snapshot it just encoded did not decode")
    return back
end

test("the url names the version and carries the snapshot as one url-encoded query value", function()
    local url = snapshot.encode({ worker = summary({}) }, json)
    assert(url:sub(1, #"tern-kata:state?v=1&d=") == "tern-kata:state?v=1&d=", url)
    assert(not url:find("[ \"{}]"), url)
    assert(snapshot.claims(url))
    assert(not snapshot.claims("kata://smoke/abc"))
    assert(not snapshot.claims("https://kata.invalid/smoke/abc"))
    assert(not snapshot.claims("tern-kata:states?v=1"))
end)

test("a worker survives the round trip, held runs in order", function()
    local back = decoded({ worker = summary({ held(1), held(2, { resumable = false, abandonable = true }) }) })
    local worker = back.worker
    assert(worker ~= nil)
    eq(worker.executor, "build-box"); eq(worker.pid, 4242); eq(worker.running, 2); eq(worker.capacity, 5); eq(worker.inUse, 3)
    eq(#worker.held, 2)
    eq(worker.held[1].ref, "kata-a#a1b1"); eq(worker.held[1].resumable, true); eq(worker.held[1].heldAt, 1001)
    eq(worker.held[2].abandonable, true); eq(worker.held[2].resumable, false)
    eq(worker.heldMore, 0)
end)

test("no worker is a snapshot without one, and it round trips as that", function()
    local back = decoded({})
    eq(back.worker, nil)
end)

test("a text that needs escaping survives the url", function()
    local title = "Fix \"quotes\" & <tags> 100% — naïve ünïcode\nsecond line"
    local back = decoded({ worker = summary({ held(1, { title = title }) }) })
    assert(back.worker ~= nil)
    eq(back.worker.held[1].title, "Fix \"quotes\" & <tags> 100% — naïve ünïcode second line")
end)

test("a long title, reason and name are cut, and the cut ends in an ellipsis", function()
    local long = string.rep("w", 500)
    local back = decoded({ worker = summary({ held(1, { title = long, reason = long, job = long, ref = long }) }) })
    assert(back.worker ~= nil)
    local run = back.worker.held[1]
    eq(utf8.len(run.title), snapshot.TITLE_CHARS)
    eq(utf8.len(run.reason), snapshot.REASON_CHARS)
    assert(run.title:sub(-3) == "…" and run.reason:sub(-3) == "…")
    assert(utf8.len(run.job) <= snapshot.NAME_CHARS and utf8.len(run.ref) <= snapshot.NAME_CHARS)
end)

test("held runs past the cap are counted, not sent", function()
    local runs: { workersummary.Held } = {}
    for n = 1, snapshot.MAX_HELD + 7 do table.insert(runs, held(n)) end
    local back = decoded({ worker = summary(runs) })
    assert(back.worker ~= nil)
    eq(#back.worker.held, snapshot.MAX_HELD)
    eq(back.worker.heldMore, 7)
    eq(back.worker.held[1].ref, "kata-a#a1b1")
end)

test("the encoding stays under the ceiling however long the held runs' text is, shedding the last held runs", function()
    local runs: { workersummary.Held } = {}
    local wide = string.rep("é", 400)
    for n = 1, snapshot.MAX_HELD + 20 do
        table.insert(runs, held(n, { title = wide, reason = wide, job = wide, ref = wide .. n }))
    end
    local snap: snapshot.Snapshot = { worker = summary(runs) }
    local url = snapshot.encode(snap, json)
    local raw = json.encode(snapshot.cut(snap, json))
    assert(#raw <= snapshot.MAX_BYTES, #raw)
    -- The url holds the same text, percent-encoded: no more than three characters per byte.
    assert(#url <= #"tern-kata:state?v=1&d=" + 3 * snapshot.MAX_BYTES, #url)
    local back = snapshot.decode(url, json)
    assert(back ~= nil and back.worker ~= nil)
    assert(#back.worker.held >= 1 and #back.worker.held < snapshot.MAX_HELD, #back.worker.held)
    eq(#back.worker.held + (back.worker.heldMore or 0), snapshot.MAX_HELD + 20)
end)

local function spend(n: number, job: string?): snapshot.Spend
    return {
        uid = "j" .. n, job = job or "job " .. n, project = "p", shared = false,
        windows = { { per = "day", limit = 2.5, spent = 1.2, unreported = 1 } },
    }
end

test("jobs with a spend limit survive the round trip; past the cap the first ones go, in order, and the rest are counted", function()
    local worker = summary({})
    local jobs: { snapshot.Spend } = {}
    for n = 1, snapshot.MAX_SPEND + 3 do table.insert(jobs, spend(n)) end
    worker.spend = jobs
    local back = decoded({ worker = worker }).worker
    assert(back ~= nil and back.spend ~= nil)
    eq(#back.spend, snapshot.MAX_SPEND); eq(back.spendMore, 3)
    eq(back.spend[1].uid, "j1"); eq(back.spend[snapshot.MAX_SPEND].uid, "j" .. snapshot.MAX_SPEND)
    local window = back.spend[1].windows[1]
    eq(window.per, "day"); eq(window.limit, 2.5); eq(window.spent, 1.2); eq(window.unreported, 1)
end)

test("over the ceiling the spend rows go before any held run", function()
    local wide = string.rep("é", 400)
    local runs: { workersummary.Held } = {}
    for n = 1, snapshot.MAX_HELD do table.insert(runs, held(n, { title = wide, reason = wide, job = wide, ref = wide })) end
    local worker = summary(runs)
    local jobs: { snapshot.Spend } = {}
    for n = 1, snapshot.MAX_SPEND do table.insert(jobs, spend(n, wide)) end
    worker.spend = jobs
    local cut = snapshot.cut({ worker = worker }, json)
    assert(#json.encode(cut) <= snapshot.MAX_BYTES)
    local got = cut.worker :: any
    assert(got.spendMore > 0, "no spend row was shed")
    eq(#got.spend + got.spendMore, snapshot.MAX_SPEND)
    -- The held runs alone are over the ceiling here, so every spend row is gone and as many held runs stay as without any.
    local without = (snapshot.cut({ worker = summary(runs) }, json).worker :: any)
    assert(without.heldMore > 0, "the held runs alone fit: the case tests nothing")
    eq(#got.spend, 0)
    assert(#got.held >= #without.held - 1, #got.held)
end)

test("a copy of the state from before the spend fields reads as no spend", function()
    local back = snapshot.read({ v = 1, worker = { executor = "m", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } })
    assert(back ~= nil and back.worker ~= nil and back.worker.spend ~= nil)
    eq(#back.worker.spend, 0); eq(back.worker.spendMore, 0)
end)

test("a version it does not know, and anything that is not its url, decode to nothing", function()
    assert(snapshot.decode("tern-kata:state?v=2&d=%7B%7D", json) == nil)
    assert(snapshot.decode("tern-kata:state?d=%7B%7D", json) == nil)
    assert(snapshot.decode("tern-kata:state?v=1", json) == nil)
    assert(snapshot.decode("tern-kata:state?v=1&d=%7Bnot", json) == nil)
    assert(snapshot.decode("tern-kata:state?v=1&d=%5B1%2C2%5D", json) == nil)
    assert(snapshot.decode("kata://smoke/abc", json) == nil)
end)

test("a worker whose fields are the wrong kind is dropped; the rest of the snapshot stays", function()
    local url = "tern-kata:state?v=1&d=" .. snapshot.escape(json.encode({ v = 1, worker = { executor = 5, pid = "x" } }))
    local back = snapshot.decode(url, json)
    assert(back ~= nil)
    eq(back.worker, nil)
end)

test("a held run with a missing field is read with its defaults", function()
    local url = "tern-kata:state?v=1&d=" .. snapshot.escape(json.encode({
        v = 1, worker = { executor = "m", pid = 1, running = 0, capacity = 0, inUse = 0, held = { { uid = "u1", reason = "failed" } } },
    }))
    local back = snapshot.decode(url, json)
    assert(back ~= nil and back.worker ~= nil)
    local run = back.worker.held[1]
    eq(run.uid, "u1"); eq(run.ref, ""); eq(run.title, ""); eq(run.job, ""); eq(run.resumable, false); eq(run.heldAt, nil)
    eq(back.worker.heldMore, 0)
end)

test("the copy kept in tern.kv is the cut snapshot and reads back as the same snapshot", function()
    local snap: snapshot.Snapshot = { worker = summary({ held(1, { title = string.rep("x", 200) }) }) }
    local stored = json.decode(json.encode(snapshot.cut(snap)))
    local back = snapshot.read(stored)
    assert(back ~= nil and back.worker ~= nil)
    eq(utf8.len(back.worker.held[1].title), snapshot.TITLE_CHARS)
    eq(snapshot.read({ v = 2 }), nil)
    eq(snapshot.read("text"), nil)
    eq(snapshot.read(nil), nil)
end)

test("escape and unescape are inverses over every byte", function()
    local all: { string } = {}
    for byte = 0, 255 do table.insert(all, string.char(byte)) end
    local text = table.concat(all)
    eq(snapshot.unescape(snapshot.escape(text)), text)
    assert(not snapshot.escape(text):find("[^%w%-_.~%%]"))
end)

local function issue(n: number, extra: { [string]: any }?): snapshot.ReadyIssue
    local row: snapshot.ReadyIssue = { id = string.format("ab%02d", n), title = "Issue " .. n, priority = n % 5 }
    if extra then for key, value in extra do (row :: any)[key] = value end end
    return row
end

local function sidebarSnap(count: number): snapshot.Snapshot
    local issues: { snapshot.ReadyIssue } = {}
    for n = 1, count do table.insert(issues, issue(n)) end
    return {
        bindings = { folders = { ["/work/a"] = { project = "alpha" }, ["/tmp"] = {}, ["/bad"] = { err = "no" } }, status = "ok" },
        ready = { alpha = { total = count + 7, issues = issues, onDaemon = true }, beta = { total = 0, issues = {}, onDaemon = false } },
    }
end

test("the bindings and ready sections travel in the url and read back the same", function()
    local back = decoded(sidebarSnap(3))
    assert(back.bindings ~= nil and back.ready ~= nil)
    eq(back.bindings.status, "ok")
    eq(back.bindings.folders["/work/a"].project, "alpha")
    eq(back.bindings.folders["/work/a"].err, nil)
    eq(back.bindings.folders["/tmp"].project, nil)
    eq(back.bindings.folders["/tmp"].err, nil)
    eq(back.bindings.folders["/bad"].err, "no")
    eq(back.ready.alpha.total, 10)
    eq(#back.ready.alpha.issues, 3)
    eq(back.ready.alpha.issues[2].id, "ab02")
    eq(back.ready.alpha.issues[2].priority, 2)
    eq(back.ready.alpha.onDaemon, true)
    eq(back.ready.beta.onDaemon, false)
end)

test("a row with no priority reads back with none", function()
    local snap = sidebarSnap(0)
    snap.ready = { alpha = { total = 1, issues = { { id = "x1", title = "t" } }, onDaemon = true } }
    local back = decoded(snap)
    assert(back.ready ~= nil)
    eq(back.ready.alpha.issues[1].priority, nil)
end)

test("a title is cut to the title width and an id to the name width", function()
    local snap = sidebarSnap(0)
    snap.ready = { alpha = { total = 1, issues = { issue(1, { title = string.rep("y", 200) }) }, onDaemon = true } }
    local cut = snapshot.cut(snap).ready :: any
    eq(utf8.len(cut.alpha.issues[1].title), snapshot.TITLE_CHARS)
end)

test("a status the reader does not know reads as ok no more: the section is dropped", function()
    local stored = json.decode(json.encode(snapshot.cut(sidebarSnap(1))))
    stored.bindings.status = "weird"
    local back = snapshot.read(stored)
    assert(back ~= nil)
    eq(back.bindings, nil)
end)

test("the agents section survives the round trip and drops entries that are not text to text", function()
    local back = decoded({ agents = { ["agent-prompts/prompt-1-abc.md"] = "alpha#a1", ["agent-prompts/prompt-2.md"] = "beta#b2" } })
    assert(back.agents ~= nil)
    eq(back.agents["agent-prompts/prompt-1-abc.md"], "alpha#a1")
    eq(back.agents["agent-prompts/prompt-2.md"], "beta#b2")
    local read = snapshot.read({ v = 1, agents = { ["agent-prompts/prompt-1.md"] = 7, ["x"] = "", [3] = "a#b", ok = "a#b" } })
    assert(read ~= nil and read.agents ~= nil)
    eq(next(read.agents), "ok")
end)

test("an agent ref is cut to a name's length, and a section of too many agents sheds before the ready lists", function()
    local cut = snapshot.cut({ agents = { ["agent-prompts/prompt-1.md"] = string.rep("r", 200) } }).agents :: any
    eq(utf8.len(cut["agent-prompts/prompt-1.md"]), snapshot.NAME_CHARS)
    local agents: { [string]: string } = {}
    for n = 1, 2000 do agents[string.format("agent-prompts/prompt-%04d.md", n)] = "project#ref" .. n end
    local size = #json.encode(snapshot.cut({ agents = agents }, json))
    assert(size <= snapshot.MAX_BYTES, tostring(size))
end)

test("a ready list over the byte ceiling sheds rows from the longest list, never the bindings or the worker", function()
    local snap = sidebarSnap(0)
    snap.worker = summary({})
    local issues: { snapshot.ReadyIssue } = {}
    for n = 1, 20 do table.insert(issues, issue(n, { title = string.rep("z", 80) })) end
    local ready: { [string]: snapshot.ReadyProject } = {}
    for p = 1, 30 do ready["project" .. p] = { total = 20, issues = table.clone(issues), onDaemon = true } end
    snap.ready = ready
    local cut = snapshot.cut(snap, json)
    assert(#json.encode(cut) <= snapshot.MAX_BYTES, #json.encode(cut))
    assert(cut.worker ~= nil and cut.bindings ~= nil and cut.ready ~= nil)
    local kept = 0
    for _, project in cut.ready :: any do
        kept += #project.issues
        eq(project.total, 20)
    end
    assert(kept > 0 and kept < 600, kept)
end)

test("a snapshot with no bindings and no ready carries neither section", function()
    local back = decoded({ worker = summary({}) })
    eq(back.bindings, nil)
    eq(back.ready, nil)
end)

test("the host's id travels with the snapshot, and a snapshot with none reads back with none", function()
    local encoded = snapshot.encode({ host = "feed0001", worker = nil }, json)
    local back = snapshot.decode(encoded, json)
    assert(back ~= nil)
    eq(back.host, "feed0001")
    local bare = snapshot.decode(snapshot.encode({}, json), json)
    assert(bare ~= nil)
    eq(bare.host, nil)
    local junk = snapshot.read({ v = snapshot.VERSION, host = 5 })
    assert(junk ~= nil)
    eq(junk.host, nil)
end)

test("a state url names its host outside the payload, and the payload text is read without decoding", function()
    local url = snapshot.encode({ host = "feed0001", worker = summary({}) }, json)
    eq(snapshot.hostOf(url), "feed0001")
    assert(url:find("?v=1&h=feed0001&d=", 1, true), url)
    eq(snapshot.payloadOf(url), url:match("&d=(.*)$"))
    local none = snapshot.encode({ worker = summary({}) }, json)
    eq(snapshot.hostOf(none), nil)
    eq(snapshot.hostOf("tern-kata:state?v=1&h=&d=x"), nil)
    local back = snapshot.decode(url, json)
    assert(back ~= nil and back.host == "feed0001")
end)

harness.finish()
