--!strict

-- Tests of the rule that reads a folder's Project and ready Issues out of a snapshot, outside Tern: `luau test/focusproject_test.luau`.

local focusproject = require("../focusproject")
local snapshot = require("../snapshot")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function snap(status: string?): snapshot.Snapshot
    return {
        bindings = {
            folders = { ["/a"] = { project = "alpha" }, ["/a/sub"] = { project = "alpha" }, ["/free"] = {}, ["/bad"] = { err = "bad toml" }, ["/ghost"] = { project = "ghost" } },
            status = status or "ok",
        },
        ready = {
            alpha = { total = 30, issues = { { id = "a1", title = "One", priority = 0 }, { id = "a2", title = "Two" } }, onDaemon = true },
            ghost = { total = 0, issues = {}, onDaemon = false },
        },
    }
end

test("a folder bound to a Project gives its name, total and rows", function()
    local focus = focusproject.of(snap(), "/a")
    eq(focus.kind, "project")
    eq(focus.project, "alpha")
    eq(focus.total, 30)
    eq(#focus.issues, 2)
    eq(focus.onDaemon, true)
    eq(focus.stale, false)
end)

test("two folders of one Project give the same list", function()
    eq(focusproject.of(snap(), "/a/sub").project, "alpha")
end)

test("a folder the snapshot lists as unbound is unbound", function()
    eq(focusproject.of(snap(), "/free").kind, "unbound")
end)

test("a folder the host has not polled yet is being read, never unbound", function()
    eq(focusproject.of(snap(), "/new").kind, "reading")
end)

test("no snapshot yet, and no bindings section, are being read", function()
    eq(focusproject.of({}, "/a").kind, "reading")
end)

test("no focused folder is none", function()
    eq(focusproject.of(snap(), nil).kind, "none")
    eq(focusproject.of(snap(), "").kind, "none")
end)

test("a Binding that could not be read says so", function()
    local focus = focusproject.of(snap(), "/bad")
    eq(focus.kind, "error")
    eq(focus.err, "bad toml")
end)

test("a Project the daemon lacks is a Project that is not on the daemon", function()
    local focus = focusproject.of(snap(), "/ghost")
    eq(focus.kind, "project")
    eq(focus.onDaemon, false)
    eq(#focus.issues, 0)
end)

test("a stale snapshot keeps its lists and marks them stale", function()
    local focus = focusproject.of(snap("stale"), "/a")
    eq(focus.kind, "project")
    eq(focus.stale, true)
    eq(#focus.issues, 2)
end)

test("a stale snapshot has nothing for a folder it never read", function()
    eq(focusproject.of(snap("stale"), "/new").kind, "unreadable")
end)

test("an old binary and a missing one are reported whatever the folder", function()
    eq(focusproject.of({ bindings = { folders = {}, status = "outdated" } }, "/a").kind, "outdated")
    eq(focusproject.of({ bindings = { folders = {}, status = "missing" } }, "/a").kind, "missing")
end)

test("a bound folder whose Project has no ready list yet is being read", function()
    local s = snap()
    s.ready = {}
    eq(focusproject.of(s, "/a").kind, "reading")
end)

test("the ref of a row is the Project and the short id", function()
    eq(focusproject.ref("alpha", "a1"), "alpha/a1")
end)

harness.finish()
