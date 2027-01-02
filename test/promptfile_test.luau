--!strict

-- Tests of the rule that names an agent's prompt file in a command line, outside Tern: `luau test/promptfile_test.luau`.

local promptfile = require("../promptfile")
local placement = require("../placement")
local harness = require("./harness")

local test = harness.test

test("a tab's or background agent's file names the starting Pane's block", function()
    assert(promptfile.starter("sleep @/state/agent-prompts/prompt-12-345.md") == 12)
    assert(promptfile.starter("omp @C:\\state\\agent-prompts\\prompt-7-1.md") == 7)
end)

test("a split agent's file is a prompt file with no starter", function()
    assert(promptfile.has("omp @/state/agent-prompts/prompt-345.md"))
    assert(promptfile.starter("omp @/state/agent-prompts/prompt-345.md") == nil)
end)

test("a secret file beside the prompt file is not the prompt file", function()
    assert(not promptfile.has("omp --token-file=/state/agent-prompts/prompt-12-345.md.token"))
    assert(not promptfile.has("omp --env-file /state/agent-prompts/prompt-12-345.md.env"))
    assert(promptfile.has("omp --token-file=/state/agent-prompts/prompt-12-345.md.token @/state/agent-prompts/prompt-12-345.md"))
end)

test("the wrapper's --prompt-file flag names the prompt file, in either form", function()
    assert(promptfile.has("tern-kata agent --prompt-file=/state/agent-prompts/prompt-12-345.md --ref=p#1 -- omp"))
    assert(promptfile.has("tern-kata agent --prompt-file /state/agent-prompts/prompt-12-345.md -- omp"))
    assert(promptfile.has("tern-kata agent '--prompt-file=C:\\state\\agent-prompts\\prompt-12-345.md' -- omp"))
    assert(promptfile.starter("tern-kata agent --prompt-file=/state/agent-prompts/prompt-12-345.md -- omp") == 12)
    assert(promptfile.has("tern-kata agent --prompt-file=/state/agent-prompts/prompt-345.md"))
end)

test("a file outside the agent-prompts folder, or not named prompt-*.md, is not one", function()
    assert(not promptfile.has("omp @/state/prompt-12-345.md"))
    assert(not promptfile.has("omp @/state/agent-prompts/notes.md"))
    assert(not promptfile.has(nil))
    assert(not promptfile.isPath("@spec.md"))
    assert(promptfile.isPath("/s/agent-prompts/prompt-1-2.md"))
    assert(not promptfile.isPath("/s/agent-prompts/prompt-1-2.md.token"))
end)

test("key names a prompt file the same whatever its folder or slash", function()
    assert(promptfile.key("omp @/state/agent-prompts/prompt-12-345.md") == "agent-prompts/prompt-12-345.md")
    assert(promptfile.key("C:\\state\\agent-prompts\\prompt-12-345.md") == "agent-prompts/prompt-12-345.md")
    assert(promptfile.key("/s/agent-prompts/prompt-1.md.token") == nil)
    assert(promptfile.key("omp") == nil)
    assert(promptfile.key(nil) == nil)
end)

test("an agent's command line is what Tern lists, else the prompt file its block has on this host", function()
    local agents = {[promptfile.blockKey("7")] = "agent-prompts/prompt-12-345.md"}
    assert(promptfile.command("omp", 7, agents) == "omp")
    local null = {} -- tern.json.null
    local found = promptfile.command(null, 7, agents)
    assert(found == "agent-prompts/prompt-12-345.md")
    assert(promptfile.has(found) and promptfile.starter(found) == 12)
    assert(promptfile.command(null, 8, agents) == nil)
    assert(promptfile.command(null, 7, nil) == nil)
    -- A pane of another host is tagged above every block id, so it is not this host's block 7.
    assert(promptfile.command(null, 2 ^ 52 + 2 ^ 46 + 7, agents) == nil)
end)

test("what an agent asks is read only if it can be a row: its command names a prompt file, or none and the pane is this machine's", function()
    local null = {} -- tern.json.null
    assert(promptfile.mayWait(7, "omp @/state/agent-prompts/prompt-12-345.md"))
    assert(not promptfile.mayWait(7, "omp"))
    assert(promptfile.mayWait(7, null))
    assert(not promptfile.mayWait(2 ^ 52 + 2 ^ 46 + 7, null))
    assert(promptfile.mayWait(2 ^ 52 + 2 ^ 46 + 7, "omp @/state/agent-prompts/prompt-345.md"))
end)

test("a relay pass never moves the tab of an agent Tern lists with no command line", function()
    local null = {} -- tern.json.null
    local function plan(command: any)
        return placement.plan({
            tabs = {{id = 1, session = 1, position = 0}, {id = 2, session = 1, position = 1}, {id = 3, session = 1, position = 2}},
            panes = {{pane = 12, tab = 1, kata = true}, {pane = 8, tab = 2, kata = false}, {pane = 7, tab = 3, kata = false}},
            agents = {promptfile.relayAgent(7, command)},
            hidden = {}, placed = {}, focused = nil,
        })
    end
    local moved = plan("omp @/state/agent-prompts/prompt-12-345.md").moves
    assert(#moved == 1 and moved[1].tab == 3 and moved[1].position == 1)
    local kept = plan(null)
    assert(#kept.moves == 0 and #kept.tried == 0)
end)

test("the file the Pane opens to have an agent unparked names that agent, and no other file does", function()
    assert(promptfile.unparkAsk("/state/tern-kata/unpark-agent/prompt-12-345.md") == promptfile.key("omp @/state/agent-prompts/prompt-12-345.md"))
    assert(promptfile.unparkAsk("C:\\state\\unpark-agent\\prompt-345.md") == "agent-prompts/prompt-345.md")
    for _, path in {"/state/agent-prompts/prompt-12-345.md", "/w/unpark-agent/notes.md", "/w/unpark-agent/prompt-1.md.token", "/w/my-unpark-agent/prompt-1.md"} do
        assert(promptfile.unparkAsk(path) == nil, path)
    end
end)

test("the Issue of a pane is that of the agent in its block, and no other pane has one", function()
    local agents = { ["agent-prompts/prompt-12-345.md"] = "demo#ab12", ["block:900"] = "agent-prompts/prompt-12-345.md" }
    assert(promptfile.issueRef(900, agents) == "demo#ab12")
    assert(promptfile.issueRef(901, agents) == nil)
    assert(promptfile.issueRef(900 + 2 ^ 52, agents) == nil)
    assert(promptfile.issueRef(900, nil) == nil)
end)

test("an agent's Issue is opened by its Project and short id, when tern-kata can open that Project", function()
    local project, shortID = promptfile.openable("My Project#ab12")
    assert(project == "My Project" and shortID == "ab12")
    assert(promptfile.openable("a#b#ab12") == nil)
    for _, ref in { "a/b#ab12", "100%#ab12", "why?#ab12", "a\\b#ab12", "demo", "#ab12" } do
        assert(promptfile.openable(ref) == nil, ref)
    end
    assert(promptfile.openable(nil) == nil)
end)

harness.finish()
