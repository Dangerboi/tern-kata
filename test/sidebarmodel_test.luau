--!strict

-- Tests of the Kata sidebar's model, outside Tern: `luau test/sidebarmodel_test.luau`.

local focusproject = require("../focusproject")
local sidebarmodel = require("../sidebarmodel")
local snapshot = require("../snapshot")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function state(total: number, rows: number, status: string?): snapshot.Snapshot
    local issues: { snapshot.ReadyIssue } = {}
    for n = 1, rows do table.insert(issues, { id = "id" .. n, title = "Title " .. n, priority = if n == 1 then 0 elseif n == 2 then nil else 4 }) end
    return {
        bindings = { folders = { ["/a"] = { project = "alpha" }, ["/free"] = {}, ["/g"] = { project = "ghost" }, ["/bad"] = { err = "bad toml" } }, status = status or "ok" },
        ready = { alpha = { total = total, issues = issues, onDaemon = true }, ghost = { total = 0, issues = {}, onDaemon = false } },
    }
end

local function model(s: snapshot.Snapshot, folder: string?): sidebarmodel.Model
    return sidebarmodel.of(focusproject.of(s, folder))
end

test("only a bound folder offers the plus that files an Issue in its Project", function()
    eq(model(state(3, 3), "/a").create, true)
    eq(model(state(0, 0), "/g").create, true)
    eq(model(state(3, 3), "/free").create, false)
    eq(model(state(3, 3), "/bad").create, false)
    eq(model(state(3, 3), nil).create, false)
end)

test("the waiting rows go in the model as given, none by default", function()
    eq(#model(state(3, 3), "/a").waiting, 0)
    local waiting: { sidebarmodel.Wait } = { { pane = 4, ref = "alpha#a1", text = "Which branch?", age = "2m" } }
    local m = sidebarmodel.of(focusproject.of(state(3, 3), "/free"), waiting)
    eq(#m.waiting, 1)
    eq(m.waiting[1].ref, "alpha#a1")
    eq(m.message, "No Project here")
end)

test("a bound folder shows the Project, the count and a row per Issue", function()
    local m = model(state(3, 3), "/a")
    eq(m.title, "alpha")
    eq(m.count, "3")
    eq(m.message, nil)
    eq(#m.rows, 3)
    eq(m.rows[1].id, "id1")
    eq(m.rows[1].title, "Title 1")
    eq(m.rows[1].ref, "alpha/id1")
    eq(m.rows[1].tone, "p0")
    eq(m.rows[2].tone, "none")
    eq(m.rows[3].tone, "p4")
    eq(m.more, 0)
end)

test("a cut list says how many of how many, and how many more the Pane has", function()
    local m = model(state(37, 20), "/a")
    eq(m.count, "20 of 37")
    eq(m.more, 17)
end)

test("a Project with nothing ready says so, not a blank panel", function()
    local m = model(state(0, 0), "/a")
    eq(m.count, "0")
    eq(m.message, "Nothing ready")
    eq(#m.rows, 0)
end)

test("an unbound folder says it has no Project, with no count", function()
    local m = model(state(3, 3), "/free")
    eq(m.message, "No Project here")
    eq(m.count, nil)
    eq(#m.rows, 0)
end)

test("a folder not read yet says reading, not no Project", function()
    eq(model(state(3, 3), "/new").message, "reading…")
end)

test("a Project the daemon lacks keeps its name and says so", function()
    local m = model(state(3, 3), "/g")
    eq(m.title, "ghost")
    eq(m.message, "Project not on the daemon")
end)

test("a stale list is kept and marked stale", function()
    local m = model(state(3, 3, "stale"), "/a")
    eq(m.stale, true)
    eq(#m.rows, 3)
    eq(model(state(3, 3), "/a").stale, false)
end)

test("an old binary says to update tern-kata, a missing one that it is not installed", function()
    eq(model(state(3, 3, "outdated"), "/a").message, "update tern-kata")
    eq(model(state(3, 3, "missing"), "/a").message, "tern-kata is not installed on the session host")
end)

test("a Binding that cannot be read, a folder never read while stale, and no folder, each have a message", function()
    eq(model(state(3, 3), "/bad").message, "Cannot read this folder's Binding: bad toml")
    eq(model(state(3, 3, "stale"), "/new").message, "Cannot read the session host")
    eq(model(state(3, 3), nil).message, "This pane has no folder")
end)

test("the side-tabs rule: only Tern's vertical tabs show the panel", function()
    eq(sidebarmodel.sideTabs("Vertical"), true)
    eq(sidebarmodel.sideTabs("Horizontal"), false)
    eq(sidebarmodel.sideTabs(nil), false)
    eq(sidebarmodel.sideTabs("Vertical", false), true)
    eq(sidebarmodel.sideTabs("Vertical", true), false)
end)

test("the toggle refusal names top tabs and auto-hidden side tabs apart", function()
    eq(sidebarmodel.refusal("Vertical", false), nil)
    eq(sidebarmodel.refusal("Vertical", nil), nil)
    assert((sidebarmodel.refusal("Horizontal", false) :: string):find("side tabs", 1, true))
    local hidden = sidebarmodel.refusal("Vertical", true)
    assert(hidden ~= nil and hidden:find("auto-hide", 1, true), tostring(hidden))
end)

harness.finish()
