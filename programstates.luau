--!strict

-- The state of the Claude Code, pi and Codex agents of this machine. Tern's `cx.agents:list()` covers agent blocks and shells
-- running omp alone, so it leaves them out, but the session daemon knows the state of every pane and says it with `tern events
-- --filter status_changed`: a line for every running pane as the command subscribes, then one at each change. So a subscription
-- started again (a window opened, a daemon restarted, a line missed) holds the state as it is now. This module keeps those lines
-- and adds such agents to Tern's list; internal/data/agent_states.go does the same for the host half, with no window.
-- Plain data, no Tern call, so `luau test/programstates_test.luau` tests it.

local promptfile = require("./promptfile")

local M = {}

M.ARGV = {"tern", "events", "--filter", "status_changed,pane_exited,pane_closed,pane_hibernated"}

-- The programs whose state Tern's agent list leaves out. Another program keeps the unknown state: the daemon calls a pane that
-- reports nothing idle, which for it would be a guess.
local PROGRAMS: { [string]: boolean } = {claude = true, pi = true, codex = true}

-- Tern packs another machine's pane id with bit 52 set: that agent's state stays unknown here.
local FOREIGN = 2 ^ 52

export type States = { [number]: string }
export type Agent = { pane: number, command: string?, state: string, last_message: string? }
export type Pane = { pane: number, line: string? }

-- Whether `line` runs a tern-kata agent of one of the programs: `tern-kata agent <flags> -- <program> ... @<prompt file>`.
function M.covers(line: string?): boolean
    if type(line) ~= "string" or not promptfile.has(line) then return false end
    local word = line:match("%sagent%s.-%s%-%-%s+['\"]?([^%s'\"]+)")
    if word == nil then return false end
    local base = word:match("([^/\\]*)$") :: string
    return PROGRAMS[(string.gsub(base, "%.%w+$", "")) :: string] == true
end

-- Applies one decoded line of `tern events`. Returns the pane and its state before and after when the line changed it.
function M.apply(states: States, event: any): (number?, string?, string?)
    if type(event) ~= "table" then return nil, nil, nil end
    local pane = event.pane
    if type(pane) ~= "number" or pane >= FOREIGN then return nil, nil, nil end
    local state: string? = nil
    if event.event == "status_changed" then
        if type(event.state) ~= "string" then return nil, nil, nil end
        state = event.state
    elseif event.event == "pane_exited" then
        state = "exited"
    elseif event.event ~= "pane_closed" and event.event ~= "pane_hibernated" then
        return nil, nil, nil
    end
    local old = states[pane]
    if old == state then return nil, nil, nil end
    (states :: { [number]: string? })[pane] = state
    return pane, old, state
end

-- `listed`, Tern's own agents unchanged, and then an agent for each pane of `panes` that Tern lists none for, that runs one of
-- the programs and whose state is known.
function M.agents(states: States, listed: { any }, panes: { Pane }): { any }
    local seen: { [number]: boolean } = {}
    local agents = table.create(#listed) :: { any }
    for _, agent in listed do
        seen[agent.pane] = true
        table.insert(agents, agent)
    end
    for _, info in panes do
        local state = states[info.pane]
        if state ~= nil and not seen[info.pane] and M.covers(info.line) then
            table.insert(agents, {pane = info.pane, command = info.line, state = state, last_message = ""} :: Agent)
        end
    end
    return agents
end

return M
