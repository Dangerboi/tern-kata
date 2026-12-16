--!strict

-- Tests of the window half's reading of one state push, on the real controller and snapshot codec, outside Tern: `luau test/pushread_test.luau`.

local mounts = require("../mounts")
local pushread = require("../pushread")
local snapshot = require("../snapshot")
local codec = require("./jsoncodec")
local harness = require("./harness")

local test = harness.test
local json = codec.json

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

type Rig = {
    controller: mounts.Controller,
    env: pushread.Env,
    shown: { [string]: any },
    migrations: number,
    own: { [number]: boolean },
    decodes: number,
}

local function rig(): Rig
    local r: Rig = { controller = nil :: any, env = nil :: any, shown = {}, migrations = 0, own = {}, decodes = 0 }
    r.controller = mounts.new({
        mount = function(id: string, spec: any) r.shown[id] = spec.model end,
        update = function(id: string, model: any) r.shown[id] = model end,
        unmount = function(id: string): boolean r.shown[id] = nil; return true end,
        kv = { get = function(key: string): any return if key == "mounts.worker" then true else nil end, set = function() end },
        now = function(): number return 0 end,
        timer = function(_ms: number, _fn: () -> ()): { cancel: (any) -> () } return { cancel = function() end } end,
        log = function() end,
        later = function() end,
        mates = function(): { number }? return nil end,
        read_push = function(c: mounts.Controller, pane: number, url: string, cx: any, mayDecode: boolean): string
            return pushread.read(c, r.env, pane, url, cx, mayDecode)
        end,
    })
    r.controller:define({
        id = "worker", title = "the worker widget", ui = "worker", slot = "statusbar.widget", toggle = "mounts.worker", follows_focus = true,
        model = function(state: snapshot.Snapshot): any? return if state.worker ~= nil then { name = state.worker.executor } else nil end,
    })
    r.env = {
        json = {
            encode = json.encode,
            decode = function(text: string): any
                r.decodes += 1
                return json.decode(text)
            end,
        },
        own = function(_cx: any, pane: number): boolean? return r.own[pane] end,
        migrate = function(_cx: any) r.migrations += 1 end,
        received = function(_cx: any, _snap: snapshot.Snapshot, _key: string) end,
    }
    return r
end

local function url(host: string?, executor: string): string
    local snap: snapshot.Snapshot = { host = host, worker = { executor = executor, pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }
    return snapshot.encode(snap, json)
end

local function read(r: Rig, pane: number, u: string, mayDecode: boolean?): string
    return pushread.read(r.controller, r.env, pane, u, "cx", mayDecode ~= false)
end

test("a repeat of a key's text is placed with no decode, and the migration is asked on both paths", function()
    local r = rig()
    local u = url("A", "alpha")
    eq(read(r, 1, u), "decoded")
    eq(r.decodes, 1)
    eq(read(r, 2, u), "placed")
    eq(r.decodes, 1)
    eq(r.migrations, 2)
    r.controller:focus("/b", 2, false)
    eq(r.shown.worker.name, "alpha")
end)

test("a push that needs a decode the tick may not do is deferred, and asks nothing", function()
    local r = rig()
    eq(read(r, 1, url("A", "alpha"), false), "deferred")
    eq(r.decodes, 0)
    eq(r.migrations, 0)
end)

test("two panes of hosts without an id that send the same text each decode their own state", function()
    local r = rig()
    local u = url(nil, "x")
    eq(read(r, 1, u), "decoded")
    eq(read(r, 2, u), "decoded")
    eq(r.decodes, 2)
    r.controller:forget(1)
    r.controller:focus("/b", 2, false)
    eq(r.shown.worker.name, "x")
    -- the same pane repeating its text is placed
    eq(read(r, 2, u), "placed")
end)

test("the id in the url keys a push even when its payload has no id, and a push without one is keyed by its pane", function()
    local r = rig()
    local named = snapshot.url(json.encode(snapshot.cut({ worker = { executor = "one", pid = 1, running = 0, capacity = 0, inUse = 0, held = {}, heldMore = 0 } }, json)), "H")
    eq(read(r, 1, named), "decoded")
    eq(read(r, 2, named), "placed")
    eq(read(r, 3, url(nil, "one")), "decoded")
end)

test("a url with no payload or a version the reader does not know is read as decoded and changes nothing", function()
    local r = rig()
    eq(read(r, 1, "tern-kata:state?v=1&h=A"), "decoded")
    eq(read(r, 1, "tern-kata:state?v=9&h=A&d=%7B%7D"), "decoded")
    r.controller:focus("/a", 1, false)
    eq(r.shown.worker, nil)
end)

harness.finish()
