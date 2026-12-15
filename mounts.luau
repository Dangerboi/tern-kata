--!strict

-- The window mount controller: it mounts and unmounts the plugin's `[ui.<name>]` bundles in Tern's window slots, keeps each
-- toggle in `tern.kv`, holds the snapshot the Host state push last delivered (snapshot.luau), and builds every mount's model from
-- it. It touches Tern only through the `Api` it is given, so its rules are tested by `luau test/mounts_test.luau`; window.luau
-- gives it the real one.
--
-- A mount is one `Def`, registered with `define`, in a module of its own that returns the Def (workermount.luau, say) beside its
-- model builder and its bundle. A Def says where its bundle goes (`ui`, `slot`) and how it comes and goes:
--   - the default: wanted while `model(state, now)` is not nil (and, with a `toggle`, while the user's choice in `tern.kv` is on);
--     the controller mounts it, hands it a new model on each snapshot and unmounts it when it is no longer wanted;
--   - `on_demand`: only a command opens it, with the model the command built (`open`), until `close` or the user dismisses it.
-- A Def that sets `follows_focus` also reads the window's `View` (the focused pane's folder) and is drawn again when it changes.
-- A Def's `tick` asks for the model again after that many ms while it is mounted, for what the clock changes (ages).
-- A snapshot grows by sections (snapshot.luau), and each mount reads the sections it needs from `state`; nothing here knows them.

local snapshot = require("./snapshot")
local focusproject = require("./focusproject")

local M = {}

export type Api = {
    mount: (id: string, spec: any) -> (),
    update: (id: string, model: any) -> (),
    unmount: (id: string) -> boolean,
    kv: { get: (key: string) -> any, set: (key: string, value: any) -> () },
    -- Unix seconds.
    now: () -> number,
    timer: (ms: number, fn: () -> ()) -> { cancel: (any) -> () },
    log: (text: string) -> (),
}

-- What the window knows that the host's snapshot does not: the folder of the focused pane, nil when there is none.
export type View = { folder: string? }

export type Def = {
    id: string,
    -- The `[ui.<name>]` entry of plugin.toml, and the window slot it goes in.
    ui: string,
    slot: string,
    -- The `tern.kv` key of the user's choice; the mount shows only while it is on. nil: no choice to make.
    toggle: string?,
    on_demand: boolean?,
    -- Whether `model` reads the View: the mount is drawn again when the focused folder changes.
    follows_focus: boolean?,
    -- The model for the snapshot at `now`; nil takes the mount away.
    model: ((state: snapshot.Snapshot, now: number, view: View) -> any?)?,
    -- Ms until the model is built again, for a mount that shows the clock; nil for none.
    tick: ((state: snapshot.Snapshot) -> number?)?,
    -- What the bundle sends, and why Tern removed it by itself ("dismissed", "failed"), as `tern.ui.mount` hears them.
    event: ((ev: any, cx: any) -> ())?,
    closed: ((reason: string, err: string?, cx: any) -> ())?,
}

export type Controller = {
    define: (self: Controller, def: Def) -> (),
    start: (self: Controller) -> (),
    receive: (self: Controller, snap: snapshot.Snapshot, raw: string?) -> (),
    enabled: (self: Controller, id: string) -> boolean,
    toggle: (self: Controller, id: string) -> boolean,
    open: (self: Controller, id: string, model: any) -> (),
    close: (self: Controller, id: string) -> (),
    dismissed: (self: Controller, id: string) -> (),
    refresh: (self: Controller) -> (),
    focus: (self: Controller, folder: string?) -> (),
    project: (self: Controller) -> focusproject.Focus,
    _view: View,
    _api: Api,
    _defs: { Def },
    _by_id: { [string]: Def },
    _state: snapshot.Snapshot,
    _loaded: boolean,
    _raw: string?,
    _mounted: { [string]: boolean },
    _timers: { [string]: { cancel: (any) -> () } },
    _broken: boolean,
}

local Controller = {}
Controller.__index = Controller

function M.new(api: Api): Controller
    local self: Controller = setmetatable({
        _api = api, _defs = {}, _by_id = {}, _state = {}, _view = { folder = nil }, _loaded = false, _raw = nil, _mounted = {}, _timers = {}, _broken = false,
    }, Controller) :: any
    return self
end

function Controller.define(self: Controller, def: Def)
    table.insert(self._defs, def)
    self._by_id[def.id] = def
end

function Controller.enabled(self: Controller, id: string): boolean
    local def = self._by_id[id]
    if def == nil then return false end
    return def.toggle == nil or self._api.kv.get(def.toggle) == true
end

