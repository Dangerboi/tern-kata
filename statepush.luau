--!strict

-- The host half's side of the Host state push, as plain data and callbacks: no Tern call is made here, so the rules are tested by
-- `luau test/statepush_test.luau`. host.luau gives it Tern's `tern.json`, `tern.kv.set` and clock, and feeds it
-- the host's state one section at a time (`section`) and the context of each host event (`keep` for a folder change or a finished
-- command, `glance` for a title, `drop` for a pane that exited).
--
-- The host half cannot see its windows. A host event hands it the context of the pane it came from, and `cx:open` on that context
-- reaches every window showing that pane's window key; so it keeps the newest context of each pane and opens the state url
-- (snapshot.luau) on each of them when the state changes, and again at later events of a kept pane. A window that is not attached
-- to any pane that has had an event is pushed nothing until one has: it starts from the copy of the state in `tern.kv` (written on
-- every change, on the session host's own machine), asks for the state (statepull.luau) or shows nothing.
-- Several kept panes can reach one window; the window ignores a payload it has just seen.
-- An agent chat pane fires neither `cwd` nor `command_finished`, but sets its title, many times a second while an agent works. A
-- `title` event's context is kept in a pool of its own (so busy chats never push a terminal pane's context out), and an unchanged
-- state goes to it at most once per GLANCE_MS per pane, so a window used only for chats fills within seconds while a chat's title
-- changes. Each pool keeps at most MAX_KEPT panes, the one put in it least recently leaving first (a title of a pane kept by a folder
-- change or a finished command does not move it).

local snapshot = require("./snapshot")

local M = {}

-- Panes whose context each pool keeps.
M.MAX_KEPT = 16
-- Ms between two sends of the unchanged state to one pane at its `title` events.
M.GLANCE_MS = 5000

export type Cx = { open: (self: Cx, url: string) -> () }
-- Kept contexts by pane, and the panes from the one put in the pool least recently.
type Pool = { kept: { [number]: Cx }, order: { number } }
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
    ask: (self: Push, answer: (url: string?) -> ()) -> (),
    _env: Env,
    _parts: { [string]: any },
    _known: boolean,
    _held: boolean,
    _text: string,
    _url: string,
    -- Contexts of folder changes and finished commands, and of titles of panes not in the first.
    _events: Pool,
    _titles: Pool,
    -- When each pane was last sent the current state (ms): cleared whenever the state changes, kept past a pane's eviction (so a pane
    -- that comes back within GLANCE_MS is not sent the same state again), and dropped when the pane exits.
    _sentAt: { [number]: number },
    _logged: string?,
    -- The asks that came while the state was held.
    _waiting: { (url: string?) -> () },
}

local Push = {}
Push.__index = Push

function M.new(env: Env): Push
    local self: Push = setmetatable({
        _env = env, _parts = {}, _known = false, _held = false, _text = "", _url = "", _events = { kept = {}, order = {} }, _titles = { kept = {}, order = {} }, _sentAt = {}, _logged = nil, _waiting = {},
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
    -- No pane has been sent this state: a pane out of its pool now is sent it at its next title.
    table.clear(self._sentAt)
    for pane, cx in self._events.kept do send(self, pane, cx) end
    for pane, cx in self._titles.kept do send(self, pane, cx) end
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
    local waiting = self._waiting
    self._waiting = {}
    for _, answer in waiting do answer(self._url) end
end

-- A window asks for the state: `answer` gets its url as it stands, at `release` while it is held; nil while no state is known.
function Push.ask(self: Push, answer: (url: string?) -> ())
    if self._held then
        table.insert(self._waiting, answer)
    else
        answer(if self._known then self._url else nil)
    end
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

-- Keeps `cx` as the pane's newest in `pool`, moved to the back; past MAX_KEPT the pane put in least recently leaves.
local function hold(pool: Pool, pane: number, cx: Cx)
    local at = table.find(pool.order, pane)
    if at ~= nil then table.remove(pool.order, at) end
    table.insert(pool.order, pane)
    if #pool.order > M.MAX_KEPT then
        local oldest = table.remove(pool.order, 1) :: number
        pool.kept[oldest] = nil
    end
    pool.kept[pane] = cx
end

local function forget(pool: Pool, pane: number)
    if pool.kept[pane] == nil then return end
    pool.kept[pane] = nil
    local at = table.find(pool.order, pane)
    if at ~= nil then table.remove(pool.order, at) end
end

-- A folder change's or finished command's context for `pane`: kept as the pane's newest, and sent the current state at every such
-- event: a window that attached after the last change, or after a plugin reload, fills in from the next one. The window skips a
-- payload it has just seen.
function Push.keep(self: Push, pane: number, cx: Cx)
    forget(self._titles, pane)
    hold(self._events, pane, cx)
    if self._known then send(self, pane, cx) end
end

-- A `title` event's context for `pane`: the newest context of a pane already kept by `keep` (which keeps its place), else kept in the
-- titles' pool; sent the current state unless it was sent this same state in the last GLANCE_MS (a change of the state goes to every
-- kept context at once, and a pane that was out of its pool when the state changed is sent the new one at its next title).
function Push.glance(self: Push, pane: number, cx: Cx)
    if self._events.kept[pane] ~= nil then
        self._events.kept[pane] = cx
    else
        hold(self._titles, pane, cx)
    end
    if not self._known then return end
    local at = self._sentAt[pane]
    if at ~= nil and self._env.now() - at < M.GLANCE_MS then return end
    send(self, pane, cx)
end

function Push.drop(self: Push, pane: number)
    self._sentAt[pane] = nil
    forget(self._events, pane)
    forget(self._titles, pane)
end

return M
