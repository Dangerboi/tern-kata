--!strict

-- The host half's snapshot question: `tern-kata snapshot --json -- <folders>`, once per look, for the folders of the panes that are
-- open now (the Kata sidebar's data: each folder's Binding and the ready Issues of the Projects they name, and the kata agents of this host with their Issue refs, which
-- `snapshot` reads from agents.json). It is asked when a pane has a folder, and once with no folder at all
-- (`snapshot --json`) until an answer has told this host's id, so the host half can name its state before it pushes any. This file holds no Tern calls, so `luau test/readyquestion_test.luau` tests it outside Tern; host.luau
-- gives it `tern.pane.list`, `tern.json` and the push.
--
-- The folders are read from the pane list at each look: a pane open before the plugin loaded counts, a closed pane's folder is
-- not asked about again, and nothing accumulates. The answer replaces the snapshot's `bindings` and `ready` sections and what it says of `agents`
-- together (host.luau keeps the agents it has seen start beside them).
-- When a read fails the last good lists stay, with status "stale"; an older binary (it exits 2 on a `snapshot` it does not know)
-- says "outdated".

local promptfile = require("./promptfile")
local questions = require("./questions")
local snapshot = require("./snapshot")

local M = {}

M.NAME = "snapshot"
M.LIMIT_MS = 10000
-- More folders than this are not asked about (a command line has a length limit, and the push a size ceiling): the first by path.
M.MAX_FOLDERS = 32
-- An older binary reads `snapshot` as an Issue ref and exits with a usage error.
local USAGE = 2

export type Pane = { cwd: string? }
export type Env = {
    -- The panes of this host (`tern.pane.list`).
    panes: () -> { Pane },
    json: snapshot.Json,
    -- Sets the snapshot's three sections together; nil takes them away (of `agents`, what the binary said). `host` is this host's id as the binary last told it (nil until
    -- it has): it is never taken away, for the host stays the same host while no pane has a folder.
    set: (bindings: snapshot.Bindings?, ready: { [string]: snapshot.ReadyProject }?, agents: { [string]: string }?, host: string?) -> (),
    log: questions.Log,
    warn: (line: string) -> (),
}

local function last_line(text: string): string
    local line = ""
    for l in text:gmatch("[^\r\n]+") do line = l end
    return line
end

-- The distinct folders of `panes`, sorted, at most MAX_FOLDERS.
function M.folders(panes: { Pane }): { string }
    local seen: { [string]: boolean } = {}
    local list: { string } = {}
    for _, pane in panes do
        local cwd = pane.cwd
        if cwd ~= nil and cwd ~= "" and not seen[cwd] then
            seen[cwd] = true
            table.insert(list, cwd)
        end
    end
    table.sort(list)
    while #list > M.MAX_FOLDERS do table.remove(list) end
    return list
end

-- The snapshot of a `snapshot --json` output decoded: nil when it is not one.
local function read(decoded: any): (snapshot.Bindings?, { [string]: snapshot.ReadyProject }?, { [string]: string }?)
    if type(decoded) ~= "table" or type(decoded.Folders) ~= "table" then return nil, nil, nil end
    local folders: { [string]: snapshot.FolderBinding } = {}
    for _, row in decoded.Folders do
        if type(row) ~= "table" or type(row.Folder) ~= "string" then continue end
        local project = if type(row.Project) == "string" and row.Project ~= "" then row.Project else nil
        local err = if type(row.Err) == "string" and row.Err ~= "" then row.Err else nil
        folders[row.Folder] = { project = project, err = err }
    end
    local ready: { [string]: snapshot.ReadyProject } = {}
    if type(decoded.Projects) == "table" then
        for _, row in decoded.Projects do
            if type(row) ~= "table" or type(row.Project) ~= "string" then continue end
            local issues: { snapshot.ReadyIssue } = {}
            if type(row.Ready) == "table" then
                for _, issue in row.Ready do
                    if type(issue) ~= "table" or type(issue.ShortID) ~= "string" then continue end
                    local priority = if type(issue.Priority) == "number" then issue.Priority else nil
                    table.insert(issues, { id = issue.ShortID, title = if type(issue.Title) == "string" then issue.Title else "", priority = priority })
                end
            end
            ready[row.Project] = {
                total = if type(row.ReadyTotal) == "number" then row.ReadyTotal else #issues, issues = issues, onDaemon = row.OnDaemon == true,
            }
        end
    end
    -- Each agent's prompt file, named by its key, to its Issue ref, and its block to that key (promptfile.command); an agent with no
    -- prompt file has no key and is left out.
    local agents: { [string]: string } = {}
    if type(decoded.Agents) == "table" then
        for _, row in decoded.Agents do
            if type(row) ~= "table" or type(row.IssueRef) ~= "string" or row.IssueRef == "" then continue end
            local key = promptfile.key(if type(row.PromptFile) == "string" then row.PromptFile else nil)
            if key == nil then continue end
            agents[key] = row.IssueRef
            if type(row.Block) == "string" and row.Block ~= "" then agents[promptfile.blockKey(row.Block)] = key end
        end
    end
    return { folders = folders, status = "ok" }, ready, if next(agents) ~= nil then agents else nil
