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
-- A mount Tern refuses to make, or whose bundle fails once made, is logged and told in a toast, and the others keep working. Tern's
-- refusal (`mount` raises) is the same in every window: a toggled mount has its toggle turned off, so it stays off across restarts until
-- the user turns it on again. A bundle's failure may be this window's data only: the mount is off in this window, until the window starts
-- again or its toggle (the shared choice) turns it off in every window and again on to try it. An on-demand mount is tried again at its
-- next opening. An instance of a mount is one `tern.ui.mount`:
-- its `closed` and its events are heard only while it is the live instance, so a late one of an instance Tern already dismissed (heard
-- after the next was mounted) leaves the next alone.
-- A snapshot grows by sections (snapshot.luau), and each mount reads the sections it needs from `state`; nothing here knows them.
-- A window can show panes of several hosts, each with its own host half pushing its own state. The controller keeps one state per key
-- and draws every mount from the state of the focused pane's host. A push's key is the host id its url names outside the payload
-- (snapshot.luau), or `?<pane>` for a push that names none, so hosts that send no id never share a state. It learns a pane's host
-- from the push: the url is opened on the context of a pane of that host, and the link route says which pane it came in. A pane no
-- push has named yet is the window machine's own host's when the window says so (`View.own`), whose last state `tern.kv` seeds at
-- load; a pane of another host shows nothing until its host pushes or answers (statepull.luau). A window that cannot tell (`own` nil) falls back to the one
-- host it has heard from.

local snapshot = require("./snapshot")
local pushqueue = require("./pushqueue")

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
    -- Runs a function once soon, outside the caller's budget, with the context Tern gives it (`tern.timer(1, run)`).
    later: (run: (cx: any) -> ()) -> (),
    -- Has Tern draw the tab bar again (`tern.chrome.refresh`), and the widget bar with it.
    redraw: () -> (),
    -- Reads one state push of `pane` (pushread.luau) and says what it cost: "decoded", "placed" or "deferred" (pushqueue.luau).
    read_push: (controller: Controller, pane: number, url: string, cx: any, may_decode: boolean) -> string,
}

-- What the window knows that the host's snapshot does not: the focused pane and its folder (nil when there is none), whether that
-- pane is on the window machine's own host (nil: not known), and the id Tern gives the machine the pane is on (`machine`; nil: not known).
export type View = { folder: string?, pane: number?, own: boolean?, machine: number? }

-- What showing a mount did: handed the live instance its model, or mounted a new one (the last was gone, or there was none). nil:
-- Tern refused it.
export type Shown = "updated" | "mounted"

