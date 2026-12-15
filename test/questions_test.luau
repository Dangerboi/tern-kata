--!strict

-- Tests of the host half's question chain, on plain data, outside Tern: `luau test/questions_test.luau`.

local questions = require("../questions")
local harness = require("./harness")

local test = harness.test

local function q(name: string, extra: { when: ((any) -> boolean)?, timeout_ms: number? }?): questions.Question
    return {
        name = name,
        args = {name},
        timeout_ms = if extra then extra.timeout_ms else nil,
        when = if extra then extra.when else nil,
        on_answer = function(): number? return nil end,
    }
end

local function names(list: { questions.Question }): string
    local out = {}
    for _, item in list do table.insert(out, item.name) end
    return table.concat(out, ",")
end

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

test("due: the worker question first, then the extras in order", function()
    local list = questions.due(q("worker"), {q("drive"), q("snapshot")}, {})
    eq(names(list), "worker,drive,snapshot")
end)

test("due: an extra whose when fails is left out", function()
    local list = questions.due(q("worker"), {
        q("drive", {when = function(ctx: any): boolean return ctx.running end}),
        q("snapshot"),
    }, {running = false})
    eq(names(list), "worker,snapshot")
    eq(names(questions.due(q("worker"), {q("drive", {when = function(ctx: any): boolean return ctx.running end})}, {running = true})), "worker,drive")
end)

test("chain: questions run in order, one out at a time", function()
    local chain = questions.newChain(10000)
    local list = questions.due(q("worker"), {q("drive"), q("snapshot")}, {})
    local first = questions.begin(chain, list)
    eq(first and first.name, "worker")
    eq(chain.out, true)
    eq(questions.arrived(chain), true)
    local step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "drive")
    eq(chain.out, true)
    questions.arrived(chain)
    step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "snapshot")
    questions.arrived(chain)
    step = questions.advance(chain, nil)
    eq(step.next, nil)
    eq(chain.out, false)
    eq(step.delay_ms, 10000)
end)

test("chain: a look asked for while a question is out starts nothing and comes at once after the last answer", function()
    local chain = questions.newChain(10000)
    questions.begin(chain, {q("worker"), q("drive")})
    eq(questions.begin(chain, {q("worker")}), nil)
    eq(chain.again, true)
    eq(chain.out, true)
    questions.arrived(chain)
    local step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "drive")
    questions.arrived(chain)
    step = questions.advance(chain, nil)
    eq(step.next, nil)
    eq(step.delay_ms, 1)
    eq(chain.again, false)
end)

test("chain: a stale answer drops the rest of the look and the next look comes at once", function()
    local chain = questions.newChain(10000)
    questions.begin(chain, {q("worker"), q("drive")})
    questions.drop(chain)
    eq(questions.arrived(chain), false)
    eq(chain.out, false)
    eq(#chain.queue, 0)
    -- A look asked for meanwhile is covered by the at-once look; the next begin starts fresh.
    local again = questions.begin(chain, {q("worker")})
    eq(again and again.name, "worker")
end)

test("chain: drop with nothing out changes nothing", function()
    local chain = questions.newChain(10000)
    questions.drop(chain)
    eq(chain.stale, false)
end)

test("chain: the next look's delay is the shortest one an answer asked for", function()
    local chain = questions.newChain(10000)
    questions.begin(chain, {q("worker"), q("drive"), q("snapshot")})
    questions.arrived(chain)
    questions.advance(chain, 2000)
    questions.arrived(chain)
    questions.advance(chain, 5000)
    questions.arrived(chain)
    local step = questions.advance(chain, nil)
    eq(step.delay_ms, 2000)
    questions.begin(chain, {q("worker")})
    questions.arrived(chain)
    eq(questions.advance(chain, nil).delay_ms, 10000)
end)

test("chain: a follow-up goes ahead of the rest of the look", function()
    local chain = questions.newChain(10000)
    questions.begin(chain, {q("worker"), q("drive")})
    questions.arrived(chain)
    questions.insert_next(chain, q("status"))
    local step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "status")
    questions.arrived(chain)
    step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "drive")
end)

test("chain: a question keeps its own timeout, nil meaning no limit", function()
    local chain = questions.newChain(10000)
    local first = questions.begin(chain, {q("worker", {timeout_ms = 10000}), q("drive")})
    eq(first and first.timeout_ms, 10000)
    questions.arrived(chain)
    local step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "drive")
    eq(step.next and step.next.timeout_ms, nil)
end)

test("log: a failure logs once until its message changes", function()
    local log = questions.newLog()
    eq(questions.failed(log, "status", "timed out"), true)
    eq(questions.failed(log, "status", "timed out"), false)
    eq(questions.failed(log, "status", "status 2: boom"), true)
    eq(questions.failed(log, "status", "status 2: boom"), false)
end)

test("log: a success makes the next failure log again, and questions are separate", function()
    local log = questions.newLog()
    eq(questions.failed(log, "status", "timed out"), true)
    eq(questions.failed(log, "drive", "timed out"), true)
    questions.succeeded(log, "status")
    eq(questions.failed(log, "status", "timed out"), true)
    eq(questions.failed(log, "drive", "timed out"), false)
end)

harness.finish()
