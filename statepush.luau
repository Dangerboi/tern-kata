--!strict

-- The host half's side of the Host state push, as plain data and callbacks: no Tern call is made here, so the rules are tested by
-- `luau test/statepush_test.luau`. host.luau gives it Tern's `tern.json`, `tern.kv.set` and clock, and feeds it
-- the host's state one section at a time (`section`) and the context of each host event (`keep`).
--
-- The host half cannot see its windows. A host event (`cwd`, `command_finished`, `pane_exited`) hands it the context of the pane
-- it came from, and `cx:open` on that context reaches every window showing that pane's window key; so it keeps the newest
-- context of each pane (at most MAX_KEPT, the oldest leaving first) and opens the state url (snapshot.luau) on each of them when
-- the state changes, and again at each later event of a kept pane. A window that is not attached to any pane that has had an event
-- learns nothing until one has: it starts from the copy of the state in `tern.kv` (written on every change, on the session host's own
-- machine) or shows nothing.
-- Several kept panes can reach one window; the window ignores a payload it has just seen.
-- An agent chat pane fires neither `cwd` nor `command_finished`, but sets its title, many times a second while an agent works: a
-- `title` event's context is kept too (`glance`), and the state goes to it at most once per GLANCE_MS per pane, so a window used
-- only for chats fills within seconds of loading.

local snapshot = require("./snapshot")

local M = {}

-- Panes whose context is kept.
M.MAX_KEPT = 16
-- Ms between two sends of the unchanged state to one pane at its `title` events.
M.GLANCE_MS = 5000

export type Cx = { open: (self: Cx, url: string) -> () }
export type Env = {
    json: snapshot.Json,
    kv_set: (key: string, value: any) -> (),
    log: (text: string) -> (),
    -- Ms on a steady clock.
    now: () -> number,
}
export type Push = {
    section: (self: Push, name: string, value: any?) -> (),
    sections: (self: Push, set: { [string]: any }, clear: { string }) -> (),
    keep: (self: Push, pane: number, cx: Cx) -> (),
    glance: (self: Push, pane: number, cx: Cx) -> (),
    hold: (self: Push) -> (),
    release: (self: Push) -> (),
    drop: (self: Push, pane: number) -> (),
    _env: Env,
    _parts: { [string]: any },
    _known: boolean,
    _held: boolean,
    _text: string,
    _url: string,
    _kept: { [number]: Cx },
    _order: { number },
    _sentAt: { [number]: number },
    _logged: string?,
}

local Push = {}
Push.__index = Push

function M.new(env: Env): Push
    local self: Push = setmetatable({
        _env = env, _parts = {}, _known = false, _held = false, _text = "", _url = "", _kept = {}, _order = {}, _sentAt = {}, _logged = nil,
    }, Push) :: any
    return self
end

local function send(self: Push, pane: number, cx: Cx)
    self._sentAt[pane] = self._env.now()
    local url = self._url
    local ok, err = pcall(function() cx:open(url) end)
    if ok then return end
    -- A window or pane that is gone: said once for the same reason, since every change would say it again.
    local text = tostring(err)
    if text ~= self._logged then
        self._logged = text
        self._env.log("tern-kata: could not send the state to a window (" .. text .. ")")
    end
end

-- When the state differs from the last one, writes it to tern.kv and opens its url on every kept context.
local function commit(self: Push)
    if self._held then return end
    local cut = snapshot.cut(self._parts :: any, self._env.json)
    local text = self._env.json.encode(cut)
    if self._known and text == self._text then return end
    self._known = true
    self._text = text
    self._url = snapshot.url(text, (cut :: any).host)
    pcall(self._env.kv_set, snapshot.KV_KEY, cut)
    for pane, cx in self._kept do send(self, pane, cx) end
end

-- Holds the state back: sections and contexts are taken but nothing is sent or written until `release`. The host half holds its push
-- until its first ask for its host id has answered or failed, so a state is sent without an id only by a host whose id cannot be
-- read (no binary, a failed ask, a binary before ids); the url names the id outside the payload (snapshot.luau) when there is one.
function Push.hold(self: Push)
    self._held = true
end

-- Ends the hold and sends the state as it stands, to every kept context and tern.kv.
function Push.release(self: Push)
    self._held = false
    commit(self)
end

-- Sets one section of the state (nil takes it away) and sends the state if that changed it. The first call, even of a nil, makes
-- the state known.
function Push.section(self: Push, name: string, value: any?)
    self._parts[name] = value
    commit(self)
end

-- Sets and takes away several sections at once, sending the state at most once: sections that belong together (the sidebar's
-- bindings and ready lists) never reach a window apart.
function Push.sections(self: Push, set: { [string]: any }, clear: { string })
    for _, name in clear do self._parts[name] = nil end
    for name, value in set do self._parts[name] = value end
    commit(self)
end

-- A host event's context for `pane`: kept as the pane's newest (a pane that has an event again moves to the back, so the one kept
-- least recently is the one that leaves), and sent the current state at every event: a window that attached after the last change,
-- or after a plugin reload, fills in from the next folder change or finished command. The window skips a payload it has just seen.
local function hold(self: Push, pane: number, cx: Cx)
    local at = table.find(self._order, pane)
    if at ~= nil then table.remove(self._order, at) end
    table.insert(self._order, pane)
    if #self._order > M.MAX_KEPT then
        local oldest = table.remove(self._order, 1) :: number
        self._kept[oldest] = nil
        self._sentAt[oldest] = nil
    end
    self._kept[pane] = cx
end

function Push.keep(self: Push, pane: number, cx: Cx)
    hold(self, pane, cx)
    if self._known then send(self, pane, cx) end
end

-- A `title` event's context for `pane`: kept as `keep` keeps it, and sent the current state only when the pane was sent nothing in
-- the last GLANCE_MS (a change of the state still goes to every kept context at once).
function Push.glance(self: Push, pane: number, cx: Cx)
    hold(self, pane, cx)
    if not self._known then return end
    local at = self._sentAt[pane]
    if at ~= nil and self._env.now() - at < M.GLANCE_MS then return end
    send(self, pane, cx)
end

function Push.drop(self: Push, pane: number)
    if self._kept[pane] == nil then return end
    self._kept[pane] = nil
    self._sentAt[pane] = nil
    local at = table.find(self._order, pane)
    if at ~= nil then table.remove(self._order, at) end
end

return M
