--!strict

-- Tests of the window mount controller, on a fake Tern, outside it: `luau test/mounts_test.luau`.

local mounts = require("../mounts")
local snapshot = require("../snapshot")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

type Fake = {
    api: mounts.Api,
    calls: { string },
    live: { [string]: any },
    kv: { [string]: any },
    timers: { { ms: number, fn: () -> (), cancelled: boolean } },
    clock: { now: number },
    logs: { string },
    failMount: boolean,
    -- Mount ids whose mount raises, as against every one (`failMount`).
    failIds: { [string]: boolean? },
    -- The spec of each mount call, newest last per id.
    specs: { [string]: any },
    later: { (cx: any) -> () },
    pushed: { string },
    -- The call each `redraw` followed.
    redraws: { string },
}

local function fake(): Fake
    local f: Fake = { calls = {}, live = {}, kv = {}, timers = {}, clock = { now = 1000 }, logs = {}, failMount = false, failIds = {}, specs = {}, later = {}, pushed = {}, redraws = {}, api = nil :: any }
    f.api = {
        mount = function(id: string, spec: any)
            if f.failMount or f.failIds[id] then error("no mounts here") end
            table.insert(f.calls, "mount " .. id .. " " .. spec.slot .. " " .. spec.ui)
            f.live[id] = spec.model
            f.specs[id] = spec
        end,
        update = function(id: string, model: any)
            table.insert(f.calls, "update " .. id)
            f.live[id] = model
        end,
        unmount = function(id: string): boolean
            table.insert(f.calls, "unmount " .. id)
            local was = f.live[id] ~= nil
            f.live[id] = nil
            return was
        end,
        kv = {
            get = function(key: string): any return f.kv[key] end,
            set = function(key: string, value: any) f.kv[key] = value end,
        },
        now = function(): number return f.clock.now end,
        timer = function(ms: number, fn: () -> ()): { cancel: (any) -> () }
            local t = { ms = ms, fn = fn, cancelled = false }
            table.insert(f.timers, t)
            return { cancel = function() t.cancelled = true end }
        end,
        log = function(text: string) table.insert(f.logs, text) end,
        later = function(run: (cx: any) -> ()) table.insert(f.later, run) end,
        redraw = function() table.insert(f.redraws, f.calls[#f.calls]) end,
        read_push = function(_c: mounts.Controller, pane: number, url: string, _cx: any, _mayDecode: boolean): string
            table.insert(f.pushed, pane .. ":" .. url)
            return "decoded"
        end,
    }
    return f
end

-- What the window half does with a decoded push: the host id its url named is the snapshot's own.
local function push(c: mounts.Controller, s: snapshot.Snapshot, raw: string?, pane: number?, own: boolean?, machine: number?)
    c:receive(s, raw, pane, own, s.host, machine)
end

local function snap(text: string?): snapshot.Snapshot
    if text == nil then return {} end
    return { worker = { executor = text, pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
end

-- A toggled mount whose model is the worker's executor name, nothing without a worker.
local function widget(ticks: number?): mounts.Def
    return {
        id = "worker", title = "the worker widget", ui = "worker", slot = "statusbar.widget", toggle = "mounts.worker",
        model = function(state: snapshot.Snapshot, now: number): any?
            if state.worker == nil then return nil end
            return { name = state.worker.executor, now = now }
        end,
        tick = function(state: snapshot.Snapshot): number?
            return if state.worker ~= nil and state.worker.executor == "ticking" then ticks else nil
        end,
    }
end

test("a toggled mount stays off until its toggle is on, whatever the snapshot says", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget())
    push(c, snap("box"))
    eq(#f.calls, 0)
    eq(c:enabled("worker"), false)
end)

test("toggling on mounts it with the model, off unmounts it, and the choice is kept in tern.kv", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget())
    push(c, snap("box"))
    eq(c:toggle("worker"), true)
    eq(f.calls[1], "mount worker statusbar.widget worker")
    eq(f.live.worker.name, "box")
    eq(f.kv["mounts.worker"], true)
    eq(c:toggle("worker"), false)
    eq(f.calls[2], "unmount worker")
    eq(f.kv["mounts.worker"], nil)
end)

test("a snapshot with no worker takes the mount away, and one with a worker brings it back", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget())
    c:toggle("worker")
    push(c, snap("box"))
    eq(f.live.worker.name, "box")
    push(c, snap(nil))
    eq(f.live.worker, nil)
    push(c, snap("again"))
    eq(f.live.worker.name, "again")
    local mountsMade = 0
    for _, call in f.calls do if call:sub(1, 5) == "mount" then mountsMade += 1 end end
    eq(mountsMade, 2)
end)

test("a snapshot that changes the model updates the live mount rather than mounting it again", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget())
    c:toggle("worker")
    push(c, snap("one"))
    push(c, snap("two"))
    eq(f.calls[#f.calls], "update worker")
    eq(f.live.worker.name, "two")
end)

test("the same payload twice is heard once", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget())
    c:toggle("worker")
    push(c, snap("one"), "raw-1")
    local before = #f.calls
    push(c, snap("one"), "raw-1")
    eq(#f.calls, before)
    push(c, snap("two"), "raw-2")
    assert(#f.calls > before)
end)

test("start remounts what a reload dropped, from the toggle and the copy of the snapshot in tern.kv", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, worker = { executor = "kept", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local c = mounts.new(f.api)
    c:define(widget())
    c:start()
    eq(f.live.worker.name, "kept")
    c:start()
    eq(f.calls[#f.calls], "update worker")
end)

-- Tern (seen in 1.0.8) shows a widget bar with nothing else in it only when the tab bar is next drawn, which mounting does not do.
test("a mount new in the widget bar or gone from it asks Tern to draw, an update and a mount elsewhere do not", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, worker = { executor = "kept", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local c = mounts.new(f.api)
    local panel = widget()
    panel.id, panel.slot = "panel", "sidebar.panel"
    c:define(widget())
    c:define(panel)
    f.kv["mounts.worker"] = true
    c:start()
    c:start()
    eq(table.concat(f.redraws, "|"), "mount worker statusbar.widget worker")
    c:toggle("worker")
    eq(#f.redraws, 2)
end)

test("a store that cannot be read at first is read again, and a toggle once read keeps its value while it cannot", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, worker = { executor = "kept", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local get = f.api.kv.get
    local function broken(_key: string): any error("timed out") end
    f.api.kv.get = broken
    local c = mounts.new(f.api)
    c:define(widget())
    c:start()
    eq(#f.calls, 0)
    f.api.kv.get = get
    f.clock.now += 11
    c:start()
    eq(f.live.worker.name, "kept")
    f.api.kv.get = broken
    c:refresh()
    eq(f.live.worker.name, "kept")
end)

test("a repeated push shows the mount once its toggle can be read", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    local get = f.api.kv.get
    f.api.kv.get = function(_key: string): any error("timed out") end
    local c = mounts.new(f.api)
    c:define(widget())
    c:start()
    local state: any = { v = 1, worker = { executor = "pushed", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    c:receive(state, "raw", 4, true)
    eq(#f.calls, 0)
    f.api.kv.get = get
    c:repeated(nil, "raw", 4, true, nil)
    eq(#f.calls, 0)
    f.clock.now += 11
    eq(c:repeated(nil, "raw", 4, true, nil), true)
    eq(f.live.worker.name, "pushed")
end)

test("a stored state read late is drawn when the focus moves within its folder", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, worker = { executor = "kept", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local get = f.api.kv.get
    f.api.kv.get = function(key: string): any
        if key == snapshot.KV_KEY then error("timed out") end
        return get(key)
    end
    local c = mounts.new(f.api)
    c:define(widget())
    c:start()
    c:focus("/work", 4, true)
    eq(#f.calls, 0)
    f.api.kv.get = get
    f.clock.now += 11
    c:focus("/work", 5, true)
    eq(f.live.worker.name, "kept")
end)

test("start with a toggle on and no snapshot anywhere mounts nothing", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    local c = mounts.new(f.api)
    c:define(widget())
    c:start()
    eq(#f.calls, 0)
end)

test("a snapshot kept by an unknown version is ignored at start", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 9, worker = { executor = "future" } }
    local c = mounts.new(f.api)
    c:define(widget())
    c:start()
    eq(#f.calls, 0)
end)

test("a Tern whose mount raises is logged once and the controller keeps working", function()
    local f = fake()
    f.failMount = true
    local c = mounts.new(f.api)
    c:define(widget())
    c:toggle("worker")
    push(c, snap("one"))
    push(c, snap("two"))
    eq(#f.logs, 1)
    f.failMount = false
    push(c, snap("three"))
    eq(f.live.worker, nil)
end)

-- Runs what the controller handed `later`, with a window context that records its toasts.
local function toasts(f: Fake): { string }
    local said: { string } = {}
    local cx = { toast = function(_, level: string, text: string, sub: string?) table.insert(said, level .. ": " .. text .. " (" .. tostring(sub) .. ")") end }
    for _, run in f.later do run(cx) end
    f.later = {}
    return said
end

test("a mount Tern refuses is told once in a toast and leaves the other mounts working", function()
    local f = fake()
    f.failIds.worker = true
    local c = mounts.new(f.api)
    c:define(widget())
    c:define({ id = "create", title = "the form", ui = "create", slot = "overlay.modal", on_demand = true })
    c:toggle("worker")
    push(c, snap("one"))
    push(c, snap("two"))
    local said = toasts(f)
    eq(#said, 1)
    assert(said[1]:find("warning: tern-kata cannot show the worker widget, so it is off until you turn it on again (", 1, true) == 1 and said[1]:find("no mounts here", 1, true))
    c:open("create", { title = "" })
    eq(f.calls[#f.calls], "mount create overlay.modal create")
    eq(#toasts(f), 0)
end)

test("a refused toggled mount has its toggle turned off, and the next toggle turns it on and tries it again", function()
    local f = fake()
    f.failIds.worker = true
    local c = mounts.new(f.api)
    c:define(widget())
    push(c, snap("one"))
    eq(c:toggle("worker"), false)
    eq(f.kv["mounts.worker"], nil)
    local said = toasts(f)
    eq(#said, 1)
    assert(said[1]:find("the worker widget, so it is off", 1, true))
    eq(c:toggle("worker"), false)
    eq(#toasts(f), 1)
    f.failIds.worker = nil
    eq(c:toggle("worker"), true)
    eq(f.live.worker.name, "one")
    eq(#toasts(f), 0)
    eq(c:toggle("worker"), false)
    eq(f.live.worker, nil)
end)

test("a mount turned off by a refusal stays off at the next window start, with no toast", function()
    local f = fake()
    f.failIds.worker = true
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, worker = { executor = "kept", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local first = mounts.new(f.api)
    first:define(widget())
    first:start()
    eq(#toasts(f), 1)
    local again = mounts.new(f.api)
    again:define(widget())
    again:start()
    eq(#toasts(f), 0)
    eq(again:enabled("worker"), false)
end)

test("a bundle that fails once mounted is off in its window and told; its toggle turns it off, and again on to try it", function()
    local f = fake()
    local heard: { string } = {}
    local c = mounts.new(f.api)
    local d = widget()
    d.closed = function(reason: string) table.insert(heard, reason) end
    c:define(d)
    c:toggle("worker")
    push(c, snap("one"))
    f.specs.worker.closed("failed", "boom", {})
    f.live.worker = nil
    eq(heard[1], "failed")
    local said = toasts(f)
    eq(#said, 1)
    assert(said[1]:find("the worker widget, so it is off in this window; its toggle turns it off in every window, and again on to try it", 1, true) and said[1]:find("boom", 1, true))
    eq(f.kv["mounts.worker"], true)
    eq(c:enabled("worker"), true); eq(c:wanted("worker"), false)
    local before = #f.calls
    push(c, snap("two"))
    eq(#f.calls, before)
    eq(c:toggle("worker"), false)
    eq(c:toggle("worker"), true)
    eq(c:wanted("worker"), true)
    eq(f.live.worker.name, "two")
end)

test("a bundle that fails in one window leaves the mount on in another window of the machine", function()
    -- Two windows: each its own Tern window, one tern.kv.
    local fa, fb = fake(), fake()
    fb.kv = fa.kv
    local a = mounts.new(fa.api)
    a:define(widget())
    local b = mounts.new(fb.api)
    b:define(widget())
    a:toggle("worker")
    push(a, snap("one"))
    push(b, snap("one"))
    fa.specs.worker.closed("failed", "boom", {})
    push(b, snap("two"))
    eq(fb.live.worker.name, "two")
    push(a, snap("two"))
    eq(fa.calls[#fa.calls], "mount worker statusbar.widget worker")
    eq(#fa.calls, 1)
end)

test("an opening that hands the live instance its model never builds a fresh one; a new instance is mounted with the fresh one", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define({ id = "create", title = "the form", ui = "create", slot = "overlay.modal", on_demand = true })
    local built = 0
    local function fresh(): any
        built += 1
        return { n = "fresh" }
    end
    eq(c:open("create", { n = "first" }, fresh), "mounted")
    eq(f.live.create.n, "fresh")
    eq(c:open("create", { n = "again" }, fresh), "updated")
    eq(f.live.create.n, "again"); eq(built, 1)
    f.api.update = function() error("unknown mount") end
    eq(c:open("create", { n = "stale" }, fresh), "mounted")
    eq(f.live.create.n, "fresh"); eq(built, 2)
end)

test("a refused on-demand mount is tried again at each opening, and each refusal is told", function()
    local f = fake()
    f.failIds.menu = true
    local c = mounts.new(f.api)
    c:define({ id = "menu", title = "the menu", ui = "menu", slot = "context.menu", on_demand = true })
    eq(c:open("menu", {}), nil)
    eq(c:open("menu", {}), nil)
    eq(#toasts(f), 2)
    f.failIds.menu = nil
    eq(c:open("menu", { n = 3 }), "mounted")
    eq(f.live.menu.n, 3)
    eq(c:open("menu", { n = 4 }), "updated")
end)

test("a late closed of a dismissed instance leaves the instance mounted after it alone", function()
    local f = fake()
    local heard: { string } = {}
    local c = mounts.new(f.api)
    c:define({ id = "menu", title = "the menu", ui = "menu", slot = "context.menu", on_demand = true,
        closed = function(reason: string) table.insert(heard, reason) end })
    c:open("menu", { n = 1 })
    local first = f.specs.menu
    -- Tern dismissed the first and has not said so yet: an update of it raises, so the next opening mounts again.
    f.api.update = function() error("unknown mount") end
    c:open("menu", { n = 2 })
    local second = f.specs.menu
    assert(second ~= first)
    first.closed("dismissed", nil, {})
    eq(#heard, 0)
    -- Still live: the next opening updates it rather than mounting a third.
    local updated = false
    f.api.update = function() updated = true end
    c:open("menu", { n = 3 })
    eq(updated, true)
    second.closed("dismissed", nil, {})
    eq(heard[1], "dismissed")
end)

test("an event a dismissed instance sends late is not the live instance's", function()
    local f = fake()
    local heard: { string } = {}
    local c = mounts.new(f.api)
    c:define({ id = "menu", title = "the menu", ui = "menu", slot = "context.menu", on_demand = true,
        event = function(ev: any) table.insert(heard, ev.value) end })
    c:open("menu", {})
    local first = f.specs.menu
    f.api.update = function() error("unknown mount") end
    c:open("menu", {})
    first.event({ ev = "choose", value = "old" }, {})
    f.specs.menu.event({ ev = "choose", value = "new" }, {})
    eq(#heard, 1); eq(heard[1], "new")
end)

test("a mount's mounted hook runs once after each new instance, not on updates nor for an instance gone before it ran", function()
    local f = fake()
    local ran = 0
    local c = mounts.new(f.api)
    local d = widget()
    d.mounted = function() ran += 1 end
    c:define(d)
    -- Another window turned the choice on: this window shows it at its next push that changes what it shows, and reads then.
    f.kv["mounts.worker"] = true
    push(c, snap("one"))
    push(c, snap("two"))
    eq(#f.later, 1)
    f.later[1]({})
    f.later = {}
    eq(ran, 1)
    push(c, snap(nil))
    push(c, snap("three"))
    push(c, snap(nil))
    for _, run in f.later do run({}) end
    eq(ran, 1)
    -- Tern removed the next instance itself before the hook ran.
    f.later = {}
    push(c, snap("four"))
    f.specs.worker.closed("dismissed", nil, {})
    f.live.worker = nil
    eq(#f.later, 1)
    f.later[1]({})
    eq(ran, 1)
end)

test("a closed heard after the controller unmounted the instance is not the next instance's", function()
    local f = fake()
    local heard = 0
    local c = mounts.new(f.api)
    c:define({ id = "menu", title = "the menu", ui = "menu", slot = "context.menu", on_demand = true,
        closed = function() heard += 1 end })
    c:open("menu", {})
    local first = f.specs.menu
    c:close("menu")
    c:open("menu", {})
    first.closed("dismissed", nil, {})
    eq(heard, 0)
end)

test("a mount that asks for a tick is refreshed on the timer while it is mounted, and not after it goes", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget(60000))
    c:toggle("worker")
    push(c, snap("ticking"))
    eq(#f.timers, 1); eq(f.timers[1].ms, 60000)
    f.clock.now = 1060
    f.timers[1].fn()
    eq(f.live.worker.now, 1060)
    eq(#f.timers, 2)
    push(c, snap(nil))
    f.timers[2].fn()
    eq(#f.timers, 2)
    eq(f.live.worker, nil)
end)

test("two receives while a tick is pending arm one timer", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget(60000))
    c:toggle("worker")
    push(c, snap("ticking"))
    push(c, snap("ticking"), "x")
    local live = 0
    for _, t in f.timers do if not t.cancelled then live += 1 end end
    eq(live, 1)
end)

test("an on-demand mount is opened with the model it is given and goes when it closes", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define({ id = "create", title = "the form", ui = "create", slot = "overlay.modal", on_demand = true })
    push(c, snap("box"))
    eq(#f.calls, 0)
    c:open("create", { title = "" })
    eq(f.calls[1], "mount create overlay.modal create")
    c:close("create")
    eq(f.calls[2], "unmount create")
    eq(f.live.create, nil)
end)

test("a mount's closed hook drops it from the controller, so the next refresh mounts it again", function()
    local f = fake()
    local c = mounts.new(f.api)
    local d = widget()
    c:define(d)
    c:toggle("worker")
    push(c, snap("box"))
    c:dismissed("worker")
    f.live.worker = nil
    push(c, snap("box2"))
    eq(f.calls[#f.calls], "mount worker statusbar.widget worker")
end)

-- A mount whose model is the focused folder.
local function folderMount(): mounts.Def
    return {
        id = "side", title = "the side panel", ui = "sidebar", slot = "sidebar.panel", toggle = "mounts.side", follows_focus = true,
        model = function(_state: snapshot.Snapshot, _now: number, view: mounts.View): any?
            return { folder = view.folder }
        end,
    }
end

test("the focused folder reaches the model, and a change of it redraws the mount", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(folderMount())
    c:toggle("side")
    eq(f.live.side.folder, nil)
    c:focus("/a")
    eq(f.live.side.folder, "/a")
    eq(f.calls[#f.calls], "update side")
    local before = #f.calls
    c:focus("/a")
    eq(#f.calls, before)
    c:focus(nil)
    eq(f.live.side.folder, nil)
end)

test("a folder set before the mount is on is what it opens with", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(folderMount())
    c:focus("/b")
    eq(#f.calls, 0)
    c:toggle("side")
    eq(f.live.side.folder, "/b")
end)

test("read gives a command the snapshot last received and the folder the window sees focused", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:focus("/a")
    push(c, { worker = nil, bindings = { folders = { ["/a"] = { project = "alpha" } }, status = "ok" } }, "raw")
    local state, view = c:read()
    eq(view.folder, "/a"); eq(state.bindings ~= nil and state.bindings.folders["/a"].project, "alpha")
end)

test("read before any push gives the copy kept in tern.kv", function()
    local f = fake()
    f.kv[snapshot.KV_KEY] = { v = 1, bindings = { folders = { ["/k"] = { project = "kept" } }, status = "ok" } }
    local c = mounts.new(f.api)
    local state = c:read()
    eq(state.bindings ~= nil and state.bindings.folders["/k"].project, "kept")
end)

-- A snapshot of host `host` with a worker named `name`.
local function hostSnap(host: string?, name: string): snapshot.Snapshot
    local s = snap(name)
    s.host = host
    return s
end

local function followingWidget(): mounts.Def
    local d = widget()
    d.follows_focus = true
    return d
end

-- Tern machine ids of the fake window: panes 1-4 are on machine 10, 5-6 on machine 20, 7 on machine 30.
test("a remote pane that carried no push shows the state a push of a pane of its host named", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 1, false, 10)
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    c:focus("/a", 2, false, 10)
    eq(f.live.worker.name, "alpha")
    -- a pane of another remote host is never shown it
    c:focus("/o", 7, false, 30)
    eq(f.live.worker ~= nil and f.live.worker.name, false)
end)

test("closing the pane that carried the push: its host mate keeps the state while another pane of the host is known, else reads", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 1, false, 10)
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    push(c, hostSnap("A", "alpha"), "ra", 3, false, 10)
    c:focus("/a", 2, false, 10)
    c:forget(1)
    c:refresh()
    eq(f.live.worker.name, "alpha")
    c:forget(3)
    c:refresh()
    eq(f.live.worker ~= nil and f.live.worker.name, false)
end)

test("a pane of the host that opens after the focus and carries the push shows its state on the focused pane", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 2, false, 10)
    eq(f.live.worker ~= nil and f.live.worker.name, false)
    push(c, hostSnap("A", "alpha"), "ra", 3, false, 10)
    eq(f.live.worker.name, "alpha")
end)

test("a pane focused before the push arrives through its host mate draws the push", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 2, false, 10)
    eq(f.live.worker ~= nil and f.live.worker.name, false)
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    eq(f.live.worker.name, "alpha")
end)

test("a repeated push that supplies the machine draws the focused pane's host", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, false)
    c:focus("/a", 2, false, 10)
    eq(f.live.worker ~= nil and f.live.worker.name, false)
    eq(c:repeated("A", "ra", 1, false, 10), true)
    eq(f.live.worker.name, "alpha")
end)

test("a state keyed by a host id outranks an id-less push of a lower pane on the same machine", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap(nil, "stale"), "rs", 1, false, 10)
    push(c, hostSnap("H", "fresh"), "rh", 3, false, 10)
    c:focus("/a", 2, false, 10)
    eq(f.live.worker.name, "fresh")
end)

test("a state with no host id never hides what a later push of its machine brought", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 1, false, 10)
    push(c, hostSnap(nil, "pulled"), "r1", 1, false, 10)
    eq(f.live.worker.name, "pulled")
    push(c, hostSnap(nil, "pushed"), "r3", 3, false, 10)
    eq(f.live.worker.name, "pushed")
    -- another machine's push changes nothing here
    push(c, hostSnap(nil, "other"), "r7", 7, false, 30)
    eq(f.live.worker.name, "pushed")
    push(c, hostSnap("H", "identified"), "rh", 4, false, 10)
    eq(f.live.worker.name, "identified")
end)

test("an id-less state newer than every push with an id from its machine is the one shown", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("H", "old"), "rh", 1, false, 10)
    push(c, hostSnap("H", "old"), "rh", 4, false, 10)
    c:focus("/a", 1, false, 10)
    push(c, hostSnap(nil, "new"), "rn", 1, false, 10)
    eq(f.live.worker.name, "new")
    -- a pane no push named takes it too
    c:focus("/a", 2, false, 10)
    eq(f.live.worker.name, "new")
    eq(c:repeated("H", "rh", 4, false, 10), true)
    eq(f.live.worker.name, "old")
end)

local function ids(...: number): mounts.HostIds
    local out: mounts.HostIds = {}
    for _, id in { ... } do out[id] = true end
    return out
end

test("a reconnecting host that lists no panes keeps its panes' state beside a connected local host", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("B", "bravo"), "rb", 5, false, 20)
    c:focus("/b", 6, false, 20)
    eq(f.live.worker.name, "bravo")
    c:reconcile(ids(1, 20))
    eq(f.live.worker.name, "bravo")
    c:reconcile(ids(1, 20))
    eq(f.live.worker.name, "bravo")
end)

test("a pane recorded without a machine survives a reconcile that lists it nowhere", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("H", "own"), "rh", 7, true)
    c:focus("/a", 7, true)
    eq(f.live.worker.name, "own")
    c:reconcile(ids(1))
    eq(f.live.worker.name, "own")
    -- an own == nil pane with a push of its own
    push(c, hostSnap("N", "nil"), "rn", 8, nil)
    c:focus("/n", 8, nil)
    c:reconcile(ids(1))
    eq(f.live.worker.name, "nil")
end)

test("a connected host whose pane list omits a recorded pane keeps that pane's state", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("B", "bravo"), "rb", 5, false, 20)
    c:focus("/b", 5, false, 20)
    c:reconcile(ids(1, 20))
    eq(f.live.worker.name, "bravo")
    c:reconcile(ids(1, 20))
    eq(f.live.worker.name, "bravo")
end)

test("reconcile forgets the panes of a host absent from the list and leaves other hosts alone", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    push(c, hostSnap("B", "bravo"), "rb", 5, false, 20)
    push(c, hostSnap("C", "charlie"), "rc", 9, false, 30)
    c:reconcile(ids(20, 30))
    c:focus("/a", 2, false, 10)
    eq(f.live.worker ~= nil and f.live.worker.name, false)
    c:focus("/b", 5, false, 20)
    eq(f.live.worker.name, "bravo")
    c:focus("/c", 9, false, 30)
    eq(f.live.worker.name, "charlie")
end)

test("a pane of unknown ownership shows the host its push named", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    push(c, hostSnap("B", "bravo"), "rb", 5, false, 20)
    c:focus("/b", 5, nil)
    eq(f.live.worker.name, "bravo")
end)

test("a reconcile that removes the shown host's source redraws the focused mount", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    c:focus("/a", 1, false, 10)
    eq(f.live.worker.name, "alpha")
    c:reconcile(ids(20))
    eq(f.live.worker ~= nil and f.live.worker.name, false)
    eq(c:shown_host(), nil)
end)

test("a redraw that no push or focus drove keeps the host state of a pane that carried none", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    c:focus("/a", 2, false, 10)
    eq(f.live.worker.name, "alpha")
    -- a pane of no interest closes, a timer or the sidebar's own refresh redraws
    c:forget(9)
    c:refresh()
    eq(f.live.worker.name, "alpha")
    c:toggle("worker")
    c:toggle("worker")
    eq(f.live.worker.name, "alpha")
end)

test("two remote hosts' panes never show each other's state", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, false, 10)
    push(c, hostSnap("B", "bravo"), "rb", 5, false, 20)
    c:focus("/a", 2, false, 10)
    eq(f.live.worker.name, "alpha")
    c:focus("/b", 6, false, 20)
    eq(f.live.worker.name, "bravo")
    c:forget(1)
    c:focus("/a", 2, false, 10)
    eq(f.live.worker ~= nil and f.live.worker.name, false)
end)

test("two hosts' states are kept apart: the mount shows the focused pane's host and follows focus between them", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 1, true)
    push(c, hostSnap("A", "alpha"), "ra", 1, true)
    push(c, hostSnap("B", "bravo"), "rb", 2, false)
    eq(f.live.worker.name, "alpha")
    c:focus("/b", 2, false)
    eq(f.live.worker.name, "bravo")
    c:focus("/a", 1, true)
    eq(f.live.worker.name, "alpha")
    -- a push of the other host changes nothing on screen while the pane of this host is focused, but is kept
    push(c, hostSnap("B", "bravo2"), "rb2", 2, false)
    eq(f.live.worker.name, "alpha")
    c:focus("/b", 2, false)
    eq(f.live.worker.name, "bravo2")
end)

test("the tern.kv copy seeds the window machine's own host only, never the host of a remote pane", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, host = "A", worker = { executor = "seeded", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:focus("/r", 7, false)
    c:start()
    eq(f.live.worker, nil)
    c:focus("/a", 1, true)
    eq(f.live.worker.name, "seeded")
    c:focus("/r", 7, false)
    eq(f.live.worker, nil)
    push(c, hostSnap("B", "remote"), "rb", 7, false)
    eq(f.live.worker.name, "remote")
end)

test("a window with no tern.kv copy fills in from the next push of its own host", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:focus("/a", 1, true)
    c:start()
    eq(f.live.worker, nil)
    push(c, hostSnap("A", "alpha"), "ra", 2, true)
    eq(f.live.worker.name, "alpha")
end)

test("a payload identical to the last of the same host is skipped, one of another host is not", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    c:focus("/a", 1, true)
    push(c, hostSnap("A", "alpha"), "same", 1, true)
    local before = #f.calls
    push(c, hostSnap("A", "alpha"), "same", 3, true)
    eq(#f.calls, before)
    push(c, hostSnap("B", "bravo"), "same", 2, false)
    c:focus("/b", 2, false)
    eq(f.live.worker.name, "bravo")
end)

test("a push that names the focused pane's host shows it at once, though its text was seen from another pane", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("B", "bravo"), "rb", 2, false)
    c:focus("/b", 3, false)
    eq(f.live.worker, nil)
    push(c, hostSnap("B", "bravo"), "rb", 3, false)
    eq(f.live.worker.name, "bravo")
end)

test("a repeat of a key's last text is placed without a decode: the pane takes the host", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(widget())
    f.kv["mounts.worker"] = true
    c:receive({ host = "a", worker = snap("one").worker }, "text-a", 1, false, "a")
    c:receive({ host = "b", worker = snap("two").worker }, "text-b", 2, false, "b")
    c:focus("/x", 3, false)
    eq(c:repeated("b", "text-b", 3, false), true)
    eq(f.live.worker.name, "two")
    eq(c:repeated("a", "text-a", 3, false), true)
    eq(f.live.worker.name, "one")
    -- the same text under another key, or text that key has not had, is not a repeat
    eq(c:repeated("b", "text-a", 3, false), false)
    eq(c:repeated("c", "text-a", 3, false), false)
    eq(c:repeated(nil, "text-a", 3, false), false)
end)

test("two panes of hosts that send no id and the same text never share a state: forgetting one leaves the other", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap(nil, "x"), "same", 1, false)
    eq(c:repeated(nil, "same", 2, false), false)
    push(c, hostSnap(nil, "x"), "same", 2, false)
    c:forget(1)
    c:focus("/b", 2, false)
    eq(f.live.worker ~= nil and f.live.worker.name, "x")
    -- the same pane sending the same text again is a repeat
    eq(c:repeated(nil, "same", 2, false), true)
end)

test("two outdated hosts with identical text stay apart, and neither shows as the own host", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap(nil, "one"), "same", 1, false)
    push(c, hostSnap(nil, "two"), "same", 2, false)
    c:focus("/a", 1, false)
    eq(f.live.worker.name, "one")
    c:focus("/b", 2, false)
    eq(f.live.worker.name, "two")
    -- a pane of the window machine's own host, which has pushed nothing, is not shown either of them
    c:focus("/own", 9, true)
    eq(f.live.worker, nil)
    eq(c:repeated(nil, "same", 9, true), false)
    c:forget(1)
    c:focus("/b", 2, false)
    eq(f.live.worker.name, "two")
end)

test("a push with an id takes away its pane's id-less state only; later pushes of that pane, with or without an id, are kept apart", function()
    local f = fake()
    f.kv["mounts.worker"] = true
    f.kv[snapshot.KV_KEY] = { v = 1, worker = { executor = "old", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:focus("/a", 1, true)
    c:start()
    eq(f.live.worker.name, "old")
    push(c, hostSnap("A", "alpha"), "ra", 1, true)
    eq(f.live.worker.name, "alpha")
    -- the seed is gone: a pane whose host the window cannot tell is not shown the old copy, and two states no longer hide the mount
    c:focus("/x", 9, nil)
    eq(f.live.worker.name, "alpha")
    -- another pane's id-less state is not taken away by pane 5's id
    push(c, hostSnap(nil, "other"), "ro", 6, false)
    push(c, hostSnap(nil, "idless"), "ri", 5, false)
    c:focus("/r", 5, false)
    eq(f.live.worker.name, "idless")
    push(c, hostSnap("R", "real"), "rr", 5, false)
    eq(f.live.worker.name, "real")
    c:focus("/o", 6, false)
    eq(f.live.worker.name, "other")
    -- an id-less push after it is the pane's last word and leaves the host's with the id as it was
    c:focus("/r", 5, false)
    push(c, hostSnap(nil, "late"), "rl", 5, false)
    eq(f.live.worker.name, "late")
    eq(c:repeated("R", "rr", 5, false), true)
    eq(f.live.worker.name, "real")
end)

test("a push with no id never replaces the state of a host with one", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, true)
    push(c, hostSnap(nil, "stray"), "rs", 2, true)
    c:focus("/c", 3, true)
    eq(f.live.worker.name, "alpha")
end)

test("the own host's state is this machine's while a pane of another host is focused", function()
    local f = fake()
    local c = mounts.new(f.api)
    local own = hostSnap("A", "alpha")
    own.agents = { ["block:7"] = "agent-prompts/prompt-a.md" }
    local other = hostSnap("B", "bravo")
    other.agents = { ["block:7"] = "agent-prompts/prompt-b.md" }
    push(c, own, "ra", 1, true)
    push(c, other, "rb", 2, false)
    c:focus("/b", 2, false)
    local focused = c:read()
    eq(focused.host, "B")
    eq(c:own().agents, own.agents)
end)

test("a pane that is gone is forgotten", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:define(followingWidget())
    c:toggle("worker")
    push(c, hostSnap("A", "alpha"), "ra", 1, true)
    push(c, hostSnap("B", "bravo"), "rb", 2, false)
    c:focus("/b", 2, false)
    eq(f.live.worker.name, "bravo")
    c:forget(2)
    c:focus("/b", 2, false)
    c:focus("/x", 2, false)
    eq(f.live.worker, nil)
end)


test("a pane's push is read by the Api's handler from a later run, and forgetting the pane drops it first", function()
    local f = fake()
    local c = mounts.new(f.api)
    c:push(1, "u1")
    c:push(2, "u2")
    eq(#f.pushed, 0)
    c:forget(1)
    for _, run in f.later do run("cx") end
    eq(#f.pushed, 1)
    eq(f.pushed[1], "2:u2")
end)

harness.finish()
