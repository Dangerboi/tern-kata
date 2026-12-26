--!strict

-- The summary of the kata worker that the worker widget shows, built as plain data: no Tern call is made here, so the rule is
-- tested by `luau test/workersummary_test.luau`. host.luau decodes the output of `tern-kata worker status --json`
-- (internal/worker/status.go's Status, whose JSON keys are its Go field names) with `of` and renders the widget from it.

-- `uid` is the run's uid (what `tern-kata worker resume` takes), `job` its job's name, `title` its Issue's title as the run
-- started with it, `resumable` and `abandonable` whether the worker would resume or abandon it now, and `heldAt` when it was
-- held (Unix seconds, from its EndedAt); a binary from before those fields gives "", "", "", false, false and nil.
export type Held = {
    uid: string, job: string, ref: string, title: string, reason: string, resumable: boolean, abandonable: boolean, heldAt: number?,
}
-- A window of a job's spend limit: the limit and what was spent against it in dollars, and how many runs of the window reported
-- no cost, so that the sum is partial.
export type Window = { per: "day" | "week", limit: number, spent: number, unreported: number }
-- A job that has a spend limit. `shared` says a job of another Project that has one too has the same name, so a reader tells them
-- apart by `project`; it is decided here, before any job is left out of a push.
export type Spend = { uid: string, job: string, project: string, shared: boolean, windows: { Window } }
export type Summary = {
    executor: string,
    pid: number,
    -- Runs that have not ended and are not held.
    running: number,
    -- Slots summed over the worker's Projects.
    capacity: number,
    inUse: number,
    -- The held runs, in the worker's order; each reason is the worker's one-line sentence for the hold.
    held: { Held },
    -- The jobs that have a spend limit, in the worker's order; none from a binary that does not report spend.
    spend: { Spend },
}

local M = {}

local function list(value: any): { any }
    return if type(value) == "table" then value else {}
end

local function text(value: any): string
    return if type(value) == "string" then value else ""
end

local function count(value: any): number
    return if type(value) == "number" then value else 0
end

-- A run that ended has an EndedAt (the worker's zero time, year 1, when it has not); the status lists a few settled runs too, which
-- are neither running nor held.
local function ended(run: any): boolean
    local at = text(run.EndedAt)
    return at ~= "" and at:sub(1, 4) ~= "0001"
end

-- The Unix time of an RFC 3339 stamp as Go writes it (`2026-11-18T09:00:00.5+01:00`, `...Z`); nil for anything else and for
-- the worker's zero time.
function M.epoch(stamp: string): number?
    local y, mo, d, h, mi, s, rest = stamp:match("^(%d%d%d%d)%-(%d%d)%-(%d%d)T(%d%d):(%d%d):(%d%d)(.*)$")
    if y == nil or y == "0001" then return nil end
    local zone = (rest :: string):gsub("^%.%d+", "")
    local offset = 0
    if zone ~= "Z" then
        local sign, oh, om = zone:match("^([+-])(%d%d):(%d%d)$")
        if sign == nil then return nil end
        offset = ((tonumber(oh) :: number) * 60 + (tonumber(om) :: number)) * 60 * (if sign == "-" then -1 else 1)
    end
    -- Days since 1970-01-01 of a civil date (H. Hinnant's days_from_civil).
    local month = tonumber(mo) :: number
    local year = (tonumber(y) :: number) - (if month <= 2 then 1 else 0)
    local era = year // 400
    local yearOfEra = year - era * 400
    local dayOfYear = (153 * ((month + 9) % 12) + 2) // 5 + (tonumber(d) :: number) - 1
    local days = era * 146097 + yearOfEra * 365 + yearOfEra // 4 - yearOfEra // 100 + dayOfYear - 719468
    return days * 86400 + (tonumber(h) :: number) * 3600 + (tonumber(mi) :: number) * 60 + (tonumber(s) :: number) - offset
end

local function windows(value: any): { Window }
    local out: { Window } = {}
    for _, window in list(value) do
        if type(window) ~= "table" or (window.Per ~= "day" and window.Per ~= "week") or count(window.Limit) <= 0 then continue end
        table.insert(out, { per = window.Per, limit = window.Limit, spent = count(window.Spent), unreported = count(window.Unreported) })
    end
    return out
end

-- The spend of every Project's limited jobs. Go encodes an empty list as null, which `list` reads as none.
local function spends(projects: any): { Spend }
    local out: { Spend } = {}
    local projectOf: { [string]: string } = {}
    local shared: { [string]: boolean } = {}
    for _, project in list(projects) do
        if type(project) ~= "table" then continue end
        local name = text(project.Name)
        for _, job in list(project.Spent) do
            if type(job) ~= "table" then continue end
            local limits = windows(job.Windows)
            if #limits == 0 then continue end
            local jobName = text(job.Name)
            if projectOf[jobName] == nil then
                projectOf[jobName] = name
            elseif projectOf[jobName] ~= name then
                shared[jobName] = true
            end
            table.insert(out, { uid = text(job.UID), job = jobName, project = name, shared = false, windows = limits })
        end
    end
    for _, spend in out do spend.shared = shared[spend.job] == true end
    return out
end

function M.of(status: any): Summary?
    if type(status) ~= "table" or type(status.PID) ~= "number" then return nil end
    local summary: Summary = {
        executor = text(status.Executor),
        pid = status.PID,
        running = 0,
        capacity = 0,
        inUse = 0,
        held = {},
        spend = spends(status.Projects),
    }
    for _, project in list(status.Projects) do
        if type(project) ~= "table" then continue end
        summary.capacity += count(project.Capacity)
        summary.inUse += count(project.InUse)
    end
    for _, run in list(status.Runs) do
        if type(run) ~= "table" then continue end
        -- A held run has an EndedAt too (its outcome's time), so Held is tested before ended.
        if run.Held == true then
            -- HoldLine is the worker's own sentence for the hold; a binary from before it existed gives only the code.
            local reason = text(run.HoldLine)
            if reason == "" then reason = text(run.Hold) end
            table.insert(summary.held, {
                uid = text(run.UID), job = text(run.Job), ref = text(run.Issue), title = text(run.IssueTitle), reason = reason,
                resumable = run.Resumable == true, abandonable = run.Abandonable == true, heldAt = M.epoch(text(run.EndedAt)),
            })
        elseif not ended(run) then
            summary.running += 1
        end
    end
    return summary
end

return M
