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
-- A window can show panes of several hosts, each with its own host half pushing its own state. The controller keeps one state per host (the
-- snapshot's `host`) and draws every mount from the state of the focused pane's host. It learns a pane's host from the push: the url is
-- opened on the context of a pane of that host, and the link route says which pane it came in. A pane no push has named yet is the
-- window machine's own host's when the window says so (`View.own`), whose last state `tern.kv` seeds at load; a pane of another host
-- shows nothing until its host pushes. A window that cannot tell (`own` nil) falls back to the one host it has heard from.

local snapshot = require("./snapshot")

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

-- What the window knows that the host's snapshot does not: the focused pane and its folder (nil when there is none), and whether that
-- pane is on the window machine's own host (nil: not known).
export type View = { folder: string?, pane: number?, own: boolean? }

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
    receive: (self: Controller, snap: snapshot.Snapshot, raw: string?, pane: number?, own: boolean?) -> (),
    enabled: (self: Controller, id: string) -> boolean,
    toggle: (self: Controller, id: string) -> boolean,
    open: (self: Controller, id: string, model: any) -> (),
    close: (self: Controller, id: string) -> (),
    dismissed: (self: Controller, id: string) -> (),
    refresh: (self: Controller) -> (),
    focus: (self: Controller, folder: string?, pane: number?, own: boolean?) -> (),
    forget: (self: Controller, pane: number) -> (),
    hostOfRaw: (self: Controller, raw: string) -> string?,
    attach: (self: Controller, host: string, pane: number, own: boolean?) -> (),
    read: (self: Controller) -> (snapshot.Snapshot, View),
    _view: View,
    _api: Api,
    _defs: { Def },
    _by_id: { [string]: Def },
    _states: { [string]: snapshot.Snapshot },
    _raws: { [string]: string },
    _pane_host: { [number]: string },
    _own_host: string?,
    _loaded: boolean,
    _mounted: { [string]: boolean },
    _timers: { [string]: { cancel: (any) -> () } },
    _broken: boolean,
}

local Controller = {}
Controller.__index = Controller

