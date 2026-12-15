--!strict

-- Tests of what the worker widget's card sends to the Pane, and of the move from the host-drawn widget, on plain data and a fake
-- settings store, outside Tern: `luau test/workermount_test.luau`.

local workermount = require("../workermount")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

test("a card button sends the Pane the act for its verb and the run's uid", function()
    local act, value = workermount.act({ key = "act", ev = "resume", value = "01RUN" })
    eq(act, "resume-run"); eq(value, "01RUN")
    act, value = workermount.act({ key = "act", ev = "abandon", value = "01OTHER" })
    eq(act, "abandon-run"); eq(value, "01OTHER")
end)

test("Open Jobs page sends show-jobs with no value", function()
    local act, value = workermount.act({ key = "jobs", ev = "jobs", value = "" })
    eq(act, "show-jobs"); eq(value, "")
end)

test("a button with no run, and anything else the bundle sends, sends nothing", function()
    eq(workermount.act({ key = "act", ev = "resume", value = "" }), nil)
    eq(workermount.act({ key = "act", ev = "abandon", value = "" }), nil)
    eq(workermount.act({ key = "wk", ev = "click", value = "" }), nil)
end)

type Store = { settings: { [string]: any }, kv: { [string]: any }, sets: number, failSet: boolean }

type Widget = string | { id: string }

local clock: Widget = { id = "clock" }

local function store(widgets: { Widget }?): Store
    return { settings = { widgets = widgets }, kv = {}, sets = 0, failSet = false }
end

local function api(s: Store): workermount.Migration
    return {
        get = function(name: string): any return s.settings[name] end,
        set = function(name: string, value: any)
            if s.failSet then error("settings refused") end
            s.sets += 1
            s.settings[name] = value
        end,
        kv = {
            get = function(key: string): any return s.kv[key] end,
            set = function(key: string, value: any) s.kv[key] = value end,
        },
    }
end

test("a bar that held the old widget loses it, and the mount is turned on in its place", function()
    local s = store({ clock, "tern-kata/worker@text", "tern-kata/waiting" })
    workermount.migrate(api(s), true)
    eq(#s.settings.widgets, 2); eq(s.settings.widgets[1].id, "clock"); eq(s.settings.widgets[2], "tern-kata/waiting")
    eq(s.kv["mounts.worker"], true)
end)

test("a bar without it changes nothing and the mount stays off", function()
    local s = store({ clock, "tern-kata/waiting" })
    workermount.migrate(api(s), true)
    eq(s.sets, 0); eq(s.kv["mounts.worker"], nil)
    local none = store(nil)
    workermount.migrate(api(none), true)
    eq(none.sets, 0); eq(none.kv["mounts.worker"], nil)
end)

test("it runs once: a widget added back later is left, and a toggle the user turned off stays off", function()
    local s = store({ "tern-kata/worker" })
    workermount.migrate(api(s), true)
    s.kv["mounts.worker"] = nil
    s.settings.widgets = { "tern-kata/worker" }
    workermount.migrate(api(s), true)
    eq(s.sets, 1); eq(#s.settings.widgets, 1); eq(s.kv["mounts.worker"], nil)
    local fresh = store({ "clock" })
    workermount.migrate(api(fresh), true)
    fresh.settings.widgets = { "tern-kata/worker" }
    workermount.migrate(api(fresh), true)
    eq(fresh.sets, 0)
end)

test("a settings write that fails leaves the bar and the toggle as they were, to try again at the next window", function()
    local s = store({ "tern-kata/worker" })
    s.failSet = true
    eq(workermount.migrate(api(s), true), false)
    eq(#s.settings.widgets, 1); eq(s.kv["mounts.worker"], nil)
    s.failSet = false
    eq(workermount.migrate(api(s), true), true)
    eq(workermount.migrate(api(s), true), true)
    eq(#s.settings.widgets, 0); eq(s.kv["mounts.worker"], true)
end)

test("with no push received yet the old widget stays and nothing is remembered, until a push comes", function()
    local s = store({ clock, "tern-kata/worker@text" })
    workermount.migrate(api(s), false)
    eq(s.sets, 0)
    eq(s.kv["mounts.worker"], nil)
    eq(s.kv["mounts.worker.migrated"], nil)
    eq(#(s.settings.widgets :: any), 2)
    workermount.migrate(api(s), true)
    eq(#(s.settings.widgets :: any), 1)
    eq(s.kv["mounts.worker"], true)
end)

test("the migrator tries again at the next push until it ran to its end, then stops", function()
    local s = store({ "tern-kata/worker" })
    s.failSet = true
    local after = 0
    local migrate = workermount.migrator(function(_cx: any): workermount.Migration return api(s) end, function() after += 1 end)
    migrate("cx")
    migrate("cx")
    eq(#s.settings.widgets, 1)
    eq(after, 2)
    s.failSet = false
    migrate("cx")
    eq(#s.settings.widgets, 0); eq(s.kv["mounts.worker"], true)
    s.settings.widgets = { "tern-kata/worker" }
    migrate("cx")
    eq(#s.settings.widgets, 1)
    eq(after, 3)
end)

test("a migration that raises is tried again at the next push", function()
    local s = store({ "tern-kata/worker" })
    local calls = 0
    local migrate = workermount.migrator(function(_cx: any): workermount.Migration
        calls += 1
        if calls == 1 then error("no settings yet") end
        return api(s)
    end, function() end)
    migrate("cx")
    migrate("cx")
    eq(#s.settings.widgets, 0)
end)

harness.finish()