local function stopTimer(self: Controller, id: string)
    local handle = self._timers[id]
    if handle == nil then return end
    self._timers[id] = nil
    handle:cancel()
end

local function spec(self: Controller, def: Def, model: any): any
    return {
        ui = def.ui, slot = def.slot, model = model, event = def.event,
        closed = function(reason: string, err: string?, cx: any)
            self:dismissed(def.id)
            if def.closed ~= nil then def.closed(reason, err, cx) end
        end,
    }
end

-- Mounts a mount, or hands the live one its model. A Tern without window mounts raises on the first: it is logged once and the
-- controller stops trying, so the rest of the window half keeps working.
local function show(self: Controller, def: Def, model: any)
    if self._broken then return end
    if self._mounted[def.id] then
        local ok, err = pcall(function() self._api.update(def.id, model) end)
        if ok then return end
        self._mounted[def.id] = nil
        self._api.log("tern-kata: could not update the " .. def.id .. " mount (" .. tostring(err) .. "); mounting it again")
    end
    local ok, err = pcall(function() self._api.mount(def.id, spec(self, def, model)) end)
    if ok then
        self._mounted[def.id] = true
        return
    end
    self._broken = true
    self._api.log("tern-kata: this Tern cannot mount the plugin's UI, so the " .. def.id .. " mount is off: " .. tostring(err))
end

local function hide(self: Controller, def: Def)
    stopTimer(self, def.id)
    if not self._mounted[def.id] then return end
    self._mounted[def.id] = nil
    pcall(function() self._api.unmount(def.id) end)
end

local function refreshOne(self: Controller, def: Def)
    local model: any? = nil
    if self:enabled(def.id) and def.model ~= nil then model = def.model(self._state, self._api.now(), self._view) end
    if model == nil then return hide(self, def) end
    show(self, def, model)
    local ms = if def.tick ~= nil then def.tick(self._state) else nil
    if ms == nil then return stopTimer(self, def.id) end
    if self._timers[def.id] ~= nil then return end
    self._timers[def.id] = self._api.timer(ms, function()
        self._timers[def.id] = nil
        refreshOne(self, def)
    end)
end

function Controller.refresh(self: Controller)
    for _, def in self._defs do
        if not def.on_demand then refreshOne(self, def) end
    end
end

-- The copy of the snapshot in `tern.kv`, read once, so a window has something to show before the first push.
local function load(self: Controller)
    if self._loaded then return end
    self._loaded = true
    local ok, stored = pcall(self._api.kv.get, snapshot.KV_KEY)
    local snap = if ok then snapshot.read(stored) else nil
    if snap ~= nil then self._state = snap end
end

-- Window start, and the load of a reloaded plugin (a reload drops every mount and runs the file again without window_start).
function Controller.start(self: Controller)
    load(self)
    self:refresh()
end

-- The folder of the focused pane, as the window sees it: the mounts that follow focus are drawn for it.
function Controller.focus(self: Controller, folder: string?)
    if self._view.folder == folder then return end
    self._view = { folder = folder }
    load(self)
    for _, def in self._defs do
        if def.follows_focus and not def.on_demand then refreshOne(self, def) end
    end
end

-- What is known of the focused folder's Project and its ready Issues (focusproject.luau): for a command that asks, with no mount.
function Controller.project(self: Controller): focusproject.Focus
    load(self)
    return focusproject.of(self._state, self._view.folder)
end

-- A snapshot from the push, and the raw text it came as: the same text as the last is ignored, since the host sends it once per window
-- it keeps a context for.
function Controller.receive(self: Controller, snap: snapshot.Snapshot, raw: string?)
    if raw ~= nil and raw == self._raw then return end
    self._raw = raw
    self._loaded = true
    self._state = snap
    self:refresh()
end

-- Flips a mount's toggle, remembered in `tern.kv`; returns whether it is on now.
function Controller.toggle(self: Controller, id: string): boolean
    local def = self._by_id[id]
    if def == nil or def.toggle == nil then return false end
    local on = not self:enabled(id)
    self._api.kv.set(def.toggle, if on then true else nil)
    load(self)
    refreshOne(self, def)
    return on
end

function Controller.open(self: Controller, id: string, model: any)
    local def = self._by_id[id]
    if def == nil then return end
    show(self, def, model)
end

function Controller.close(self: Controller, id: string)
    local def = self._by_id[id]
    if def ~= nil then hide(self, def) end
end

-- Tern removed the mount itself (Escape, a press outside, a fault): it is no longer there to update.
function Controller.dismissed(self: Controller, id: string)
    stopTimer(self, id)
    self._mounted[id] = nil
end

return M
