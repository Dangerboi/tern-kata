--!strict

-- The window half's state request. A host half sends its state at host events (statepush.luau), so a window attached to an idle
-- remote host would show nothing, and one whose pushes stopped reaching it would show an old state: when a Pane of another host
-- takes focus, the window asks the host half for its state url (host.luau's `message` hook), at most once every SPACING_MS per
-- host. A failed ask shows nothing: it is tried once more RETRY_MS later if the focus is still on that host (a plugin reload reaches
-- the window before the host half runs, and no focus follows), and the next focus asks again. This file holds no Tern calls, so
-- `luau test/statepull_test.luau` tests it outside Tern; window.luau gives it the clock, the host list, the send and the accept.

local M = {}

-- Ms between two asks of one host.
M.SPACING_MS = 5000
-- Ms Tern waits for the answer: it does not fail a call whose connection dropped.
M.TIMEOUT_MS = 5000
-- Ms after a failed ask at which it is tried once more.
M.RETRY_MS = 5000

export type Host = { id: number, kind: string, name: string?, address: string?, panes: { number } }

export type Env = {
    -- Ms on a steady clock.
    now: () -> number,
    -- The window's host list; nil when it cannot be read.
    hosts: (cx: any) -> { Host }?,
    -- Sends the ask to host `id` and calls `done` once with the context of the answer (nil: none) and the answer (nil: it failed).
    send: (cx: any, id: number, done: (cx: any, answer: any) -> ()) -> (),
    -- A state url the host of `pane` answered with.
    accept: (pane: number, url: string) -> (),
    -- The focused Pane.
    focused: (cx: any) -> number?,
    -- Calls `run` once, `ms` from now, with the window's context (nil: none).
    later: (ms: number, run: (cx: any) -> ()) -> (),
}

-- An ask that is out: the Pane it was made for, the host's Panes then, and the Panes that pushed or closed since.
type Request = { pane: number, panes: { number }, heard: { [number]: true }, closed: { [number]: true }, retry: boolean }

export type Pull = {
    focus: (self: Pull, cx: any, pane: number?, hosts: { Host }?) -> (),
    pushed: (self: Pull, pane: number) -> (),
    drop: (self: Pull, pane: number) -> (),
    _env: Env,
    -- By host (keyOf): when it was last asked (ms), and the ask that is out.
    _asked: { [string]: number },
    _out: { [string]: Request },
    -- The hosts a retry is waiting for.
    _retrying: { [string]: true },
}

local Pull = {}
Pull.__index = Pull

function M.new(env: Env): Pull
    local self: Pull = setmetatable({ _env = env, _asked = {}, _out = {}, _retrying = {} }, Pull) :: any
    return self
end

-- Tern gives a removed host's id to the next one attached, so the id alone does not name a host.
local function keyOf(host: Host): string
    return tostring(host.id) .. " " .. (host.address or host.name or "")
end

local function anyOf(panes: { number }, set: { [number]: true }): boolean
    for _, pane in panes do
        if set[pane] then return true end
    end
    return false
end

-- The host of the list `pane` belongs to.
local function hostOf(hosts: { Host }, pane: number): Host?
    for _, host in hosts do
        if table.find(host.panes, pane) ~= nil then return host end
    end
    return nil
end

local answered

local function ask(self: Pull, cx: any, pane: number, host: Host, retry: boolean)
    local key = keyOf(host)
    self._asked[key] = self._env.now()
    -- Copied by hand: Tern's lists have a protected metatable, which `table.clone` refuses.
    local request: Request = { pane = pane, panes = table.move(host.panes, 1, #host.panes, 1, {}), heard = {}, closed = {}, retry = retry }
    self._out[key] = request
    self._env.send(cx, host.id, function(cx2: any, answer: any) answered(self, key, request, cx2, answer) end)
end

-- The one retry of a failed ask: not sent when another ask went out since, or the focus left the host.
local function retry(self: Pull, key: string, cx: any)
    self._retrying[key] = nil
    if cx == nil or self._asked[key] ~= nil then return end
    local pane = self._env.focused(cx)
    local hosts = self._env.hosts(cx)
    if pane == nil or hosts == nil then return end
    local host = hostOf(hosts, pane)
    if host ~= nil and keyOf(host) == key then ask(self, cx, pane, host, true) end
end

function answered(self: Pull, key: string, request: Request, cx: any, answer: any)
    if self._out[key] ~= request then return end
    self._out[key] = nil
    -- A call that failed does not hold the next focus off.
    if answer == nil then
        self._asked[key] = nil
        if not request.retry and not self._retrying[key] then
            self._retrying[key] = true
            self._env.later(M.RETRY_MS, function(cx2: any) retry(self, key, cx2) end)
        end
        return
    end
    local url = if type(answer) == "table" then answer.url else nil
    if type(url) ~= "string" or cx == nil then return end
    local hosts = self._env.hosts(cx)
    if hosts == nil then return end
    for _, host in hosts do
        if keyOf(host) ~= key then continue end
        -- A push that arrived while the ask was out is newer than the answer.
        if anyOf(host.panes, request.heard) or anyOf(request.panes, request.heard) then return end
        -- The answer is the host's state: for the Pane that asked, or another of the host's when that one closed.
        local target: number? = nil
        for _, pane in host.panes do
            if not request.closed[pane] and (target == nil or pane == request.pane) then target = pane end
        end
        if target ~= nil then self._env.accept(target, url) end
        return
    end
end

-- `pane` took focus; `hosts` is the host list as just read.
function Pull.focus(self: Pull, cx: any, pane: number?, hosts: { Host }?)
    if pane == nil or hosts == nil then return end
    local host = hostOf(hosts, pane)
    if host == nil or host.kind == "local" then return end
    local at = self._asked[keyOf(host)]
    if at ~= nil and self._env.now() - at < M.SPACING_MS then return end
    ask(self, cx, pane, host, false)
end

-- A state push arrived from `pane`.
function Pull.pushed(self: Pull, pane: number)
    for _, request in self._out do request.heard[pane] = true end
end

-- `pane` closed: an answer is never taken for it, though Tern's list may still name it.
function Pull.drop(self: Pull, pane: number)
    for _, request in self._out do request.closed[pane] = true end
end

return M
