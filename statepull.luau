--!strict

-- The window half's one-time state request. A host half sends its state at host events (statepush.luau), so a window attached to
-- an idle remote host would show nothing: when a Pane of another host takes focus and no push has reached this window from that
-- host, the window asks the host half for its state url (host.luau's `message` hook), at most once every SPACING_MS per host.
-- Nothing is kept waiting on the host, and a failed ask shows nothing: a later focus asks again. This file holds no Tern calls, so
-- `luau test/statepull_test.luau` tests it outside Tern; window.luau gives it the clock, the host list, the send and the accept.

local M = {}

-- Ms between two asks of one host.
M.SPACING_MS = 5000
-- Ms Tern waits for the answer: it does not fail a call whose connection dropped.
M.TIMEOUT_MS = 5000

export type Host = { id: number, kind: string, panes: { number } }

export type Env = {
    -- Ms on a steady clock.
    now: () -> number,
    -- The window's host list; nil when it cannot be read.
    hosts: (cx: any) -> { Host }?,
    -- Sends the ask to host `id` and calls `done` once with the context of the answer (nil: none) and the answer (nil: it failed).
    send: (cx: any, id: number, done: (cx: any, answer: any) -> ()) -> (),
    -- A state url the host of `pane` answered with.
    accept: (pane: number, url: string) -> (),
}

-- An ask that is out: the Pane it was made for, the host's Panes then, and the Panes a push arrived from since.
type Request = { pane: number, panes: { number }, heard: { [number]: true } }

export type Pull = {
    focus: (self: Pull, cx: any, pane: number?, hosts: { Host }?) -> (),
    pushed: (self: Pull, pane: number) -> (),
    drop: (self: Pull, pane: number) -> (),
    _env: Env,
    -- The Panes a push arrived from.
    _pushed: { [number]: true },
    -- By host id: when it was last asked (ms), and the ask that is out.
    _asked: { [number]: number },
    _out: { [number]: Request },
}

local Pull = {}
Pull.__index = Pull

function M.new(env: Env): Pull
    local self: Pull = setmetatable({ _env = env, _pushed = {}, _asked = {}, _out = {} }, Pull) :: any
    return self
end

local function anyOf(panes: { number }, set: { [number]: true }): boolean
    for _, pane in panes do
        if set[pane] then return true end
    end
    return false
end

local function answered(self: Pull, id: number, request: Request, cx: any, answer: any)
    if self._out[id] ~= request then return end
    self._out[id] = nil
    local url = if type(answer) == "table" then answer.url else nil
    if type(url) ~= "string" or cx == nil then return end
    local hosts = self._env.hosts(cx)
    if hosts == nil then return end
    for _, host in hosts do
        if host.id ~= id then continue end
        -- A Pane that closed gets no state. A push that arrived while the ask was out is newer than the answer.
        if table.find(host.panes, request.pane) == nil then return end
        if anyOf(host.panes, request.heard) or anyOf(request.panes, request.heard) then return end
        self._env.accept(request.pane, url)
        return
    end
end

-- `pane` took focus; `hosts` is the host list as just read.
function Pull.focus(self: Pull, cx: any, pane: number?, hosts: { Host }?)
    if pane == nil or hosts == nil then return end
    for _, host in hosts do
        if table.find(host.panes, pane) == nil then continue end
        if host.kind == "local" or anyOf(host.panes, self._pushed) then return end
        local id = host.id
        local now = self._env.now()
        local at = self._asked[id]
        if at ~= nil and now - at < M.SPACING_MS then return end
        self._asked[id] = now
        local request: Request = { pane = pane, panes = table.clone(host.panes), heard = {} }
        self._out[id] = request
        self._env.send(cx, id, function(cx2: any, answer: any) answered(self, id, request, cx2, answer) end)
        return
    end
end

-- A state push arrived from `pane`.
function Pull.pushed(self: Pull, pane: number)
    self._pushed[pane] = true
    for _, request in self._out do request.heard[pane] = true end
end

-- `pane` closed: what it pushed is forgotten, and an answer for it is dropped.
function Pull.drop(self: Pull, pane: number)
    self._pushed[pane] = nil
    for id, request in self._out do
        if request.pane == pane then self._out[id] = nil end
    end
end

return M
