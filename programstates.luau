--!strict

-- The state of the Claude Code, pi and Codex agents of this machine, from the session daemon: `tern events --filter
-- status_changed` prints a line for every running pane as it subscribes, then one at each change. It says working, waiting and
-- idle only, and it keeps a pane's last word when the program there is gone, printing nothing for the next one until that word
-- changes. An agent that is a block's own program exited when its pane says so (`info.exited`, "exited"). One typed into a shell
-- has no exit of its own: when its line ended with an error or a signal it was not suspended, so it is gone ("ended", shown as
-- exited). A line that ended with status 0 says nothing: fish ends a suspended one so too. Tern's
-- `cx.agents:list()` has the agent blocks (a block started with a command) and omp typed into a shell, but none of these programs
-- typed into one; this adds those.
-- internal/data/agent_states.go does the same for the host half, with no window. Plain data, no Tern call, so `luau
-- test/programstates_test.luau` tests it.

local promptfile = require("./promptfile")

local M = {}

-- It names no window: Tern 1.0.7 prints every window's panes to each subscription.
M.ARGV = {"tern", "events", "--filter", "status_changed,pane_exited,pane_closed,pane_hibernated"}

-- The programs whose state the daemon is asked for. Another program keeps what Tern says of it, or the unknown state.
local PROGRAMS: { [string]: boolean } = {claude = true, pi = true, codex = true}

-- Tern packs another machine's pane id with bit 52 set: that agent's state stays unknown here.
local FOREIGN = 2 ^ 52

-- A subscription that printed nothing is asked again after a delay that grows from the first to the last of these.
local FIRST_DELAY_MS = 1000
local LAST_DELAY_MS = 60000
-- A subscription that printed nothing for this long is ended, and counts as a failure.
M.SILENT_MS = 10000

-- `states` is the daemon's last word of each pane, "" for one whose program has not reported yet: the daemon calls such a pane
-- idle too. `reported` says which panes have reported, and outlives a subscription. `ended` is the line of the agent that ended
-- in a shell pane, until the next agent's line starts there.
export type Watch = { states: { [number]: string }, reported: { [number]: boolean }, ended: { [number]: string } }
export type Agent = { pane: number, command: string?, state: string, last_message: string? }
-- `exited` says the pane's own program is gone, `ended` that the agent typed into its shell is.
export type Pane = { pane: number, line: string?, exited: boolean?, ended: boolean? }
-- 128 + a signal that stops a job (SIGSTOP, SIGTSTP, SIGTTIN, SIGTTOU on Linux and macOS): a suspended program's command ends
-- with one.
local STOPPED: { [number]: boolean } = {[145] = true, [146] = true, [147] = true, [148] = true, [149] = true, [150] = true}

function M.watch(): Watch
    return {states = {}, reported = {}, ended = {}}
end

-- Whether `line` runs a tern-kata agent of one of the programs: `tern-kata agent <flags> -- <program> ... @<prompt file>`. The
-- program may be quoted, as a path with a space is.
function M.covers(line: string?): boolean
    if type(line) ~= "string" or not promptfile.has(line) then return false end
    local rest = line:match("%sagent%s.-%s%-%-%s+(.*)")
    if rest == nil then return false end
    local word = rest:match("^'([^']*)'") or rest:match('^"([^"]*)"') or rest:match("^[^%s'\"]+")
    if word == nil then return false end
    local base = word:match("([^/\\]*)$") :: string
    return PROGRAMS[(string.gsub(base, "%.%w+$", ""))] == true
end

-- What a pane (`info`, a PaneInfo of Tern) says of its agent.
function M.pane(watch: Watch, info: any): Pane
    local command = info.running or (if info.exited ~= nil then info.last else nil)
    local ended = (watch.ended :: { [number]: string? })[info.pane]
    if ended and info.exited == nil then return {pane = info.pane, line = ended, ended = true} end
    return {pane = info.pane, line = if command then command.line else nil, exited = info.exited ~= nil}
end

-- A shell began `line` in `pane`. A new agent's line starts with no state of its own: the words kept are an earlier one's.
function M.started(watch: Watch, pane: number, line: string)
    -- An omp agent's line too: Tern has that one's state.
    if promptfile.has(line) and line:match("%sagent%s.-%s%-%-%s") then (watch.ended :: { [number]: string? })[pane] = nil end
    if not M.covers(line) then return end
    (watch.states :: { [number]: string? })[pane] = nil
    (watch.reported :: { [number]: boolean? })[pane] = nil
