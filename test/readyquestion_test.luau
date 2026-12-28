--!strict

-- Tests of the host half's snapshot question, outside Tern: `luau test/readyquestion_test.luau`.

local questions = require("../questions")
local readyquestion = require("../readyquestion")
local snapshot = require("../snapshot")
local codec = require("./jsoncodec")
local harness = require("./harness")

local test = harness.test
local json = codec.json

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

type Fake = {
    q: questions.Question,
    panes: { { cwd: string? } },
    pushed: { { bindings: snapshot.Bindings?, ready: any, agents: { [string]: string }?, host: string? } },
    warned: { string },
}

local function fake(): Fake
    local f: Fake = { panes = {}, pushed = {}, warned = {}, q = nil :: any }
    f.q = readyquestion.question({
        panes = function(): { { cwd: string? } } return f.panes end,
        json = json,
        set = function(bindings: snapshot.Bindings?, ready: { [string]: snapshot.ReadyProject }?, agents: { [string]: string }?, host: string?)
            table.insert(f.pushed, { bindings = bindings, ready = ready, agents = agents, host = host })
        end,
        log = questions.newLog(),
        warn = function(line: string) table.insert(f.warned, line) end,
    })
    return f
end

local function result(status: number, stdout: string?, stderr: string?, timed_out: boolean?): any
    return { status = status, stdout = stdout or "", stderr = stderr or "", timed_out = timed_out or false }
end

local GOOD = json.encode(({
    HostID = "feed0001",
    Folders = { { Folder = "/a", Project = "alpha", Unbound = false, Err = "" }, { Folder = "/free", Project = "", Unbound = true, Err = "" },
        { Folder = "/bad", Project = "", Unbound = false, Err = "toml" } },
    Projects = { { Project = "alpha", OnDaemon = true, ReadyTotal = 22, Ready = { { ShortID = "a1", Title = "One", Priority = 1 :: any }, { ShortID = "a2", Title = "Two", Priority = nil :: any } } } },
    Agents = { { PromptFile = "/state/agent-prompts/prompt-1-abc.md", IssueRef = "alpha#a1" }, { PromptFile = "C:\\state\\agent-prompts\\prompt-xyz.md", IssueRef = "alpha#a2" },
        { PromptFile = "", IssueRef = "alpha#a3" }, { PromptFile = "/state/notes.md", IssueRef = "alpha#a4" } },
}) :: any)

local function ask(f: Fake): boolean
    return (f.q.when :: any)(nil)
end

test("the question asks for each distinct pane folder, once, in a stable order", function()
    local f = fake()
    f.panes = { { cwd = "/b" }, { cwd = "/a" }, { cwd = "/b" }, { cwd = "" }, { cwd = nil } }
    eq(ask(f), true)
    local args = (f.q.args_now :: any)()
    eq(table.concat(args, " "), "snapshot --json -- /a /b")
end)

test("it is not asked when no pane has a folder, and it forgets what it held", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    eq(ask(f), true)
    f.q.on_answer(result(0, GOOD))
    eq(#f.pushed, 1)
    f.panes = {}
    eq(ask(f), false)
    eq(#f.pushed, 2)
    eq(f.pushed[2].bindings, nil)
    eq(f.pushed[2].ready, nil)
    eq(ask(f), false)
    eq(#f.pushed, 2)
end)

test("the answer becomes the bindings and the ready lists", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, GOOD))
    local pushed = f.pushed[1]
    assert(pushed.bindings ~= nil)
    eq(pushed.bindings.status, "ok")
    eq(pushed.bindings.folders["/a"].project, "alpha")
    eq(pushed.bindings.folders["/free"].project, nil)
    eq(pushed.bindings.folders["/free"].err, nil)
    eq(pushed.bindings.folders["/bad"].err, "toml")
    eq(pushed.ready.alpha.total, 22)
    eq(pushed.ready.alpha.issues[1].id, "a1")
    eq(pushed.ready.alpha.issues[1].priority, 1)
    eq(pushed.ready.alpha.issues[2].priority, nil)
    eq(pushed.ready.alpha.onDaemon, true)
end)

test("a failed or outdated snapshot that printed nothing is logged as such", function()
    local failing = fake()
    failing.panes = { { cwd = "/a" } }
    ask(failing)
    failing.q.on_answer(result(1, "", "\n  \n"))
    assert(failing.warned[1]:find("(status 1, and it printed no reason)", 1, true), failing.warned[1])
    local old = fake()
    old.panes = { { cwd = "/a" } }
    ask(old)
    old.q.on_answer(result(2))
    assert(old.warned[1]:find("no `snapshot` (it printed no reason)", 1, true), old.warned[1])
end)

test("the agents section also maps each agent's block to its prompt file", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, json.encode(({
        Folders = {}, Projects = {},
        Agents = { { PromptFile = "C:\\state\\agent-prompts\\prompt-4-abc.md", IssueRef = "alpha#a1", Block = "7" } },
    }) :: any)))
    local agents = f.pushed[1].agents :: { [string]: string }
    eq(agents["block:7"], "agent-prompts/prompt-4-abc.md")
    eq(agents["agent-prompts/prompt-4-abc.md"], "alpha#a1")
end)

test("the agents map each prompt file to its Issue ref; an entry with no prompt file is left out", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, GOOD))
    local agents = f.pushed[1].agents :: { [string]: string }
    eq(agents["agent-prompts/prompt-1-abc.md"], "alpha#a1")
    eq(agents["agent-prompts/prompt-xyz.md"], "alpha#a2")
    local n = 0
    for _ in agents do n += 1 end
    eq(n, 2)
