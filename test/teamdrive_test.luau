--!strict

-- Tests of the host half's team drive question, outside Tern: `luau test/teamdrive_test.luau`.

local questions = require("../questions")
local teamdrive = require("../teamdrive")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function result(status: number, stderr: string?, timed_out: boolean?): any
    return {status = status, stdout = "", stderr = stderr or "", timed_out = timed_out or false}
end

local function setup(): (questions.Question, { string }, { string })
    local warned: { string } = {}
    local debugged: { string } = {}
    local q = teamdrive.question(questions.newLog(), function(line: string) table.insert(warned, line) end,
        function(line: string) table.insert(debugged, line) end, 1765800000.4)
    return q, warned, debugged
end

test("the question runs `team drive` with no time limit", function()
    local q = setup()
    eq(table.concat(q.args, " "), "team drive")
    eq(q.timeout_ms, nil)
    eq(q.when, nil)
end)

test("the drive has the side slot, never dropped with the worker's answer, and learns when the host half loaded", function()
    local q = setup()
    eq(q.side, true)
    eq(q.on_dropped, nil)
    assert(q.env ~= nil)
    eq(q.env[teamdrive.LOADED_ENV], "1765800000")
end)

test("a drive that succeeds warns of nothing and asks for no sooner look", function()
    local q, warned = setup()
    eq(q.on_answer(result(0)), nil)
    eq(#warned, 0)
end)

test("every drive that succeeds writes a debug line, a failing one does not", function()
    local q, _, debugged = setup()
    q.on_answer(result(0))
    q.on_answer(result(0))
    q.on_answer(result(1, "boom"))
    eq(#debugged, 2)
end)

test("a drive that fails with no line to quote says that it printed no reason", function()
    for _, stderr in {"", "\n\r\n", "  \n\t\n"} do
        eq(teamdrive.failure(result(1, stderr)), "status 1, and it printed no reason")
    end
    eq(teamdrive.failure(result(-1)), "status -1 (Tern's status for a process a signal ended), and it printed no reason")
    eq(teamdrive.failure(result(1, "Cannot drive the teams: busy.\n   \n")), "status 1: Cannot drive the teams: busy.")
end)

test("a failing drive logs its last stderr line once until the line changes", function()
    local q, warned = setup()
    q.on_answer(result(1, "Cannot start an agent on demo#a: no checkout\nCannot drive the teams: tern: not found"))
    q.on_answer(result(1, "Cannot start an agent on demo#a: no checkout\nCannot drive the teams: tern: not found"))
    eq(#warned, 1)
    assert(warned[1]:find("tern: not found", 1, true), warned[1])
    q.on_answer(result(1, "another"))
    eq(#warned, 2)
end)

test("a succeeding drive's note is logged once until it changes, and what it started is not", function()
    local q, warned = setup()
    local started = "Started an agent on demo#a for its team.\n"
    q.on_answer({status = 0, stdout = started, stderr = "", timed_out = false})
    eq(#warned, 0)
    local noted = {status = 0, stdout = started .. "Note: The agent on demo#a started, but cannot keep it awake: no.\n", stderr = "", timed_out = false}
    q.on_answer(noted)
    q.on_answer(noted)
    eq(#warned, 1)
    eq(warned[1], "tern-kata: The agent on demo#a started, but cannot keep it awake: no.")
    q.on_answer(result(0))
    q.on_answer(noted)
    eq(#warned, 2)
end)

test("a failing drive's note is logged beside its failure", function()
    local q, warned = setup()
    q.on_answer({status = 1, stdout = "Note: The agent on demo#a is not awake.\n", stderr = "boom", timed_out = false})
    eq(#warned, 2)
    eq(warned[1], "tern-kata: The agent on demo#a is not awake.")
    assert(warned[2]:find("boom", 1, true), warned[2])
end)

test("a success makes the next failure log again", function()
    local q, warned = setup()
    q.on_answer(result(1, "boom"))
    q.on_answer(result(0))
    q.on_answer(result(1, "boom"))
    eq(#warned, 2)
end)

test("a timeout, a signal and a binary that cannot run are failures too", function()
    local q, warned = setup()
    q.on_answer(result(-1, "", true))
    assert(warned[1]:find("timed out", 1, true), warned[1])
    q.on_answer(result(-1, "killed"))
    eq(#warned, 2)
end)

test("an older binary reads `drive` as a ref: the log says to update", function()
    local q, warned = setup()
    q.on_answer(result(1, "no team on drive; `tern-kata agents` lists the running agents"))
    assert(warned[1]:find("tern-kata update", 1, true), warned[1])
end)

test("a process that cannot start is logged once", function()
    local q, warned = setup()
    assert(q.on_fail ~= nil)
    q.on_fail("no such file")
    q.on_fail("no such file")
    eq(#warned, 1)
end)

harness.finish()
