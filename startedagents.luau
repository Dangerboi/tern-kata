--!strict

-- The kata agents the host half has seen start, by block: Tern lists no command line for one started with cmd.exe as its shell, and
-- `tern-kata snapshot` names it only at a later look, and not while the kata daemon cannot be reached. Tern's `spawn` filter has
-- the new pane's arguments and its id before the program runs. No Tern call is made here, so `luau test/startedagents_test.luau`
-- tests it.

local promptfile = require("./promptfile")

local M = {}

-- A block's key (promptfile.blockKey) to the key of its agent's prompt file.
export type Started = { [string]: string }

-- Notes the agent `spec` starts, if it starts one; says whether it did. It never raises, since it runs in the spawn filter.
function M.spawned(started: Started, spec: any): boolean
    if type(spec) ~= "table" or type(spec.args) ~= "table" or type(spec.env) ~= "table" then return false end
    -- A pane the window runs itself, without the session daemon, has its id under the second name.
    local block = spec.env.TERN_PANE or spec.env.TERN_WINDOW_PANE
    if type(block) ~= "string" or block:match("^%d+$") == nil then return false end
    started[promptfile.blockKey(block)] = nil
    for _, arg in spec.args do
        local key = promptfile.key(arg)
        if key ~= nil then
            started[promptfile.blockKey(block)] = key
            return true
        end
    end
    return false
end

-- Forgets the agent of a pane that exited; says whether there was one.
function M.exited(started: Started, pane: number): boolean
    local block = promptfile.blockKey(string.format("%.0f", pane))
    if started[block] == nil then return false end
    started[block] = nil
    return true
end

-- Forgets the agents whose pane is neither in `panes`, the host's pane list now, nor was at the last call: Tern tells the host half
-- nothing of a pane that was closed. A pane is noted just before it is listed, so one look without it proves nothing. `missing` is
-- what the last call returned.
function M.prune(started: Started, panes: { number }, missing: Started): Started
    local listed: { [string]: boolean } = {}
    for _, pane in panes do listed[promptfile.blockKey(string.format("%.0f", pane))] = true end
    local absent: Started = {}
    for block, key in table.clone(started) do
        if listed[block] then continue end
        if missing[block] == key then started[block] = nil else absent[block] = key end
    end
    return absent
end

-- The snapshot's `agents` section: `known`, what `tern-kata snapshot` last said, and the agents seen to start. nil for none.
function M.with(started: Started, known: { [string]: string }?): { [string]: string }?
    if next(started) == nil then return known end
    local agents: { [string]: string } = if known ~= nil then table.clone(known) else {}
    for block, key in started do agents[block] = key end
    return agents
end

return M
