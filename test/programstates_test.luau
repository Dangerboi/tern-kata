--!strict

-- Tests of the Claude Code, pi and Codex agent states on plain data, outside Tern: `luau test/programstates_test.luau`.

local programstates = require("../programstates")
local harness = require("./harness")
local test = harness.test

local function line(program: string): string
    return "tern-kata agent --address-prefix=dana/a --ref=demo#abc -- " .. program .. " --flag @/s/tern-kata/agent-prompts/prompt-7-x.md"
end

local function changed(event: any): (string?, string?)
    local states: programstates.States = {}
    programstates.apply(states, {event = "status_changed", pane = 4, state = "working"})
    local _, old, new = programstates.apply(states, event)
    assert(states[4] == new or states[4] == "working")
    return old, new
end

local function same(got: any, want: any)
    assert(got == want, `got {got}, want {want}`)
end

test("a line changes the pane's state", function()
    local states: programstates.States = {}
    for _, step in {"working", "waiting_input", "working", "idle"} do
        local pane, _, new = programstates.apply(states, {event = "status_changed", pane = 4, state = step})
        same(pane, 4)
        same(new, step)
        same(states[4], step)
    end
    same(programstates.apply(states, {event = "status_changed", pane = 4, state = "idle", outcome = "done"}), nil)
end)

test("an exit is a state, a closed or sleeping pane has none", function()
    local _, new = changed({event = "pane_exited", pane = 4, status = 1})
    same(new, "exited")
    for _, event in {"pane_closed", "pane_hibernated"} do
        local old, gone = changed({event = event, pane = 4})
        same(old, "working")
        same(gone, nil)
    end
end)

test("another host's pane and another line change nothing", function()
    local states: programstates.States = {}
    same(programstates.apply(states, {event = "status_changed", pane = 2 ^ 52 + 4, state = "working"}), nil)
    same(programstates.apply(states, {event = "pane_started", pane = 4}), nil)
    same(programstates.apply(states, "settings loaded"), nil)
    same(next(states), nil)
end)

test("only the three programs' agents are added, once, and Tern's own entries stay as they are", function()
    local listed = {{pane = 1, command = line("omp"), state = "idle", last_message = "hi"}}
    local states: programstates.States = {[1] = "working", [2] = "waiting_input", [3] = "idle", [4] = "exited", [5] = "idle", [6] = "idle", [8] = "idle"}
    local agents = programstates.agents(states, listed, {
        {pane = 1, line = line("claude")},
        {pane = 2, line = line("claude")},
        {pane = 3, line = line("/usr/local/bin/pi")},
        {pane = 4, line = line("'C:\\tools\\codex.exe'")},
        {pane = 5, line = line("aider")},
        {pane = 6, line = "claude @/home/u/notes.md"},
        {pane = 7, line = line("claude")},
        {pane = 8, line = nil},
    })
    local got = {}
    for _, agent in agents do table.insert(got, `{agent.pane}:{agent.state}`) end
    same(table.concat(got, " "), "1:idle 2:waiting_input 3:idle 4:exited")
    assert(agents[1] == listed[1], "Tern's entry was replaced")
    same(agents[2].command, line("claude"))
end)

harness.finish()