function M.new(api: Api): Controller
    local self: Controller = setmetatable({
        _api = api, _defs = {}, _by_id = {}, _states = {}, _raws = {}, _pane_host = {}, _own_host = nil, _view = { folder = nil, pane = nil, own = nil },
        _loaded = false, _mounted = {}, _timers = {}, _broken = false,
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

-- A host's states are kept by its id. A push with no id (a host plugin before ids, or a host that could not read its own) must not
-- be taken for another host's: the own host's is kept under "" (what the tern.kv copy of a host before ids seeds too), and that of a
-- pane of any other host under the pane's own key, so two hosts without ids never share a state.
local function paneKey(pane: number): string
    return "?" .. tostring(pane)
end

local function idless(key: string): boolean
    return key == "" or key:sub(1, 1) == "?"
end

-- The key of the state a push holds.
local function keyOf(host: string?, pane: number?, own: boolean?): string
    if host ~= nil then return host end
    if own == true or pane == nil then return "" end
    return paneKey(pane)
end

-- A push with an id arrived for `pane`: the state that pane sent without one, and the own host's when the pane is its own, were
-- of this same host and are gone.
local function dropIdless(self: Controller, pane: number?, own: boolean?)
    if pane ~= nil then
        local key = paneKey(pane)
        self._states[key], self._raws[key] = nil, nil
    end
    if own == true then self._states[""], self._raws[""] = nil, nil end
end

-- The host whose state the focused pane shows: the host a push named for the pane, else the own host for a pane of the window machine,
-- else (a window that cannot tell) the one host heard from. nil: no state is known for it.
local function shownHost(self: Controller): string?
    local pane = self._view.pane
    local named = if pane ~= nil then self._pane_host[pane] else nil
    if named ~= nil then return named end
    if self._view.own == true then return self._own_host end
    if self._view.own == nil then
        local only: string? = nil
        for host in self._states do
            if only ~= nil then return nil end
            only = host
        end
        return only
    end
    return nil
end

local function shownState(self: Controller): snapshot.Snapshot
    local host = shownHost(self)
    return if host ~= nil then self._states[host] or {} else {}
end

local function refreshOne(self: Controller, def: Def)
    local model: any? = nil
    if self:enabled(def.id) and def.model ~= nil then model = def.model(shownState(self), self._api.now(), self._view) end
    if model == nil then return hide(self, def) end
    show(self, def, model)
    local ms = if def.tick ~= nil then def.tick(shownState(self)) else nil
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
    if snap == nil then return end
    -- The copy is this machine's own host's: the host half writes it on the machine it runs on.
    local host = snap.host or ""
    if self._states[host] == nil then self._states[host] = snap end
    if self._own_host == nil then self._own_host = host end
end

-- Window start, and the load of a reloaded plugin (a reload drops every mount and runs the file again without window_start).
function Controller.start(self: Controller)
    load(self)
    self:refresh()
end

-- The focused pane, its folder and whether it is on the window machine's own host, as the window sees them: the mounts that follow
-- focus are drawn for them, from the state of the pane's host.
function Controller.focus(self: Controller, folder: string?, pane: number?, own: boolean?)
    load(self)
    local before = shownHost(self)
    local view = self._view
    self._view = { folder = folder, pane = pane, own = own }
    if view.folder == folder and before == shownHost(self) then return end
    for _, def in self._defs do
        if def.follows_focus and not def.on_demand then refreshOne(self, def) end
    end
end

-- A pane is gone: what a push said of its host goes with it, and the state it alone sent without an id.
function Controller.forget(self: Controller, pane: number)
    self._pane_host[pane] = nil
    local key = paneKey(pane)
    self._states[key], self._raws[key] = nil, nil
end

-- What a command that is no mount asks focusproject.of: the snapshot of the focused pane's host as last received and the folder the
-- window sees focused.
function Controller.read(self: Controller): (snapshot.Snapshot, View)
    load(self)
    return shownState(self), self._view
end

-- A snapshot from the push, the raw text it came as, the pane whose context carried it (so the pane's host is known) and whether that
-- pane is on the window machine's own host. The same text as the last of the same host is ignored, since the host sends it at every
-- event of every pane it keeps a context for; only what it tells of the pane's host can still change what is shown.
function Controller.receive(self: Controller, snap: snapshot.Snapshot, raw: string?, pane: number?, own: boolean?)
    load(self)
    local host = keyOf(snap.host, pane, own)
    if snap.host == nil and pane ~= nil then
        -- A push with no id from a pane a push with one has named is a stale one of that host: it changes nothing.
        local named = self._pane_host[pane]
        if named ~= nil and not idless(named) then return end
    end
    local before = shownHost(self)
    if snap.host ~= nil then dropIdless(self, pane, own) end
    if pane ~= nil then self._pane_host[pane] = host end
    -- The own host's id is never replaced by "no id".
    if own == true and (snap.host ~= nil or self._own_host == nil or idless(self._own_host)) then self._own_host = host end
    local same = raw ~= nil and raw == self._raws[host]
    if same and before == shownHost(self) then return end
    if raw ~= nil then self._raws[host] = raw end
    self._states[host] = snap
    self:refresh()
end

-- The host whose state was last received as exactly this raw text, or nil: a push of that text needs no decoding, only `attach`.
function Controller.hostOfRaw(self: Controller, raw: string): string?
    for host, seen in self._raws do
        if seen == raw then return host end
    end
    return nil
end

-- What `receive` does with a push whose raw text `hostOfRaw` named: the pane is of that host (and its host the own one when `own`), and
-- the mounts are drawn again when that changes which host is shown.
function Controller.attach(self: Controller, host: string, pane: number, own: boolean?)
    local before = shownHost(self)
    if not idless(host) then dropIdless(self, pane, own) end
    self._pane_host[pane] = host
    if own == true and (not idless(host) or self._own_host == nil or idless(self._own_host)) then self._own_host = host end
    if before ~= shownHost(self) then self:refresh() end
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