end

-- A shell's `line` ended with `status` in `pane`. True when that was an agent's end: the daemon says nothing of it.
function M.finished(watch: Watch, pane: number, line: string, status: number): boolean
    if status == 0 or STOPPED[status] or not M.covers(line) then return false end
    watch.ended[pane] = line
    return true
end

-- Whether a decoded line of `tern events` is an event. A Tern that answers the subscription with an error and ends was not heard.
function M.isEvent(event: any): boolean
    return type(event) == "table" and type(event.event) == "string"
end

-- Applies one decoded line of `tern events`. Returns the pane, its state before and the news of it when the line changed
-- something: an exit is news ("exited") but not stored, since the pane says it.
function M.apply(watch: Watch, event: any): (number?, string?, string?)
    if type(event) ~= "table" then return nil, nil, nil end
    local pane = event.pane
    if type(pane) ~= "number" or pane >= FOREIGN then return nil, nil, nil end
    local states = watch.states :: { [number]: string? }
    local old = states[pane]
    if event.event == "status_changed" then
        if type(event.state) ~= "string" then return nil, nil, nil end
        local state: string = event.state
        -- An idle with no outcome is also what Tern says of a pane that has reported nothing.
        if state == "idle" and event.outcome == nil and not watch.reported[pane] then
            state = ""
        else
            watch.reported[pane] = true
        end
        if old == state then return nil, nil, nil end
        states[pane] = state
        -- A word about another program in the shell is no news of the agent that ended there.
        if (watch.ended :: { [number]: string? })[pane] then return nil, nil, nil end
        return pane, old, state
    elseif event.event == "pane_exited" then
        watch.reported[pane] = true
        return pane, old, "exited"
    elseif event.event == "pane_closed" or event.event == "pane_hibernated" then
        states[pane] = nil
        (watch.reported :: { [number]: boolean? })[pane] = nil
        (watch.ended :: { [number]: string? })[pane] = nil
        if old == nil then return nil, nil, nil end
        return pane, old, nil
    end
    return nil, nil, nil
end

-- The window's agents: `listed`, Tern's own, and then an agent for each pane of `panes` that Tern lists none for and that runs
-- one of the programs. For those programs an exited pane reads "exited", one whose typed agent ended reads "ended", and one that
-- has not reported reads "" (no word).
-- Tern's entries of other programs are passed on as they are.
function M.agents(watch: Watch, listed: { any }, panes: { Pane }): { any }
    local byPane: { [number]: Pane } = {}
    for _, info in panes do byPane[info.pane] = info end
    local seen: { [number]: boolean } = {}
    local agents = table.create(#listed) :: { any }
    for _, agent in listed do
        seen[agent.pane] = true
        local info = byPane[agent.pane]
        local state: string = agent.state
        if M.covers(agent.command) or (info ~= nil and M.covers(info.line)) then
            if info ~= nil and (info.exited or info.ended) then
                watch.reported[agent.pane] = true
                state = if info.exited then "exited" else "ended"
            elseif state == "idle" and (watch.states[agent.pane] == "" or not watch.reported[agent.pane]) then
                state = ""
            end
        end
        if state ~= agent.state then
            agent = table.clone(agent)
            agent.state = state
        end
        table.insert(agents, agent)
    end
    for _, info in panes do
        if not seen[info.pane] and info.pane < FOREIGN and M.covers(info.line) then
            if info.exited or info.ended then watch.reported[info.pane] = true end
            local state = if info.exited then "exited" elseif info.ended then "ended" else watch.states[info.pane] or ""
            table.insert(agents, {pane = info.pane, command = info.line, state = state, last_message = ""} :: Agent)
        end
    end
    return agents
end

-- The delay before subscribing again after `failures` subscriptions in a row that printed nothing. It grows to LAST_DELAY_MS and
-- stays there: a daemon that was away for long is found again, and a Tern without the events costs one short process a minute.
function M.retryDelay(failures: number): number
    return math.min(FIRST_DELAY_MS * 2 ^ math.max(failures - 1, 0), LAST_DELAY_MS)
end

return M