export type Def = {
    id: string,
    -- What the user calls it, in the toast when it cannot be made: "the worker widget".
    title: string,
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
    -- Runs soon after a new instance is mounted (whichever window's act or push showed it), with the window's context, while that
    -- instance is still the live one: for what the mount reads only while it shows.
    mounted: ((cx: any) -> ())?,
}

-- The Tern machine ids of the hosts the window lists, read in one live call.
export type HostIds = { [number]: true }

export type Controller = {
    define: (self: Controller, def: Def) -> (),
    own: (self: Controller) -> snapshot.Snapshot,
    start: (self: Controller) -> (),
    receive: (self: Controller, snap: snapshot.Snapshot, raw: string?, pane: number?, own: boolean?, host: string?, machine: number?) -> (),
    unread: (self: Controller, host: string?, pane: number) -> (),
    repeated: (self: Controller, host: string?, raw: string, pane: number, own: boolean?, machine: number?) -> boolean,
    enabled: (self: Controller, id: string) -> boolean,
    wanted: (self: Controller, id: string) -> boolean,
    toggle: (self: Controller, id: string) -> boolean,
    open: (self: Controller, id: string, model: any, fresh: (() -> any)?) -> Shown?,
    close: (self: Controller, id: string) -> (),
    dismissed: (self: Controller, id: string) -> (),
    refresh: (self: Controller) -> (),
    focus: (self: Controller, folder: string?, pane: number?, own: boolean?, machine: number?) -> (),
    forget: (self: Controller, pane: number) -> (),
    reconcile: (self: Controller, hosts: HostIds) -> (),
    push: (self: Controller, pane: number, url: string) -> (),
    read: (self: Controller) -> (snapshot.Snapshot, View),
    shown_host: (self: Controller) -> string?,
    _view: View,
    _api: Api,
    _defs: { Def },
    _by_id: { [string]: Def },
    _states: { [string]: snapshot.Snapshot },
    _raws: { [string]: string },
    _pane_host: { [number]: string },
    -- The machine id Tern gave each pane a push came from, as its window said when the push was read.
    _pane_machine: { [number]: number },
    -- When each pane was last placed, as a count of placings.
    _pane_seq: { [number]: number },
    _seq: number,
    _own_host: string?,
    _loaded: boolean,
    _mounted: { [string]: boolean },
    _timers: { [string]: { cancel: (any) -> () } },
    -- The toggled mounts whose bundle failed in this window, off here until their toggle is used (which turns them off, then on).
    _failed: { [string]: boolean },
    -- Each toggle as last read, for a read that fails.
    _toggled: { [string]: boolean },
    -- A toggle could not be read since the mounts were last drawn: a push draws them again, a repeated one too, once _retry_at is there.
    _unread: boolean,
    -- When the store is next read again for a read of it that failed: a failed read can hold up the window for a second.
    _retry_at: number,
    -- The number of each mount's live (or last) instance; a `closed` or an event of an earlier one is ignored.
    _instance: { [string]: number },
    _pushes: pushqueue.Queue,
}

local Controller = {}
Controller.__index = Controller

function M.new(api: Api): Controller
    local self: Controller = setmetatable({
        _api = api, _defs = {}, _by_id = {}, _states = {}, _raws = {}, _pane_host = {}, _pane_machine = {}, _pane_seq = {}, _seq = 0, _own_host = nil, _view = { folder = nil, pane = nil, own = nil, machine = nil },
        _loaded = false, _mounted = {}, _timers = {}, _failed = {}, _toggled = {}, _unread = false, _retry_at = 0, _instance = {}, _pushes = nil :: any,
    }, Controller) :: any
    -- The state pushes the link route receives wait here for a timer to read them; forget drops a closed pane's.
    self._pushes = pushqueue.new(function(pane: number, url: string, cx: any, may_decode: boolean, again: boolean): string
        -- A stopped read may have noted the text as received without drawing it.
        if again then self:unread(snapshot.hostOf(url), pane) end
        return api.read_push(self, pane, url, cx, may_decode)
    end, api.later, api.log)
    return self
end

function Controller.define(self: Controller, def: Def)
    table.insert(self._defs, def)
    self._by_id[def.id] = def
end

local function readFailed(self: Controller)
    self._retry_at = self._api.now() + 10
end

local function redrawDue(self: Controller): boolean
    return self._unread and self._api.now() >= self._retry_at
end

function Controller.enabled(self: Controller, id: string): boolean
    local def = self._by_id[id]
    if def == nil then return false end
    if def.toggle == nil then return true end
    -- Tern raises when the store cannot be read, or not within a second.
    local ok, value = pcall(self._api.kv.get, def.toggle)
    if ok then
        self._toggled[id] = value == true
    else
        self._unread = true
        readFailed(self)
    end
    return self._toggled[id] == true
end

-- Whether this window shows the mount when it has something to show: on, and its bundle has not failed here. `enabled` is the user's
-- choice alone, which the toggle flips.
function Controller.wanted(self: Controller, id: string): boolean
    return self:enabled(id) and not self._failed[id]
end

local function stopTimer(self: Controller, id: string)
    local handle = self._timers[id]
    if handle == nil then return end
    self._timers[id] = nil
    handle:cancel()
end

-- Starts a new instance of the mount: from here on, a `closed` of an earlier one is not this one's.
local function nextInstance(self: Controller, id: string): number
    local n = (self._instance[id] or 0) + 1
    self._instance[id] = n
    return n
end

-- Logs and toasts that the mount cannot show; `off` says what became of it.
local function tell(self: Controller, def: Def, off: string, why: string)
    stopTimer(self, def.id)
    self._api.log("tern-kata: the " .. def.id .. " mount failed" .. off .. ": " .. why)
    self._api.later(function(cx: any)
        if cx ~= nil then cx:toast("warning", "tern-kata cannot show " .. def.title .. off, why) end
    end)
end

-- Tern refused the mount: a toggled one is turned off in every window.
local function refuse(self: Controller, def: Def, why: string)
    if def.toggle == nil then return tell(self, def, "", why) end
    pcall(self._api.kv.set, def.toggle, nil)
    self._toggled[def.id] = false
    tell(self, def, ", so it is off until you turn it on again", why)
end

-- The bundle failed once mounted: a toggled one is off in this window, until its toggle turns it off and again on.
local function failed(self: Controller, def: Def, why: string)
    if def.toggle == nil or def.on_demand then return tell(self, def, "", why) end
    self._failed[def.id] = true
    tell(self, def, ", so it is off in this window; its toggle turns it off in every window, and again on to try it", why)
end

local function spec(self: Controller, def: Def, model: any, instance: number): any
    local event = def.event
    return {
        ui = def.ui, slot = def.slot, model = model,
        event = if event == nil then nil else function(ev: any, cx: any)
            if self._instance[def.id] == instance then event(ev, cx) end
        end,
        closed = function(reason: string, err: string?, cx: any)
            if self._instance[def.id] ~= instance then return end
            self:dismissed(def.id)
            if reason == "failed" then failed(self, def, tostring(err)) end
            if def.closed ~= nil then def.closed(reason, err, cx) end
        end,
    }
end

-- Tern (seen in 1.0.8) shows or hides a widget bar that holds only this mount at its next drawing of the tab bar, which a mount or
-- an unmount from a timer does not ask for: after a plugin reload the widget stayed hidden until a click.
local function redrawBar(self: Controller, def: Def)
    if def.slot == "statusbar.widget" then pcall(self._api.redraw) end
end

-- Mounts a mount, or hands the live one its model. `fresh`, when given, builds the model a new instance is mounted with instead (the
-- live one was gone).
local function show(self: Controller, def: Def, model: any, fresh: (() -> any)?): Shown?
    if self._mounted[def.id] then
        local ok, err = pcall(function() self._api.update(def.id, model) end)
        if ok then return "updated" end
        self._mounted[def.id] = nil
        self._api.log("tern-kata: could not update the " .. def.id .. " mount (" .. tostring(err) .. "); mounting it again")
    end
    if fresh ~= nil then model = fresh() end
    local instance = nextInstance(self, def.id)
    local ok, err = pcall(function() self._api.mount(def.id, spec(self, def, model, instance)) end)
    if ok then
        self._mounted[def.id] = true
        redrawBar(self, def)
        local mounted = def.mounted
        if mounted ~= nil then
            self._api.later(function(cx: any)
                if cx ~= nil and self._mounted[def.id] and self._instance[def.id] == instance then mounted(cx) end
            end)
        end
        return "mounted"
    end
    refuse(self, def, "Tern refused it: " .. tostring(err))
    return nil
end

local function hide(self: Controller, def: Def)
    stopTimer(self, def.id)
    if not self._mounted[def.id] then return end
    self._mounted[def.id] = nil
    nextInstance(self, def.id)
    pcall(function() self._api.unmount(def.id) end)
    redrawBar(self, def)
end

-- A state is kept under the host id its push named, or, for a push that named none (a host plugin before ids, or a host that could not
-- read its own), under the pane that sent it: `?<pane>`, so two hosts without ids never share a state. The own host's copy in
-- `tern.kv` is kept under its id, or "" when it has none.
local function paneKey(pane: number): string
    return "?" .. tostring(pane)
end

local function idless(key: string): boolean
    return key == "" or key:sub(1, 1) == "?"
end

local function keyOf(host: string?, pane: number?): string
    if host ~= nil then return host end
    if pane == nil then return "" end
    return paneKey(pane)
end

-- A push of `key` arrived from `pane`: the pane is of that host. A push with an id takes away the state its pane sent without one;
-- a push of the own host takes away the seed copy that had no id; the own host's id is never replaced by "no id".
local function place(self: Controller, key: string, pane: number?, own: boolean?, machine: number?)
    if not idless(key) then
        if pane ~= nil then
            local paneOnly = paneKey(pane)
            self._states[paneOnly], self._raws[paneOnly] = nil, nil
        end
    end
    if pane ~= nil then
        self._pane_host[pane] = key
        self._seq += 1
        self._pane_seq[pane] = self._seq
        if machine ~= nil then self._pane_machine[pane] = machine end
    end
    if own == true then
        if not idless(key) or self._own_host == nil or idless(self._own_host) then self._own_host = key end
        if self._own_host ~= "" then self._states[""], self._raws[""] = nil, nil end
    end
end

-- The best key a push named for a pane of Tern machine `machine`: one with a host id (of the lowest pane number, so the choice is
-- stable), unless an id-less one was placed after every push with an id (the host's newest word, as from a half that can no longer
-- read its id). With no id at all, the id-less one placed last.
local function machineHost(self: Controller, machine: number): string?
    local withId: number?, idSeq = nil, 0
    local without: number?, withoutSeq = nil, 0
    for mate, id in self._pane_machine do
        local key = self._pane_host[mate]
        if id ~= machine or key == nil then continue end
        local seq = self._pane_seq[mate]
        if not idless(key) then
            if withId == nil or mate < withId then withId = mate end
            idSeq = math.max(idSeq, seq)
        elseif seq > withoutSeq then
            without, withoutSeq = mate, seq
        end
    end
    local best = if withoutSeq > idSeq then without else withId
    return if best ~= nil then self._pane_host[best] else nil
end

-- The host whose state the focused pane shows: the host a push named for the pane, else the own host for a pane of the window machine,
-- else (a window that cannot tell) the one host heard from. nil: no state is known for it. A pane of another machine's host that no push
-- named takes the host a push named for a pane of the same Tern machine (`machineHost`; the machines come from the windows' live
-- calls, so a pane that opened after the focus counts), and so does a pane named without a host id: that never hides what a later
-- push of its machine brought.
local function shownHost(self: Controller): string?
    local pane = self._view.pane
    local named = if pane ~= nil then self._pane_host[pane] else nil
    if named ~= nil then
        local machine = self._pane_machine[pane :: number]
        if not idless(named) or machine == nil then return named end
        return machineHost(self, machine)
    end
    if self._view.own == true then return self._own_host end
    if self._view.own == false then
        local machine = self._view.machine
        return if machine ~= nil then machineHost(self, machine) else nil
    end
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
    if self:wanted(def.id) and def.model ~= nil then model = def.model(shownState(self), self._api.now(), self._view) end
    if model == nil then return hide(self, def) end
    if show(self, def, model) == nil then return end
    local ms = if def.tick ~= nil then def.tick(shownState(self)) else nil
    if ms == nil then return stopTimer(self, def.id) end
    if self._timers[def.id] ~= nil then return end
    self._timers[def.id] = self._api.timer(ms, function()
        self._timers[def.id] = nil
        refreshOne(self, def)
    end)
end

function Controller.refresh(self: Controller)
    self._unread = false
    for _, def in self._defs do
        if not def.on_demand then refreshOne(self, def) end
    end
end

-- The copy of the snapshot in `tern.kv`, read until one read works, so a window has something to show before the first push.
local function load(self: Controller)
    if self._loaded or self._api.now() < self._retry_at then return end
    local ok, stored = pcall(self._api.kv.get, snapshot.KV_KEY)
    self._loaded = ok
    if not ok then
        readFailed(self)
    elseif self._retry_at > 0 then
        -- The mounts were drawn without it.
        self._unread = true
    end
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
function Controller.focus(self: Controller, folder: string?, pane: number?, own: boolean?, machine: number?)
    load(self)
    local before = shownHost(self)
    local view = self._view
    self._view = { folder = folder, pane = pane, own = own, machine = machine }
    if redrawDue(self) then return self:refresh() end
    if view.folder == folder and before == shownHost(self) then return end
    for _, def in self._defs do
        if def.follows_focus and not def.on_demand then refreshOne(self, def) end
    end
end

-- A state push of `pane`, read from a timer (pushqueue.luau) because the link route that receives it has 50 ms.
function Controller.push(self: Controller, pane: number, url: string)
    self._pushes:add(pane, url)
end

-- A pane is gone: what a push said of its host goes with it, the state it alone sent without an id (no other key is touched), and a
-- push of its own still waiting in its queue, which would make that state again.
function Controller.forget(self: Controller, pane: number)
    self._pushes:drop(pane)
    self._pane_host[pane] = nil
    self._pane_machine[pane] = nil
    self._pane_seq[pane] = nil
    local key = paneKey(pane)
    self._states[key], self._raws[key] = nil, nil
    if self._own_host == key then self._own_host = nil end
end

-- Forgets the panes whose recorded machine id names no host of Tern's host list (`hosts`, one live read): the host was removed. A host's
-- `panes` merely omitting a pane proves nothing (a host fills its list again after a reconnect), so it forgets nothing. A pane recorded
-- without a machine id is never visited. The mounts redraw when the shown host changed.
function Controller.reconcile(self: Controller, hosts: HostIds)
    local gone: { number } = {}
    for pane, id in self._pane_machine do
        if not hosts[id] then table.insert(gone, pane) end
    end
    if #gone == 0 then return end
    local before = shownHost(self)
    for _, pane in gone do self:forget(pane) end
    if before ~= shownHost(self) then self:refresh() end
end

-- The snapshot of the window machine's own host as last received; empty when none is known.
function Controller.own(self: Controller): snapshot.Snapshot
    load(self)
    local host = self._own_host
    return if host ~= nil then self._states[host] or {} else {}
end

-- What a command that is no mount asks focusproject.of: the snapshot of the focused pane's host as last received and the folder the
-- window sees focused.
function Controller.read(self: Controller): (snapshot.Snapshot, View)
    load(self)
    return shownState(self), self._view
end

-- The key of the host whose state the mounts draw: the focused pane's (see shownHost); nil when none is known.
function Controller.shown_host(self: Controller): string?
    load(self)
    return shownHost(self)
end

-- A snapshot from the push, the payload text it came as, the pane whose context carried it (so the pane's host is known), whether that
-- pane is on the window machine's own host, and the host id the url named (nil: none). The same text as the last push of the same key
-- is ignored, since the host sends it at every event of every pane it keeps a context for; only what it tells of the pane's host can
-- still change what is shown.
function Controller.receive(self: Controller, snap: snapshot.Snapshot, raw: string?, pane: number?, own: boolean?, host: string?, machine: number?)
    load(self)
    local key = keyOf(host, pane)
    local before = shownHost(self)
    place(self, key, pane, own, machine)
    if raw ~= nil and raw == self._raws[key] and before == shownHost(self) and not redrawDue(self) then return end
    if raw ~= nil then self._raws[key] = raw end
    self._states[key] = snap
    self:refresh()
end

-- Forgets the text last received for the key of a push, so its next read decodes and draws it.
function Controller.unread(self: Controller, host: string?, pane: number)
    self._raws[keyOf(host, pane)] = nil
end

-- Whether a push is a repeat of the last one of its key, so it needs no decoding: only its pane's host can have changed, and the mounts
-- are drawn again when that changes which host is shown. Compares the text of that key only: another key's identical text is not it.
function Controller.repeated(self: Controller, host: string?, raw: string, pane: number, own: boolean?, machine: number?): boolean
    load(self)
    local key = keyOf(host, pane)
    if self._raws[key] ~= raw then return false end
    local before = shownHost(self)
    place(self, key, pane, own, machine)
    if before ~= shownHost(self) or redrawDue(self) then self:refresh() end
    return true
end

-- Flips a mount's toggle, remembered in `tern.kv`, and clears a failure of its bundle in this window; returns whether it is on now: false
-- when turning it on made Tern refuse it. A mount off here since its bundle failed is still on, so this turns it off.
function Controller.toggle(self: Controller, id: string): boolean
    local def = self._by_id[id]
    if def == nil or def.toggle == nil then return false end
    self._failed[id] = nil
    self._api.kv.set(def.toggle, if self:enabled(id) then nil else true)
    load(self)
    refreshOne(self, def)
    return self:enabled(id)
end

-- Shows an on-demand mount with `model`, or with `fresh()` when it mounts a new instance and `fresh` is given.
function Controller.open(self: Controller, id: string, model: any, fresh: (() -> any)?): Shown?
    local def = self._by_id[id]
    if def == nil then return nil end
    return show(self, def, model, fresh)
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
