--!strict

-- The notice the window posts when the worker holds a run that waits for the user: a system notification while Tern is in the
-- background (`cx:notify`), else a warning toast. Built here from the worker section of each host's state push as plain data, so
-- `luau test/heldnotice_test.luau` tests the rule; window.luau posts it. A run is announced once, when a push first lists it held.
-- The first push of a host (at window start, or a host newly heard from) only notes the runs it holds: they were held before this
-- window could tell, and the worker widget already shows them.

local snapshot = require("./snapshot")
local workerhold = require("./workerhold")

local M = {}

-- The id of the notification the plugin keeps for a host's held runs is this, "/" and the host's key: a newer one of the host replaces
-- it, and it is taken back once the host holds none.
M.ID = "held-runs"

export type Notice = { title: string, body: string }

-- The held runs each host's last push listed, by host key; a host not in the table has not been heard from.
export type Seen = { [string]: { [string]: boolean } }

local function name(run: snapshot.Held): string
    if run.ref ~= "" then return run.ref end
    if run.job ~= "" then return run.job end
    return "A run"
end

-- What to post for the push of host `key` whose worker section is `worker`, and whether that host holds no run now, so the notification
-- posted before is taken back. Notes the runs in `seen`. A push with no worker section (no worker runs, or the host half could not
-- read it) changes nothing: the runs it held come back held with the worker, and are not announced again.
function M.notice(seen: Seen, key: string, worker: snapshot.Worker?): (Notice?, boolean)
    if worker == nil then return nil, false end
    local runs = worker.held
    local before = seen[key]
    local now: { [string]: boolean } = {}
    local fresh: { snapshot.Held } = {}
    for _, run in runs do
        now[run.uid] = true
        if before ~= nil and not before[run.uid] then table.insert(fresh, run) end
    end
    seen[key] = now
    local none = #runs == 0 and (worker.heldMore or 0) == 0
    if #fresh == 0 then return nil, none end
    if #fresh == 1 then
        local run = fresh[1]
        local body = workerhold.words(run.reason)
        if run.title ~= "" then body = run.title .. "\n" .. body end
        return { title = name(run) .. " is held", body = body }, false
    end
    local names: { string } = {}
    for _, run in fresh do table.insert(names, name(run)) end
    return { title = #fresh .. " runs are held", body = table.concat(names, ", ") }, false
end

return M
