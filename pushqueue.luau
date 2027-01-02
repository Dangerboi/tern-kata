--!strict

-- The window half's queue of state pushes (statepush.luau): the link route that receives a push has 50 ms, and decoding a push and
-- redrawing every mount from it is more than a route should do, so the route only queues the url and a timer does the rest. The queue
-- keeps the newest url of each pane (a newer push of the same pane replaces an older one it has not read yet) and runs one timer for
-- all of them. A timer tick reads pushes oldest first and decodes at most one: `handle` is told whether it may decode, and answers
-- "decoded", "placed" (its text repeats the last one read for its key, the host's id or, for a push with none, the pane, so it needed
-- no decode) or "deferred" (it needs a decode it may not do). Sixteen panes of one host sending the same state decode it once and
-- place the other fifteen in the same tick; a deferred push waits, in its place, for the next timer. `drop` removes the push of a
-- pane that closed. A push that names a host id also replaces the url waiting for every other pane of that host: the host's newest
-- state is the one to read, and an older one read after it would draw (and announce) the host as it was. Those panes still learn
-- their host from it, as a repeat. This file holds no Tern calls, so `luau test/pushqueue_test.luau` tests it outside Tern; window.luau
-- gives it `tern.timer`.

local snapshot = require("./snapshot")

local M = {}

export type Queue = {
    add: (self: Queue, pane: number, url: string) -> (),
    drop: (self: Queue, pane: number) -> (),
    _handle: (pane: number, url: string, cx: any, may_decode: boolean, again: boolean) -> string,
    _later: (run: (cx: any) -> ()) -> (),
    _pending: { [number]: string },
    _order: { number },
    -- By url: the reads begun and not ended, which is more than 0 only after a call Tern stopped.
    _reads: { [string]: number },
    _armed: boolean,
    _log: (text: string) -> (),
}

local Queue = {}
Queue.__index = Queue

-- `handle` reads one push, with the context the timer gave, and says what it cost (see above); `again`: a read of this url was
-- stopped midway, so what it left behind must not count as read. `later` runs a function once soon,
-- outside the caller's budget; `log` hears an error `handle` raises, which never stops the pushes after it (and counts as a decode).
-- A pane that closes is dropped through the mount controller (`Controller.forget`, which owns the queue), so one call
-- ends a pane's state and its queued push together.
function M.new(handle: (pane: number, url: string, cx: any, may_decode: boolean, again: boolean) -> string, later: (run: (cx: any) -> ()) -> (), log: (text: string) -> ()): Queue
    local self: Queue = setmetatable({ _handle = handle, _later = later, _pending = {}, _order = {}, _reads = {}, _armed = false, _log = log }, Queue) :: any
    return self
end

local drain

local function arm(self: Queue)
    if self._armed then return end
    self._later(function(cx: any) drain(self, cx) end)
    self._armed = true
end

local function waits(self: Queue, url: string): boolean
    for _, waiting in self._pending do
        if waiting == url then return true end
    end
    return false
end

-- Tern may stop the call midway (500 ms of wall time in 1.1.0), so the next drain is armed first and a push stays in the queue
-- until its read has ended. A url whose read was stopped twice is given up for every pane it waits for, as each further read
-- would pause every timer again.
function drain(self: Queue, cx: any)
    self._armed = false
    -- A url that a newer push or a closed pane took out of the queue starts from nothing should it come again.
    for url in self._reads do
        if not waits(self, url) then self._reads[url] = nil end
    end
    if #self._order == 0 then return end
    arm(self)
    local decoded = false
    for _, pane in table.clone(self._order) do
        local url = self._pending[pane]
        if url == nil then continue end
        local reads = self._reads[url] or 0
        if reads == 2 then
            for other, waiting in self._pending do
                if waiting == url then Queue.drop(self, other) end
            end
            self._reads[url] = nil
            continue
        end
        self._reads[url] = reads + 1
        local ok, cost = (pcall :: any)(self._handle, pane, url, cx, not decoded, reads > 0)
        if not ok then
            self._log("tern-kata: could not read a state push (" .. tostring(cost) .. ")")
            decoded = true
        elseif cost == "decoded" then
            decoded = true
        end
        -- What was deferred keeps its place; a newer push of the pane that came during the read stays too.
        if not (ok and cost == "deferred") and self._pending[pane] == url then Queue.drop(self, pane) end
        self._reads[url] = nil
    end
end

-- A pane that closed: its push, if one waits, is never read, or the read would make state for a pane that is gone.
function Queue.drop(self: Queue, pane: number)
    if self._pending[pane] == nil then return end
    self._pending[pane] = nil
    local at = table.find(self._order, pane)
    if at then table.remove(self._order, at) end
end

function Queue.add(self: Queue, pane: number, url: string)
    if self._pending[pane] == nil then table.insert(self._order, pane) end
    self._pending[pane] = url
    local host = snapshot.hostOf(url)
    if host ~= nil then
        for other, waiting in self._pending do
            if other ~= pane and snapshot.hostOf(waiting) == host then self._pending[other] = url end
        end
    end
    arm(self)
end

return M
