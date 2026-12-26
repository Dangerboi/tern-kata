--!strict

-- The snapshot of host state the Host state push carries to windows, as plain data: no Tern call is made here, so the rules are
-- tested by `luau test/snapshot_test.luau`. The host half (host.luau) builds a `Snapshot` and hands the window's
-- `cx:open` a url made by `encode`; the window half (window.luau) claims the url, reads it with `decode`, and starts from the
-- copy in `tern.kv` (`cut` writes it, `read` reads it back). JSON is not done here (Tern has `tern.json`, a test its own
-- stand-in): the functions that need it take it as `json`.
--
-- The url is `tern-kata:state?v=<VERSION>&h=<the host's id, percent-encoded>&d=<the snapshot as JSON, percent-encoded>`; `h` is left
-- out while the host's id is unknown (no binary to ask, a failed ask, a binary before ids). The id sits outside `d` so a window keys
-- a push by its host, and tells a repeat from the last push of that key by the `d` text alone, without decoding it. A window without
-- this plugin's window half drops the url (Tern logs "no plugin claimed the link" and shows nothing), so the push is safe to send to
-- every window. A version the reader does not know is ignored, whole.
--
-- A snapshot is a set of sections, each a field of the table (`worker`, `bindings`, `agents` and `ready`). A section is one entry of `SECTIONS`: how it is
-- cut to what the push may carry, how a value read back is checked, and how one unit of it is shed when the encoding is over
-- MAX_BYTES. A new section is a new entry there and a field in `Snapshot`; no existing section or reader changes. A field the
-- table has no section for is left out, and a section that fails its check is dropped without taking the others.

local widgets = require("./widgets")
local workersummary = require("./workersummary")

local M = {}

M.VERSION = 1
M.PREFIX = "tern-kata:state"
-- The `tern.kv` key of the copy of the snapshot the host half writes, which a window on the session host's machine starts from.
M.KV_KEY = "state.snapshot"
-- What one encoded snapshot may weigh in JSON, before percent-encoding. Tern documents no limit on a url, and a window decodes it
-- inside the 50 ms a link route has.
M.MAX_BYTES = 32768
-- Held runs a snapshot carries; the rest are counted in `heldMore`.
M.MAX_HELD = 40
-- Jobs with a spend limit a snapshot carries; the rest are counted in `spendMore`.
M.MAX_SPEND = 12
M.TITLE_CHARS = 80
-- Ready Issues a Project lists (the same cut the `snapshot` subcommand makes).
M.MAX_READY = 20
M.STATUSES = { ok = true, stale = true, outdated = true, missing = true }
M.REASON_CHARS = 300
M.NAME_CHARS = 80
M.PATH_CHARS = 120

export type Held = workersummary.Held
export type Spend = workersummary.Spend
-- The worker's summary as the push carries it: `heldMore` held runs came after the last of `held` and were left out (a summary
-- to be sent has none left out yet, so it may leave `heldMore` unset; one read back always has it). `spend` and `spendMore` are
-- the same for the jobs that have a spend limit.
export type Worker = {
    executor: string, pid: number, running: number, capacity: number, inUse: number, held: { Held }, heldMore: number?,
    spend: { Spend }?, spendMore: number?,
}

