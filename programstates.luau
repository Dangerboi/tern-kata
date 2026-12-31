--!strict

-- The state of the Claude Code, pi and Codex agents of this machine, from the session daemon: `tern events --filter
-- status_changed` prints a line for every running pane as it subscribes, then one at each change. It says working, waiting and
-- idle only. Whether an agent exited is read from its pane (`M.line`), never kept from the daemon: an exit that no
-- subscription saw is still seen, and a program run again in the same block has no exit left over. The daemon prints nothing for
-- such a run while its own word is unchanged, so the last word is kept across the exit. Tern's `cx.agents:list()` has the agent
-- blocks (a block started with a command) but no program typed into a shell; this adds those. internal/data/agent_states.go
-- does the same for the host half, with no window. Plain data, no Tern call, so `luau test/programstates_test.luau` tests it.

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
-- idle too. `reported` says which panes have reported, and outlives a subscription.
-- `gone` is the agent line of each shell pane whose agent ended, until an agent's line runs there again.
export type Watch = { states: { [number]: string }, reported: { [number]: boolean }, gone: { [number]: string } }
export type Agent = { pane: number, command: string?, state: string, last_message: string? }
export type Pane = { pane: number, line: string?, exited: boolean? }
-- 128 + a signal that stops a job (SIGSTOP, SIGTSTP, SIGTTIN, SIGTTOU on Linux and macOS): a suspended program's command ends
-- with one.
local STOPPED: { [number]: boolean } = {[145] = true, [146] = true, [147] = true, [148] = true, [149] = true, [150] = true}

function M.watch(): Watch
    return {states = {}, reported = {}, gone = {}}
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

-- The command line a pane stands for, and whether its program is gone. An agent typed into a shell that still runs has no exit:
-- it is gone when the shell says its line ended and it was not merely suspended. fish ends a suspended job with status 0.
function M.line(info: any): (string?, boolean)
    local running, last = info.running, info.last
    if running then return running.line, info.exited ~= nil end
    if info.exited ~= nil then return if last then last.line else nil, true end
    if last == nil or STOPPED[last.status] or not M.covers(last.line) then return nil, false end
    -- A line started in the background (`&`) ends at once and its program runs on.
    if last.line:match("[^&]&[!|]?%s*$") then return nil, false end
    if last.status == 0 and (info.program or ""):match("fish$") then return nil, false end
    return last.line, true
end

-- What a pane (`info`, a PaneInfo of Tern) says of its agent. The end of a line typed into a shell is kept: the pane says it
-- only until the next command.
function M.pane(watch: Watch, info: any): Pane
    local line, gone = M.line(info)
    if info.exited == nil then
        local ended = watch.gone :: { [number]: string? }
        if M.covers(line) then
            ended[info.pane] = if gone then line else nil
        elseif ended[info.pane] then
            line, gone = ended[info.pane], true
        end
    end
    return {pane = info.pane, line = line, exited = gone}
end

-- A shell began `line` in `pane`. A new agent's line starts with no state of its own: the words kept are an earlier one's.
function M.started(watch: Watch, pane: number, line: string)
    if not M.covers(line) then return end
    local states, reported = watch.states :: { [number]: string? }, watch.reported :: { [number]: boolean? }
    local ended = watch.gone :: { [number]: string? }
    states[pane], reported[pane], ended[pane] = nil, nil, nil
end

-- A shell's `line` ended in `pane`, which runs `program`. True when that left an agent gone: the daemon says nothing of it.
function M.finished(watch: Watch, pane: number, program: string?, line: string, status: number): boolean
    local said = M.pane(watch, {pane = pane, program = program, last = {line = line, status = status}})
    return M.covers(line) and said.exited == true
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
        return pane, old, state
    elseif event.event == "pane_exited" then
        watch.reported[pane] = true
        return pane, old, "exited"
    elseif event.event == "pane_closed" or event.event == "pane_hibernated" then
        states[pane] = nil
        (watch.reported :: { [number]: boolean? })[pane] = nil
        (watch.gone :: { [number]: string? })[pane] = nil
        if old == nil then return nil, nil, nil end
        return pane, old, nil
    end
    return nil, nil, nil
end

-- The window's agents: `listed`, Tern's own, and then an agent for each pane of `panes` that Tern lists none for and that runs
-- one of the programs. For those programs an exited pane reads "exited", and one that has not reported reads "" (no word).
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
            if info ~= nil and info.exited then
                watch.reported[agent.pane] = true
                state = "exited"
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
            if info.exited then watch.reported[info.pane] = true end
            local state = if info.exited then "exited" else watch.states[info.pane] or ""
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
