--!strict

-- Tests of the worker widget and card model, on plain data, outside Tern: `luau test/workercard_test.luau`.

local snapshot = require("../snapshot")
local workercard = require("../workercard")
local harness = require("./harness")

local test = harness.test

local NOW = 1_800_000_000

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function held(fields: { [string]: any }?): snapshot.Held
    local run: snapshot.Held = {
        uid = "01RUN", job = "review", ref = "kata-a#a1b2", title = "Review open pull requests", reason = "agent_quota: out of tokens",
        resumable = true, abandonable = false, heldAt = NOW - 7300,
    }
    if fields then for key, value in fields do (run :: any)[key] = value end end
    return run
end

local function worker(runs: { snapshot.Held }, fields: { [string]: any }?): snapshot.Worker
    local w: snapshot.Worker = { executor = "build-box", pid = 1, running = 0, capacity = 3, inUse = 0, held = runs, heldMore = 0 }
    if fields then for key, value in fields do (w :: any)[key] = value end end
    return w
end

test("no worker, no widget", function()
    eq(workercard.of(nil, NOW), nil)
end)

test("0 held runs: idle, or the running count, in the muted tone, with the slots on the ring", function()
    local idle = workercard.of(worker({}), NOW)
    assert(idle ~= nil)
    eq(idle.text, "idle"); eq(idle.tone, "muted"); eq(idle.value, 0); eq(#idle.rows, 0); eq(idle.more, 0)
    local busy = workercard.of(worker({}, { running = 2, inUse = 2 }), NOW)
    assert(busy ~= nil)
    eq(busy.text, "2 running"); eq(busy.tone, "muted")
    assert(math.abs(busy.value - 2 / 3) < 1e-9, busy.value)
end)

test("the ring is empty when the worker has no slots", function()
    local w = workercard.of(worker({}, { capacity = 0 }), NOW)
    assert(w ~= nil)
    eq(w.value, 0)
end)

test("the footer names the executor and the activity", function()
    local w = workercard.of(worker({}, { running = 1, inUse = 2, capacity = 3 }), NOW)
    assert(w ~= nil)
    eq(w.footer.name, "build-box"); eq(w.footer.activity, "1 running · 2 of 3 slots")
    local idle = workercard.of(worker({}, { executor = "", capacity = 0 }), NOW)
    assert(idle ~= nil)
    eq(idle.footer.name, "Worker"); eq(idle.footer.activity, "idle")
end)

test("1 held run: the widget reads held in the warning tone; the row has the ref chip, the title, the byline and the reason in words", function()
    local w = workercard.of(worker({ held() }, { running = 1 }), NOW)
    assert(w ~= nil)
    eq(w.text, "1 held"); eq(w.tone, "warning")
    eq(#w.rows, 1)
    local row = w.rows[1]
    eq(row.uid, "01RUN"); eq(row.chip, "kata-a#a1b2"); eq(row.title, "Review open pull requests")
    eq(row.byline, "review · 2h"); eq(row.reason, "Quota reached: out of tokens")
end)

test("the reason is whole: nothing cuts it", function()
    local reason = "agent_quota: " .. string.rep("the agent ran out of quota for this billing period; ", 8)
    local w = workercard.of(worker({ held({ reason = reason }) }), NOW)
    assert(w ~= nil)
    eq(w.rows[1].reason, "Quota reached: " .. reason:sub(#"agent_quota: " + 1))
end)

test("a run with no title shows its ref as the title and no chip; with no ref, 'no Issue'", function()
    local w = workercard.of(worker({ held({ title = "" }), held({ title = "", ref = "" }) }), NOW)
    assert(w ~= nil)
    eq(w.rows[1].chip, nil); eq(w.rows[1].title, "kata-a#a1b2")
    eq(w.rows[2].chip, nil); eq(w.rows[2].title, "no Issue")
end)

test("the byline is the job and its age; 'Held' for a run with no job, no age for a run with no held time", function()
    local unheld = held()
    unheld.heldAt = nil
    local w = workercard.of(worker({ held({ job = "" }), unheld }), NOW)
    assert(w ~= nil)
    eq(w.rows[1].byline, "Held · 2h"); eq(w.rows[2].byline, "review")
end)

test("the age follows the clock the model is built with", function()
    local run = held({ heldAt = NOW - 30 })
    local first = workercard.of(worker({ run }), NOW)
    local later = workercard.of(worker({ run }), NOW + 12 * 60)
    assert(first ~= nil and later ~= nil)
    eq(first.rows[1].byline, "review · <1m"); eq(later.rows[1].byline, "review · 12m")
end)

test("a run takes Resume when the worker would resume it, Abandon when it would only abandon it, and neither otherwise", function()
    local w = workercard.of(worker({
        held({ uid = "a", resumable = true, abandonable = true }),
        held({ uid = "b", resumable = false, abandonable = true }),
        held({ uid = "c", resumable = false, abandonable = false }),
    }), NOW)
    assert(w ~= nil)
    eq(w.rows[1].action, "resume"); eq(w.rows[2].action, "abandon"); eq(w.rows[3].action, nil)
end)

test("many held runs: every row in the worker's order, the count in the widget, and the runs the push left out counted in 'more'", function()
    local runs: { snapshot.Held } = {}
    for n = 1, 12 do table.insert(runs, held({ uid = "u" .. n, ref = "kata-a#r" .. n })) end
    local w = workercard.of(worker(runs, { heldMore = 5 }), NOW)
    assert(w ~= nil)
    eq(w.text, "17 held"); eq(#w.rows, 12); eq(w.more, 5)
    eq(w.rows[1].uid, "u1"); eq(w.rows[12].uid, "u12")
end)

test("the minute timer is wanted only while runs are held", function()
    eq(workercard.tick(nil), nil)
    eq(workercard.tick(worker({})), nil)
    eq(workercard.tick(worker({ held() })), 60000)
end)

local function limited(windows: { any }, fields: { [string]: any }?): snapshot.Spend
    local spend: snapshot.Spend = { uid = "01J1", job = "sweep", project = "kata-a", shared = false, windows = windows }
    if fields then for key, value in fields do (spend :: any)[key] = value end end
    return spend
end

local function window(per: string, spent: number, limit: number, unreported: number?): any
    return { per = per, limit = limit, spent = spent, unreported = unreported or 0 }
end

local function meters(windows: { any }): { workercard.Meter }
    local w = workercard.of(worker({}, { spend = { limited(windows) } }), NOW)
    assert(w ~= nil)
    return w.spend[1].meters
end

test("no job with a spend limit: no spend rows; spend leaves the widget's text, tone and ring as they are", function()
    local plain = workercard.of(worker({ held() }, { inUse = 1 }), NOW)
    local spent = workercard.of(worker({ held() }, { inUse = 1, spend = { limited({ window("day", 3, 2.5) }) }, spendMore = 2 }), NOW)
    assert(plain ~= nil and spent ~= nil)
    eq(#plain.spend, 0); eq(plain.spendMore, 0)
    eq(spent.text, plain.text); eq(spent.tone, plain.tone); eq(spent.value, plain.value); eq(spent.spendMore, 2)
    local idle = workercard.of(worker({}, { spend = { limited({ window("day", 3, 2.5) }) } }), NOW)
    assert(idle ~= nil)
    eq(idle.text, "idle"); eq(idle.tone, "muted")
end)

test("a daily limit is one meter under the job's name; a weekly one adds a second", function()
    local w = workercard.of(worker({}, { spend = { limited({ window("day", 1.2, 2.5) }) } }), NOW)
    assert(w ~= nil)
    eq(w.spend[1].name, "sweep"); eq(#w.spend[1].meters, 1)
    local day = w.spend[1].meters[1]
    eq(day.text, "$1.20 of $2.50 today"); eq(day.fill, 10); eq(day.now, 1.2); eq(day.max, 2.5); eq(day.reached, false)
    eq(day.label, "sweep spend today")
    local both = meters({ window("day", 1.2, 2.5), window("week", 3, 10) })
    eq(#both, 2); eq(both[2].text, "$3.00 of $10.00 this week"); eq(both[2].fill, 6)
end)

test("at or over the limit the meter is full and says so; short of it the meter is never full", function()
    for _, spent in { 2.5, 4 } do
        local m = meters({ window("day", spent, 2.5) })[1]
        eq(m.reached, true); eq(m.fill, workercard.FILL_STEPS); eq(m.now, 2.5)
        assert(m.text:find("limit reached", 1, true), m.text)
    end
    local near = meters({ window("day", 2.49, 2.5) })[1]
    eq(near.reached, false); eq(near.fill, workercard.FILL_STEPS - 1)
end)

test("runs that reported no cost make the line say the sum is partial, with their count", function()
    eq(meters({ window("day", 1, 2, 1) })[1].text, "$1.00 of $2.00 today · partial: 1 run reported no cost and count as $0")
    eq(meters({ window("week", 1, 2, 3) })[1].text, "$1.00 of $2.00 this week · partial: 3 runs reported no cost and count as $0")
end)

test("dollars are printed as the worker prints them", function()
    eq(meters({ window("day", 0.0042, 0.005) })[1].text, "$0.0042 of $0.0050 today")
    eq(meters({ window("day", 0, 0.01) })[1].text, "$0.00 of $0.01 today")
end)

test("the same job name in two Projects is listed with each Project's name", function()
    local w = workercard.of(worker({}, { spend = {
        limited({ window("day", 1, 2) }, { shared = true }),
        limited({ window("day", 1, 2) }, { uid = "01J2", project = "kata-b", shared = true }),
    } }), NOW)
    assert(w ~= nil)
    eq(w.spend[1].name, "sweep · kata-a"); eq(w.spend[2].name, "sweep · kata-b")
end)

harness.finish()