end

-- Tells `set` there is no tern-kata to ask: the sidebar says so.
function M.missing(set: (bindings: snapshot.Bindings?, ready: { [string]: snapshot.ReadyProject }?, agents: { [string]: string }?, host: string?) -> ())
    set({ folders = {}, status = "missing" }, nil, nil)
end

function M.question(env: Env): questions.Question
    local bindings: snapshot.Bindings? = nil
    local ready: { [string]: snapshot.ReadyProject }? = nil
    local agents: { [string]: string }? = nil
    local host: string? = nil
    -- An answer (not a failure) has come: this host's id is known if the binary could read it, and is not asked for again.
    local identified = false
    local look_folders: { string } = {}
    -- How many folders the question in flight asked about: an answer to one with none says the host's id and nothing of Bindings.
    local asked_folders = 0

    local function failed(why: string)
        if questions.failed(env.log, M.NAME, why) then
            env.warn("tern-kata: could not read the ready Issues for the Kata sidebar (" .. why .. "); keeping the last lists")
        end
        if asked_folders == 0 then return env.set(bindings, ready, agents, host) end
        local kept: { [string]: snapshot.FolderBinding } = if bindings ~= nil then bindings.folders else {}
        bindings = { folders = kept, status = "stale" }
        env.set(bindings, ready, agents, host)
    end

    local function handle(result: any)
        if result.timed_out then return failed("timed out") end
        if result.status == USAGE then
            if questions.failed(env.log, M.NAME, "outdated") then
                env.warn("tern-kata: the tern-kata binary has no `snapshot` (" .. last_line(result.stderr or "") .. "), so the Kata sidebar cannot list ready Issues: run `tern-kata update`")
            end
            identified = true
            if asked_folders == 0 then return env.set(bindings, ready, agents, host) end
            bindings, ready, agents = { folders = {}, status = "outdated" }, nil, nil
            return env.set(bindings, ready, agents, host)
        end
        if result.status ~= 0 then return failed("status " .. result.status .. ": " .. last_line(result.stderr or "")) end
        local ok, decoded = pcall(env.json.decode, result.stdout)
        local fresh, lists, running = nil, nil, nil
        if ok then fresh, lists, running = read(decoded) end
        if fresh == nil then return failed("unexpected output") end
        questions.succeeded(env.log, M.NAME)
        identified = true
        if type(decoded.HostID) == "string" and decoded.HostID ~= "" then host = decoded.HostID end
        if asked_folders == 0 then return env.set(bindings, ready, agents, host) end
        bindings, ready, agents = fresh, lists, running
        env.set(bindings, ready, agents, host)
    end

    return {
        name = M.NAME,
        args = { "snapshot", "--json" },
        args_now = function(): { string }
            if #look_folders == 0 then return { "snapshot", "--json" } end
            local args = { "snapshot", "--json", "--" }
            for _, folder in look_folders do table.insert(args, folder) end
            return args
        end,
        timeout_ms = M.LIMIT_MS,
        -- With no pane folder there is nothing to ask but this host's id, until an answer has told it; what was held is forgotten, once.
        when = function(_ctx: any): boolean
            look_folders = M.folders(env.panes())
            if #look_folders > 0 or not identified then
                asked_folders = #look_folders
                return true
            end
            if bindings ~= nil or ready ~= nil then
                bindings, ready, agents = nil, nil, nil
                questions.succeeded(env.log, M.NAME)
                env.set(nil, nil, nil, host)
            end
            return false
        end,
        on_answer = handle,
        on_fail = failed,
    }
end

return M
