--!strict

-- The notice the window posts when the worker holds a run that waits for the user: a system notification while Tern is in the
-- background (`cx:notify`), else a warning toast. Built here from the worker section of each host's state push as plain data, so
-- `luau test/heldnotice_test.luau` tests the rule; window.luau posts it.
-- A hold is announced once in a window's life, the first time a push of its host lists it: a run that leaves the list (cut from a
-- long one) and comes back with the same hold does not announce it again, and a run resumed and held again (a later hold time) does.
-- The first push of a host in this window (at window start, after a plugin reload, or a host newly heard from) only notes the runs it
-- holds: the worker widget already shows them.
-- A push with no host id is keyed by its pane, so each pane of such a host would announce the same run: those announce nothing.

local snapshot = require("./snapshot")
local workerhold = require("./workerhold")

local M = {}

-- The id of the notification the plugin keeps for a host's held runs is this, "/" and the host's key: a newer one of the host replaces
-- it, and it is taken back once the host holds none.
M.ID = "held-runs"

export type Notice = { title: string, body: string }

-- The holds announced or noted for each host (a run's uid and when it was held), by host key; a host not in the table has not been
-- heard from.
export type Seen = { [string]: { [string]: boolean } }

local function holdKey(run: snapshot.Held): string
    return run.uid .. "@" .. tostring(run.heldAt or "")
end

local function name(run: snapshot.Held): string
    if run.ref ~= "" then return run.ref end
    if run.job ~= "" then return run.job end
    return "A run"
end

-- What to post for the push of host `key` whose worker section is `worker`, and whether that host holds no run now, so the notification
-- posted before is taken back. Notes the runs in `seen`. A push with no worker section (no worker runs, or the host half could not
-- read it) changes nothing. `post` shows the notice before the runs are noted: one Tern stops in it is announced at the next push.
function M.notice(seen: Seen, key: string, worker: snapshot.Worker?, post: ((Notice) -> ())?): (Notice?, boolean)
    if worker == nil or key == "" or key:sub(1, 1) == "?" then return nil, false end
    local runs = worker.held
    local known = seen[key]
    local fresh: { snapshot.Held } = {}
    if known ~= nil then
        for _, run in runs do
            if not known[holdKey(run)] then table.insert(fresh, run) end
        end
    end
    local notice: Notice? = nil
    if #fresh == 1 then
        local run = fresh[1]
        local body = workerhold.words(run.reason)
        if run.title ~= "" then body = run.title .. "\n" .. body end
        notice = { title = name(run) .. " is held", body = body }
    elseif #fresh > 1 then
        local names: { string } = {}
        for _, run in fresh do table.insert(names, name(run)) end
        notice = { title = #fresh .. " runs are held", body = table.concat(names, ", ") }
    end
    if notice ~= nil and post ~= nil then post(notice) end
    local noted = known or {}
    for _, run in runs do noted[holdKey(run)] = true end
    seen[key] = noted
    return notice, #runs == 0 and (worker.heldMore or 0) == 0
end

return M
