--!strict

-- The Kata sidebar's Waiting on you section, as plain data: the kata agents that wait for you, newest wait first, each with its Issue ref,
-- the first line of what it asks and how long it has waited. No Tern call is made here, so `luau test/waitingmodel_test.luau` tests it.
-- window.luau gives it what it sees of its agents (what Go to waiting agent reads: the rule is waitingagents.luau's) and the host half's
-- `agents` section (snapshot.luau), which names each agent's Issue.

local promptfile = require("./promptfile")
local waitingagents = require("./waitingagents")
local widgets = require("./widgets")
local workerhold = require("./workerhold")

local M = {}

-- The longest the text of a row is.
M.TEXT_CHARS = 80
-- The ref of a kata agent whose prompt file the host has named no ref for yet (the push is behind the agent by up to a poll).
M.UNKNOWN_REF = "agent"
-- What the text says for an agent that has not said what it waits on, and the age of one the window did not see begin to wait.
M.NO_TEXT = "Waiting for you"
M.NO_AGE = "—"

-- An agent as the window lists it, with what it last asked (waitingtext.luau); `command` is nil when Tern lists no command line.
export type Input = { pane: number, command: string?, state: string, message: string }
export type Row = { pane: number, ref: string, text: string, age: string }
-- What the window keeps of its agents between events: the agents, the order of their moves into waiting and when each began (see `rows`).
-- `own` is the `agents` section of this machine's own host as it is now, which names an agent listed with no command line.
export type Watch = { agents: { Input }, order: { [number]: number }, since: { [number]: number }, own: { [string]: string }? }

local function firstLine(message: string): string
    for line in message:gmatch("[^\r\n]+") do
        local trimmed = line:match("^%s*(.-)%s*$") :: string
        if trimmed ~= "" then return widgets.cut(trimmed, M.TEXT_CHARS) end
    end
    return M.NO_TEXT
end

-- The rows for `agents`: `order` numbers each pane's move into waiting (waitingagents.luau), `since` is the time (Unix seconds) at which
-- this window saw each pane begin to wait (nil for one that waited before it loaded), `refs` the `agents` section, `now` the time
-- and `own` the own host's `agents` section. An agent with no command line that `own` does not name has no row.
function M.rows(agents: { Input }, order: { [number]: number }, since: { [number]: number }, refs: { [string]: string }, now: number,
    own: { [string]: string }?): { Row }
    local byPane: { [number]: Input } = {}
    local list: { waitingagents.Agent } = {}
    local commands: { [number]: string? } = {}
    for _, agent in agents do
        byPane[agent.pane] = agent
        commands[agent.pane] = promptfile.command(agent.command, agent.pane, own)
        table.insert(list, { pane = agent.pane, command = commands[agent.pane], state = agent.state })
    end
    local rows: { Row } = {}
    for _, pane in waitingagents.waiting(list, order, promptfile.has) do
        local agent = byPane[pane]
        local key = promptfile.key(commands[pane])
        local at = since[pane]
        table.insert(rows, {
            pane = pane,
            ref = (if key ~= nil then refs[key] else nil) or M.UNKNOWN_REF,
            text = firstLine(agent.message),
            age = if at ~= nil then workerhold.age(at, now) else M.NO_AGE,
        })
    end
    return rows
end

return M
