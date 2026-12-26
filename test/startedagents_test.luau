--!strict

-- Tests of the agents the host half sees start, outside Tern: `luau test/startedagents_test.luau`.

local promptfile = require("../promptfile")
local startedagents = require("../startedagents")
local harness = require("./harness")

local test = harness.test

local LINE = "tern-kata agent --as=me --ref=p#1 -- omp @C:\\Users\\me\\state\\agent-prompts\\prompt-12-345.md"
local KEY = "agent-prompts/prompt-12-345.md"

-- As Tern starts an agent there: the program itself, a word an argument.
local function direct(pane: string): any
    return { program = "tern-kata", args = { "agent", "--as=me", "--ref=p#1", "--", "omp", "@C:\\Users\\me\\state\\agent-prompts\\prompt-12-345.md" }, cwd = "C:\\repo", env = { TERN_PANE = pane } }
end

local function cmd(line: string, pane: any): any
    return { program = "C:\\Windows\\System32\\cmd.exe", args = { "/c", line }, cwd = "C:\\repo", env = { TERN_PANE = pane } }
end

test("an agent is named by its block before Tern lists it, starter included, started directly or through a shell", function()
    for _, spec in { direct("77"), cmd(LINE, "77") } do
        local started: startedagents.Started = {}
        assert(startedagents.spawned(started, spec))
        local command = promptfile.command(nil, 77, startedagents.with(started, nil))
        assert(command == KEY, tostring(command))
        assert(promptfile.starter(command) == 12)
    end
end)

test("a pane that starts something else later no longer names the agent", function()
    local started: startedagents.Started = {}
    startedagents.spawned(started, direct("77"))
    assert(not startedagents.spawned(started, cmd("dir", "77")))
    assert(startedagents.with(started, nil) == nil)
end)

test("a closed pane is forgotten at the second look without it, a pane not listed yet is not", function()
    local started: startedagents.Started = {}
    startedagents.spawned(started, direct("77"))
    startedagents.spawned(started, direct("78"))
    local missing = startedagents.prune(started, { 77 }, {})
    assert(started["block:78"] ~= nil, "one look without the pane dropped it")
    missing = startedagents.prune(started, { 77, 78 }, missing)
    missing = startedagents.prune(started, { 77 }, missing)
    assert(started["block:78"] ~= nil, "a pane listed in between was dropped")
    startedagents.prune(started, { 77 }, missing)
    assert(started["block:78"] == nil and started["block:77"] ~= nil)
end)

test("a pane the window runs itself is named by the window's id for it", function()
    local started: startedagents.Started = {}
    local spec = cmd(LINE, nil)
    spec.env.TERN_WINDOW_PANE = "78"
    assert(startedagents.spawned(started, spec))
    assert(promptfile.command(nil, 78, startedagents.with(started, nil)) == KEY)
end)

test("a pane that starts no agent, or whose spec is not as Tern documents it, notes nothing", function()
    local started: startedagents.Started = {}
    for _, spec in { cmd("dir", "77"), cmd(LINE, nil), cmd(LINE, "x"), { program = "cmd.exe" }, { args = { 1 :: any, {} }, env = { TERN_PANE = "7" } }, "spec" } :: { any } do
        assert(not startedagents.spawned(started, spec))
    end
    assert(startedagents.with(started, nil) == nil)
end)

test("what the snapshot says stays beside the agents seen to start, also when it says nothing", function()
    local started: startedagents.Started = {}
    startedagents.spawned(started, cmd(LINE, "77"))
    local known = { [KEY] = "p#1", ["block:5"] = "agent-prompts/prompt-9-1.md" }
    local agents = startedagents.with(started, known) :: { [string]: string }
    assert(agents[KEY] == "p#1" and agents["block:5"] ~= nil and agents["block:77"] == KEY)
    assert((known :: any)["block:77"] == nil, "the snapshot's own table was changed")
    assert((startedagents.with(started, nil) :: { [string]: string })["block:77"] == KEY)
end)

test("an agent's pane that exits is forgotten", function()
    local started: startedagents.Started = {}
    startedagents.spawned(started, cmd(LINE, "77"))
    assert(not startedagents.exited(started, 5))
    assert(startedagents.exited(started, 77))
    assert(startedagents.with(started, nil) == nil)
end)

harness.finish()