end)

test("an answer with no Agents field has no agents", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, json.encode(({ Folders = { { Folder = "/a", Project = "", Unbound = true, Err = "" } }, Projects = {} }) :: any)))
    eq(f.pushed[1].agents, nil)
end)

test("a failed read keeps the last agents with the last lists, and no folder forgets them", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, GOOD))
    f.q.on_answer(result(1, "", "daemon down"))
    eq((f.pushed[2].agents :: { [string]: string })["agent-prompts/prompt-1-abc.md"], "alpha#a1")
    f.panes = {}
    ask(f)
    eq(f.pushed[3].agents, nil)
end)

test("a failed read keeps the last lists and marks them stale", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, GOOD))
    f.q.on_answer(result(1, "", "tern-kata: snapshot: daemon down"))
    local pushed = f.pushed[2]
    assert(pushed.bindings ~= nil)
    eq(pushed.bindings.status, "stale")
    eq(pushed.bindings.folders["/a"].project, "alpha")
    eq(pushed.ready.alpha.total, 22)
    eq(#f.warned, 1)
    assert(f.warned[1]:find("daemon down", 1, true), f.warned[1])
    f.q.on_answer(result(1, "", "tern-kata: snapshot: daemon down"))
    eq(#f.warned, 1)
    f.q.on_answer(result(0, GOOD))
    eq((f.pushed[4].bindings :: snapshot.Bindings).status, "ok")
end)

test("a timeout and a process that cannot start are failures too", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(-1, "", "", true))
    eq((f.pushed[1].bindings :: snapshot.Bindings).status, "stale")
    assert(f.q.on_fail ~= nil)
    f.q.on_fail("no such file")
    eq((f.pushed[2].bindings :: snapshot.Bindings).status, "stale")
end)

test("a first read that fails has no lists, only the stale status", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(1, "", "boom"))
    local bindings = f.pushed[1].bindings :: snapshot.Bindings
    eq(bindings.status, "stale")
    eq(next(bindings.folders), nil)
    eq(f.pushed[1].ready, nil)
end)

test("output that is not a snapshot is a failure", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, "not json"))
    eq((f.pushed[1].bindings :: snapshot.Bindings).status, "stale")
end)

test("an older binary exits 2: the sidebar is told to update, and the log says so once", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(2, "", "tern-kata: unexpected argument \"snapshot\": kata tui takes an issue ref"))
    f.q.on_answer(result(2, "", "tern-kata: unexpected argument \"snapshot\": kata tui takes an issue ref"))
    eq((f.pushed[1].bindings :: snapshot.Bindings).status, "outdated")
    eq(f.pushed[1].ready, nil)
    eq(#f.warned, 1)
    assert(f.warned[1]:find("tern-kata update", 1, true), f.warned[1])
end)

test("a missing binary is told to the sidebar", function()
    local f = fake()
    readyquestion.missing(function(bindings: snapshot.Bindings?, ready: any) table.insert(f.pushed, { bindings = bindings, ready = ready }) end)
    eq((f.pushed[1].bindings :: snapshot.Bindings).status, "missing")
end)

test("the question has the time limit of the other quick questions", function()
    local f = fake()
    eq(f.q.timeout_ms, readyquestion.LIMIT_MS)
end)

test("no more folders than the cap are asked", function()
    local f = fake()
    for n = 1, readyquestion.MAX_FOLDERS + 10 do table.insert(f.panes, { cwd = string.format("/f/%03d", n) }) end
    ask(f)
    eq(#(f.q.args_now :: any)() - 3, readyquestion.MAX_FOLDERS)
end)

test("the host's id comes with the answer and stays when no pane has a folder any more", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    eq(ask(f), true)
    f.q.on_answer(result(0, GOOD))
    eq(f.pushed[1].host, "feed0001")
    f.panes = {}
    eq(ask(f), false)
    eq(f.pushed[2].bindings, nil)
    eq(f.pushed[2].host, "feed0001")
end)

test("an answer with no host id leaves the host unknown", function()
    local f = fake()
    f.panes = { { cwd = "/a" } }
    ask(f)
    f.q.on_answer(result(0, json.encode(({ Folders = {}, Projects = {} }) :: any)))
    eq(f.pushed[1].host, nil)
end)

test("with no pane folder the question asks once for the host's id alone, and sets no Bindings", function()
    local f = fake()
    eq(ask(f), true)
    eq(table.concat((f.q.args_now :: any)(), " "), "snapshot --json")
    f.q.on_answer(result(0, GOOD))
    eq(#f.pushed, 1)
    eq(f.pushed[1].host, "feed0001")
    eq(f.pushed[1].bindings, nil)
    eq(f.pushed[1].ready, nil)
    eq(f.pushed[1].agents, nil)
    eq(ask(f), false)
    eq(#f.pushed, 1)
end)

test("the host's id is asked for again while no answer has come, and a failure of that ask changes no Bindings", function()
    local f = fake()
    eq(ask(f), true)
    ;(f.q.on_fail :: any)("could not start")
    eq(#f.pushed, 1)
    eq(f.pushed[1].bindings, nil)
    eq(f.pushed[1].host, nil)
    eq(ask(f), true)
    f.q.on_answer(result(2, "", "usage"))
    eq(f.pushed[2].bindings, nil)
    eq(ask(f), false)
end)

harness.finish()
