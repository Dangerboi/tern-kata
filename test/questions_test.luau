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

local function side(name: string): questions.Question
    local item = q(name)
    item.side = true
    return item
end

test("chain: a side question is not in the chain's order and has a slot of its own", function()
    local chain = questions.newChain(10000)
    local list = questions.due(q("worker"), {q("snapshot"), side("drive")}, {})
    local first = questions.begin(chain, list)
    eq(first and first.name, "worker")
    local drive = questions.begin_side(chain, list)
    eq(drive and drive.name, "drive")
    eq(chain.side_out, true)
    -- the chain moves on while the drive is out, and never asks it
    questions.arrived(chain)
    local step = questions.advance(chain, nil)
    eq(step.next and step.next.name, "snapshot")
    questions.arrived(chain)
    step = questions.advance(chain, nil)
    eq(step.next, nil)
    eq(step.delay_ms, 10000)
end)

test("chain: a second look starts no second side question while one is out, and one once it answered", function()
    local chain = questions.newChain(10000)
    local list = questions.due(q("worker"), {side("drive")}, {})
    questions.begin(chain, list)
    eq(questions.begin_side(chain, list) ~= nil, true)
    questions.arrived(chain)
    questions.advance(chain, nil)
    local again = questions.begin(chain, list)
    eq(again and again.name, "worker")
    eq(questions.begin_side(chain, list), nil)
    questions.side_done(chain)
    eq(questions.begin_side(chain, list) ~= nil, true)
end)

test("chain: a change under the chain's question does not drop the side question's answer", function()
    local chain = questions.newChain(10000)
    local list = questions.due(q("worker"), {side("drive")}, {})
    questions.begin(chain, list)
    questions.begin_side(chain, list)
    questions.drop(chain)
    eq(chain.stale, true)
    eq(chain.side_out, true)
    questions.side_done(chain)
    eq(chain.stale, true)
end)

test("a worker's first look never waits for a drive that is out", function()
    local chain = questions.newChain(10000)
    local list = questions.due(q("worker"), {side("drive")}, {})
    questions.begin(chain, list)
    questions.begin_side(chain, list)
    questions.arrived(chain)
    questions.advance(chain, nil)
    local first = questions.begin(chain, list)
    eq(first and first.name, "worker")
end)

test("command_args: args, else args_now, and the error text of an args_now that raises", function()
    local plain = q("a")
    local args, err = questions.command_args(plain)
    eq(args and args[1], "a")
    eq(err, nil)
    local now = q("b")
    now.args_now = function(): { string } return {"x", "y"} end
    args = questions.command_args(now)
    eq(args and #args, 2)
    local broken = q("c")
    broken.args_now = function(): { string } error("no clock") end
    args, err = questions.command_args(broken)
    eq(args, nil)
    eq(err ~= nil and err:find("no clock", 1, true) ~= nil, true)
end)

test("report_failure: an on_fail that raises is reported, not thrown", function()
    local item = q("a")
    eq(questions.report_failure(item, "why"), nil)
    local seen = ""
    item.on_fail = function(why: string) seen = why end
    eq(questions.report_failure(item, "no binary"), nil)
    eq(seen, "no binary")
    item.on_fail = function(_why: string) error("log broke") end
    local err = questions.report_failure(item, "no binary")
    eq(err ~= nil and err:find("log broke", 1, true) ~= nil, true)
end)

test("answering: an answer ends the start failure logged for the question, so its next one is logged again", function()
    local log = questions.newLog()
    eq(questions.failed(log, "supervised", "no such file"), true)
    eq(questions.failed(log, "supervised", "no such file"), false)
    local seen = 0
    local on_answer = questions.answering(log, "supervised", function(_result: any): number?
        seen += 1
        return 7
    end)
    eq(on_answer({status = 0}), 7)
    eq(seen, 1)
    eq(questions.failed(log, "supervised", "no such file"), true)
end)

test("a failed process is named by its status and last stderr line, blank lines skipped", function()
    eq(questions.failure(2, "first\nsecond\n  \n\t\n"), "status 2: second")
    eq(questions.printed(1, "first\r\nsecond\r\n   "), "second")
    eq(questions.last_line(" \n\n"), "")
end)

test("a failed process that printed nothing is said to have printed no reason", function()
    for _, stderr in {"", "\n\r\n", "  \n\t\n"} do
        eq(questions.failure(1, stderr), "status 1, and it printed no reason")
        eq(questions.printed(1, stderr), "it printed no reason")
    end
end)

test("status -1 is named as a signal's, with or without a stderr line", function()
    local killed = "Tern's status for a process a signal ended"
    eq(questions.failure(-1, ""), "status -1 (" .. killed .. "), and it printed no reason")
    eq(questions.failure(-1, "warning: slow\n"), "status -1 (" .. killed .. "): warning: slow")
    eq(questions.printed(-1, ""), killed .. "; it printed no reason")
    eq(questions.printed(-1, "warning: slow\n"), killed .. "; warning: slow")
end)

harness.finish()