-- What the Kata sidebar and the commands that name the focused folder's Project read (focusproject.luau is the one reader):
--   `bindings`: the Binding of each pane folder the host asked about (`tern-kata snapshot --json`), by the folder's path as Tern
--     gives it, and how far to trust them. A folder is bound (`project`), unbound (neither field) or has a Binding that could not be read
--     (`err`); a folder not in the table has not been asked about yet. `status` is "ok", "stale" (the last read failed and these are the
--     last good ones, or none), "outdated" (the tern-kata binary has no `snapshot`) or "missing" (no binary).
--   `ready`: for each Project a bound folder names, by the Project's name, its ready Issues in kata's priority order, at most
--     MAX_READY of them, `total` counting every ready Issue; `onDaemon` is false for a Project the daemon does not list.
-- A row's `id` is the Issue's short id: the ref the Pane opens is `<Project>/<id>`.
export type FolderBinding = { project: string?, err: string? }
export type Bindings = { folders: { [string]: FolderBinding }, status: string }
export type ReadyIssue = { id: string, title: string, priority: number? }
export type ReadyProject = { total: number, issues: { ReadyIssue }, onDaemon: boolean }
-- `agents`: the kata agents of the session host, each prompt file's key (promptfile.key) to the ref of the Issue the agent works on
--   (`<Project>#<short id>`); the window joins it to its own agents by their command line (the Waiting on you section). Each agent's
--   block (promptfile.blockKey) also maps to its prompt file's key, for an agent Tern lists with no command line.
--- `host`: the id of the host the snapshot is of (tern-kata's host id, ADR-0018), so a window that shows panes of several hosts keeps their
--   states apart; absent from a host plugin before ids, whose state is then the window's only one.
export type Snapshot = { host: string?, worker: Worker?, bindings: Bindings?, ready: { [string]: ReadyProject }?, agents: { [string]: string }? }

export type Json = { encode: (any) -> string, decode: (string) -> any }

type Section = {
    name: string,
    -- The value as the push may carry it, or nil to carry none; takes a value of the section's own type.
    cut: (value: any) -> any?,
    -- A value read back (decoded JSON, or `tern.kv`'s copy) as the section's type, or nil when it is not one.
    clean: (value: any) -> any?,
    -- Drops one unit of an encoded value, the least useful; false when there is nothing left to drop.
    shed: (value: any) -> boolean,
}

local function text(value: any): string
    return if type(value) == "string" then value else ""
end

local function whole(value: any): number
    return if type(value) == "number" and value == value and value >= 0 then value else 0
end

local function list(value: any): { any }
    return if type(value) == "table" then value else {}
end

local function cutHeld(run: Held): Held
    return {
        uid = run.uid, job = widgets.cut(run.job, M.NAME_CHARS), ref = widgets.cut(run.ref, M.NAME_CHARS),
        title = widgets.cut(run.title, M.TITLE_CHARS), reason = widgets.cut(run.reason, M.REASON_CHARS),
        resumable = run.resumable, abandonable = run.abandonable, heldAt = run.heldAt,
    }
end

local function cutSpend(spend: Spend): Spend
    return {
        uid = spend.uid, job = widgets.cut(spend.job, M.NAME_CHARS), project = widgets.cut(spend.project, M.NAME_CHARS),
        shared = spend.shared, windows = spend.windows,
    }
end

local function cutWorker(value: any): any?
    local summary = value :: Worker
    local held: { Held } = {}
    for index = 1, math.min(#summary.held, M.MAX_HELD) do table.insert(held, cutHeld(summary.held[index])) end
    local spends = summary.spend or {}
    local spend: { Spend } = {}
    for index = 1, math.min(#spends, M.MAX_SPEND) do table.insert(spend, cutSpend(spends[index])) end
    return {
        executor = widgets.cut(summary.executor, M.NAME_CHARS), pid = summary.pid, running = summary.running,
        capacity = summary.capacity, inUse = summary.inUse, held = held,
        heldMore = (summary.heldMore or 0) + #summary.held - #held,
        spend = spend, spendMore = (summary.spendMore or 0) + #spends - #spend,
    }
end

local function cleanSpend(value: any): { Spend }
    local out: { Spend } = {}
    for _, spend in list(value) do
        if type(spend) ~= "table" then continue end
        local windows: { workersummary.Window } = {}
        for _, window in list(spend.windows) do
            if type(window) ~= "table" or (window.per ~= "day" and window.per ~= "week") or whole(window.limit) == 0 then continue end
            table.insert(windows, { per = window.per, limit = window.limit, spent = whole(window.spent), unreported = whole(window.unreported) })
        end
        if #windows == 0 then continue end
        table.insert(out, {
            uid = text(spend.uid), job = text(spend.job), project = text(spend.project), shared = spend.shared == true, windows = windows,
        })
    end
    return out
end

local function cleanWorker(value: any): any?
    if type(value) ~= "table" or type(value.executor) ~= "string" or type(value.pid) ~= "number" then return nil end
    local held: { Held } = {}
    for _, run in list(value.held) do
        if type(run) ~= "table" then continue end
        table.insert(held, {
            uid = text(run.uid), job = text(run.job), ref = text(run.ref), title = text(run.title), reason = text(run.reason),
            resumable = run.resumable == true, abandonable = run.abandonable == true,
            heldAt = if type(run.heldAt) == "number" then run.heldAt else nil,
        })
    end
    local worker: Worker = {
        executor = value.executor, pid = value.pid, running = whole(value.running), capacity = whole(value.capacity),
        inUse = whole(value.inUse), held = held, heldMore = whole(value.heldMore),
        spend = cleanSpend(value.spend), spendMore = whole(value.spendMore),
    }
    return worker
end

local function shedWorker(value: any): boolean
    local worker = value :: Worker
    -- Spend goes first: a held run waits for the user, a meter only informs.
    local spend = worker.spend
    if spend ~= nil and #spend > 0 then
        table.remove(spend)
        worker.spendMore = (worker.spendMore or 0) + 1
        return true
    end
    if #worker.held == 0 then return false end
    table.remove(worker.held)
    worker.heldMore = (worker.heldMore or 0) + 1
    return true
end

local function cutBindings(value: any): any?
    local bindings = value :: Bindings
    local folders: { [string]: FolderBinding } = {}
    for folder, binding in bindings.folders do
        folders[folder] = {
            project = binding.project, err = if binding.err ~= nil then widgets.cut(binding.err, M.REASON_CHARS) else nil,
        }
    end
    return { folders = folders, status = bindings.status }
end

local function cleanBindings(value: any): any?
    if type(value) ~= "table" or M.STATUSES[value.status] ~= true then return nil end
    local folders: { [string]: FolderBinding } = {}
    for folder, binding in list(value.folders) do
        if type(folder) ~= "string" or type(binding) ~= "table" then continue end
        local project, err = text(binding.project), text(binding.err)
        folders[folder] = { project = if project ~= "" then project else nil, err = if err ~= "" then err else nil }
    end
    local bindings: Bindings = { folders = folders, status = value.status }
    return bindings
end

local function cutReady(value: any): any?
    local ready: { [string]: ReadyProject } = {}
    for name, project in value :: { [string]: ReadyProject } do
        local issues: { ReadyIssue } = {}
        for index = 1, math.min(#project.issues, M.MAX_READY) do
            local issue = project.issues[index]
            table.insert(issues, { id = widgets.cut(issue.id, M.NAME_CHARS), title = widgets.cut(issue.title, M.TITLE_CHARS), priority = issue.priority })
        end
        ready[name] = { total = project.total, issues = issues, onDaemon = project.onDaemon }
    end
    return ready
end

local function cleanReady(value: any): any?
    if type(value) ~= "table" then return nil end
    local ready: { [string]: ReadyProject } = {}
    for name, project in value do
        if type(name) ~= "string" or type(project) ~= "table" then continue end
        local issues: { ReadyIssue } = {}
        for _, row in list(project.issues) do
            if type(row) ~= "table" or type(row.id) ~= "string" or row.id == "" then continue end
            table.insert(issues, { id = row.id, title = text(row.title), priority = if type(row.priority) == "number" then row.priority else nil })
        end
        ready[name] = { total = whole(project.total), issues = issues, onDaemon = project.onDaemon == true }
    end
    return ready
end

-- Drops the last row of the Project with the most rows (the first by name among equals): the lists lose rows evenly, and the
-- `total` of each still says how many there are.
local function shedReady(value: any): boolean
    local ready = value :: { [string]: ReadyProject }
    local longest: string? = nil
    for name, project in ready do
        if #project.issues == 0 then continue end
        local best = if longest ~= nil then ready[longest] else nil
        if best == nil or #project.issues > #best.issues or #project.issues == #best.issues and name < (longest :: string) then longest = name end
    end
    if longest == nil then return false end
    table.remove(ready[longest].issues)
    return true
end

local function cutAgents(value: any): any?
    local agents: { [string]: string } = {}
    for key, ref in value :: { [string]: string } do agents[widgets.cut(key, M.PATH_CHARS)] = widgets.cut(ref, M.NAME_CHARS) end
    return agents
end

local function cleanAgents(value: any): any?
    if type(value) ~= "table" then return nil end
    local agents: { [string]: string } = {}
    for key, ref in value do
        if type(key) == "string" and key ~= "" and type(ref) == "string" and ref ~= "" then agents[key] = ref end
    end
    return agents
end

-- Drops the agent whose key sorts last.
local function shedAgents(value: any): boolean
    local agents = value :: { [string]: string }
    local last: string? = nil
    for key in agents do
        if last == nil or key > last then last = key end
    end
    if last == nil then return false end
    agents[last] = nil
    return true
end

local function cutHost(value: any): any?
    return widgets.cut(tostring(value), M.NAME_CHARS)
end

local function cleanHost(value: any): any?
    if type(value) ~= "string" or value == "" then return nil end
    return value
end

-- In the order a snapshot's fields are written; the last section sheds first.
local SECTIONS: { Section } = {
    { name = "host", cut = cutHost, clean = cleanHost, shed = function(_value: any): boolean return false end },
    { name = "worker", cut = cutWorker, clean = cleanWorker, shed = shedWorker },
    { name = "bindings", cut = cutBindings, clean = cleanBindings, shed = function(_value: any): boolean return false end },
    { name = "agents", cut = cutAgents, clean = cleanAgents, shed = shedAgents },
    { name = "ready", cut = cutReady, clean = cleanReady, shed = shedReady },
}

-- The snapshot as the push and `tern.kv` carry it: versioned, every section cut, none over MAX_BYTES once encoded as JSON (the
-- sections shed their least useful units, the last section first, until it fits). `json` measures it.
function M.cut(snap: Snapshot, json: Json?): { [string]: any }
    local out: { [string]: any } = { v = M.VERSION }
    for _, section in SECTIONS do
        local value = (snap :: any)[section.name]
        if value ~= nil then out[section.name] = section.cut(value) end
    end
    if json == nil then return out end
    local size = #json.encode(out)
    for index = #SECTIONS, 1, -1 do
        local section = SECTIONS[index]
        while size > M.MAX_BYTES and out[section.name] ~= nil and section.shed(out[section.name]) do
            size = #json.encode(out)
        end
    end
    return out
end

-- The snapshot of a value read back: decoded JSON or `tern.kv`'s copy. nil for anything that is not a snapshot of a version this
-- reader knows.
function M.read(value: any): Snapshot?
    if type(value) ~= "table" or value.v ~= M.VERSION then return nil end
    local snap: { [string]: any } = {}
    for _, section in SECTIONS do
        if value[section.name] ~= nil then snap[section.name] = section.clean(value[section.name]) end
    end
    return snap :: Snapshot
end

-- Percent-encodes every byte but the unreserved ones, so the JSON travels as one query value; and back. A `%` not followed by two
-- hex digits stays as it is.
function M.escape(raw: string): string
    return (raw:gsub("[^%w%-_.~]", function(c: string): string return string.format("%%%02X", string.byte(c)) end))
end

function M.unescape(encoded: string): string
    return (encoded:gsub("%%(%x%x)", function(hex: string): string return string.char(tonumber(hex, 16) :: number) end))
end

-- Whether a link is a state url; a prefix test, since the window half asks it of every link clicked in Tern.
function M.claims(url: string): boolean
    local prefix = M.PREFIX .. "?"
    return url:sub(1, #prefix) == prefix
end

-- The url that carries `text`, a snapshot's `cut` as JSON, for the host `host` (nil or "": its id is not known).
function M.url(text: string, host: string?): string
    local id = if host ~= nil and host ~= "" then "&h=" .. M.escape(host) else ""
    return M.PREFIX .. "?v=" .. M.VERSION .. id .. "&d=" .. M.escape(text)
end

function M.encode(snap: Snapshot, json: Json): string
    local cut = M.cut(snap, json)
    return M.url(json.encode(cut), cut.host)
end

-- The host id a state url names outside its payload, or nil when it names none.
function M.hostOf(url: string): string?
    local id = url:match("[?&]h=([^&]*)")
    if id == nil or id == "" then return nil end
    return M.unescape(id)
end

-- The payload text of a state url as it travels (percent-encoded JSON), or nil when it has none: what two pushes are compared by.
function M.payloadOf(url: string): string?
    return url:match("[?&]d=([^&]*)")
end

-- The snapshot a state url carries; nil when it is not one, names a version this reader does not know, or its JSON is not a
-- snapshot. The version is read before the JSON is decoded.
function M.decode(url: string, json: Json): Snapshot?
    if not M.claims(url) then return nil end
    local version = url:match("[?&]v=(%d+)")
    if tonumber(version) ~= M.VERSION then return nil end
    local data = M.payloadOf(url)
    if data == nil then return nil end
    local ok, decoded = pcall(json.decode, M.unescape(data))
    if not ok then return nil end
    return M.read(decoded)
end

return M
