--!strict

-- The window half's queue of state pushes (statepush.luau): the link route that receives a push has 50 ms, and decoding a push and
-- redrawing every mount from it is more than a route should do, so the route only queues the url and a timer does the rest. The queue
-- keeps the newest url of each pane (a newer push of the same pane replaces an older one it has not read yet) and runs one timer for
-- all of them. This file holds no Tern calls, so `luau test/pushqueue_test.luau` tests it outside Tern; window.luau gives it
-- `tern.timer`.

local M = {}

export type Queue = {
    add: (self: Queue, pane: number, url: string) -> (),
    _handle: (pane: number, url: string, cx: any) -> (),
    _later: (run: (cx: any) -> ()) -> (),
    _pending: { [number]: string },
    _order: { number },
    _armed: boolean,
    _log: (text: string) -> (),
}

local Queue = {}
Queue.__index = Queue

-- `handle` reads one push, with the context the timer gave; `later` runs a function once soon, outside the caller's budget; `log` hears an
-- error `handle` raises, which never stops the pushes after it.
function M.new(handle: (pane: number, url: string, cx: any) -> (), later: (run: (cx: any) -> ()) -> (), log: (text: string) -> ()): Queue
    local self: Queue = setmetatable({ _handle = handle, _later = later, _pending = {}, _order = {}, _armed = false, _log = log }, Queue) :: any
    return self
end

local function drain(self: Queue, cx: any)
    self._armed = false
    local order, pending = self._order, self._pending
    self._order, self._pending = {}, {}
    for _, pane in order do
        local ok, err = (pcall :: any)(self._handle, pane, pending[pane], cx)
        if not ok then self._log("tern-kata: could not read a state push (" .. tostring(err) .. ")") end
    end
end

function Queue.add(self: Queue, pane: number, url: string)
    if self._pending[pane] == nil then table.insert(self._order, pane) end
    self._pending[pane] = url
    if self._armed then return end
    self._armed = true
    self._later(function(cx: any) drain(self, cx) end)
end

return M
