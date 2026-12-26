--!strict

-- Tests of the Kata sidebar's Waiting on you section, on plain data, outside Tern: `luau test/waitingmodel_test.luau`.

local promptfile = require("../promptfile")
local sidebarmount = require("../sidebarmount")
local waitingmodel = require("../waitingmodel")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function prompt(name: string): string
    return "omp @/state/agent-prompts/prompt-" .. name .. ".md"
end

local function agent(pane: number, name: string?, state: string?, message: string?): waitingmodel.Input
    return { pane = pane, command = if name ~= nil then prompt(name) else "omp", state = state or "waiting_input", message = message or "" }
end

local REFS = { ["agent-prompts/prompt-a.md"] = "demo#aa11", ["agent-prompts/prompt-b.md"] = "demo#bb22", ["agent-prompts/prompt-c.md"] = "other#cc33" }

local function panes(rows: { waitingmodel.Row }): string
    local out: { string } = {}
    for _, row in rows do table.insert(out, tostring(row.pane)) end
    return table.concat(out, ",")
end

test("the agent that began waiting last comes first, as Go to waiting agent orders them", function()
    local rows = waitingmodel.rows({ agent(1, "a"), agent(2, "b"), agent(3, "c") }, { [1] = 5, [2] = 9, [3] = 7 }, {}, REFS, 100)
    eq(panes(rows), "2,3,1")
end)

test("agents without a prompt file, and agents that do not wait, are left out", function()
    local rows = waitingmodel.rows({ agent(1, nil), agent(2, "a", "working"), agent(3, "b"), agent(4, "c", "idle") }, {}, {}, REFS, 100)
    eq(panes(rows), "3")
end)

test("a row has the Issue ref the host pushed for the agent's prompt file", function()
    local rows = waitingmodel.rows({ agent(1, "c") }, {}, {}, REFS, 100)
    eq(rows[1].ref, "other#cc33")
end)

test("an agent the host has not pushed a ref for still shows, with a stand-in", function()
    local rows = waitingmodel.rows({ agent(1, "zz") }, {}, {}, REFS, 100)
    eq(#rows, 1)
    eq(rows[1].ref, "agent")
end)

test("an agent with no command line has a row once the own host's section names its block, through the sidebar's model", function()
    local asked: waitingmodel.Input = { pane = 7, command = nil, state = "waiting_input", message = "Which branch?" }
    local watch: waitingmodel.Watch = { agents = { asked }, order = { [7] = 1 }, since = {}, own = nil }
    local def = sidebarmount.def(function() end, function() end, function() end, function() return watch end, function() end)
    local function rows(): { waitingmodel.Row }
        local model = (def.model :: any)({ agents = REFS }, 100, { folder = nil })
        return model.waiting
    end
    eq(#rows(), 0)
    watch.own = { [promptfile.blockKey("7")] = "agent-prompts/prompt-a.md" }
    eq(#rows(), 1)
    eq(rows()[1].ref, "demo#aa11")
    eq(rows()[1].text, "Which branch?")
end)

test("a split's prompt file named for its starter block finds the same ref", function()
    local refs = { [promptfile.key("agent-prompts/prompt-7-abc.md") :: string] = "demo#dd44" }
    local rows = waitingmodel.rows({ agent(1, "7-abc") }, {}, {}, refs, 100)
    eq(rows[1].ref, "demo#dd44")
end)

test("the text is the first line of what the agent asks", function()
    local rows = waitingmodel.rows({ agent(1, "a", nil, "\n  Which branch?  \nSecond line"), agent(2, "b", nil, "") }, { [1] = 2, [2] = 1 }, {}, REFS, 100)
    eq(rows[1].text, "Which branch?")
    eq(rows[2].text, "Waiting for you")
end)

test("a long first line is cut to one line of the row's width", function()
    local rows = waitingmodel.rows({ agent(1, "a", nil, string.rep("x", 200)) }, {}, {}, REFS, 100)
    eq(utf8.len(rows[1].text), waitingmodel.TEXT_CHARS)
    eq(rows[1].text:sub(-3), "…")
end)

test("the age counts from when the window saw the agent start waiting", function()
    local rows = waitingmodel.rows({ agent(1, "a"), agent(2, "b"), agent(3, "c") }, { [1] = 1, [2] = 2, [3] = 3 }, { [1] = 100 - 5 * 60, [2] = 100 - 30 }, REFS, 100)
    eq(rows[3].age, "5m")
    eq(rows[2].age, "<1m")
    eq(rows[1].age, "—")
end)

test("an agent already waiting at load has no age", function()
    local rows = waitingmodel.rows({ agent(1, "a") }, {}, {}, REFS, 5000)
    eq(rows[1].age, "—")
end)

harness.finish()
