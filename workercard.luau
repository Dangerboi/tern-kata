--!strict

-- What the mounted worker widget and its card show, built from the worker section of a snapshot as plain data: no Tern call is
-- made here, so the rule is tested by `luau test/workercard_test.luau`. window.luau gives the model to the `[ui.worker]` bundle
-- (ui-worker.luau), which only draws it. The hold words and the age text are workerhold.luau's, shared with the host-drawn
-- widget (workerwidget.luau); unlike that widget's Tern card, this one has no row limit and no wrapping, so a reason is whole and every
-- held run has its row.

local snapshot = require("./snapshot")
local workerhold = require("./workerhold")

local M = {}

-- A held run's ages are minutes at the finest, so a model is built again once a minute while runs are held.
local TICK_MS = 60000

-- `action` is the button the run takes: Resume when the worker would resume it, Abandon when it would only abandon it, none
-- while it would take neither (its hold is still being reported, or its agent's process is still there).
export type Row = {
    uid: string,
    -- The Issue's ref, shown as a chip beside its title; nil when the run has no title, which the ref then stands in for.
    chip: string?,
    title: string,
    -- Its job and how long it has been held: "review · 2h".
    byline: string,
    reason: string,
    action: ("resume" | "abandon")?,
}

export type Model = {
    -- The widget's text: "2 running", "1 held" or "idle".
    text: string,
    tone: "warning" | "muted",
    -- Slots in use over slots, 0 to 1, for the ring.
    value: number,
    rows: { Row },
    -- Held runs the push left out after the last row.
    more: number,
    -- The card's last line: which worker this is, and what it is doing ("1 running · 2 of 4 slots").
    footer: { name: string, activity: string },
}

local function row(run: snapshot.Held, now: number): Row
    local titled = run.title ~= ""
    local byline = if run.job ~= "" then run.job else "Held"
    if run.heldAt ~= nil then byline ..= " · " .. workerhold.age(run.heldAt, now) end
    local ref = if run.ref ~= "" then run.ref else "no Issue"
    return {
        uid = run.uid,
        chip = if titled and run.ref ~= "" then ref else nil,
        title = if titled then run.title else ref,
        byline = byline,
        reason = workerhold.words(run.reason),
        action = if run.resumable then "resume" elseif run.abandonable then "abandon" else nil,
    }
end

-- The model for the worker section of a snapshot at `now` (Unix seconds); nil when there is no worker, which takes the widget away.
function M.of(worker: snapshot.Worker?, now: number): Model?
    if worker == nil then return nil end
    local rows: { Row } = {}
    for _, run in worker.held do table.insert(rows, row(run, now)) end
    local more = worker.heldMore or 0
    local held = #worker.held + more
    local activity = if worker.running > 0 then worker.running .. " running" else "idle"
    if worker.capacity > 0 then activity ..= " · " .. worker.inUse .. " of " .. worker.capacity .. " slots" end
    return {
        text = if held > 0 then held .. " held" elseif worker.running > 0 then worker.running .. " running" else "idle",
        tone = if held > 0 then "warning" else "muted",
        value = if worker.capacity > 0 then worker.inUse / worker.capacity else 0,
        rows = rows,
        more = more,
        footer = { name = if worker.executor ~= "" then worker.executor else "Worker", activity = activity },
    }
end

-- How long until the model is built again for the clock: a minute while runs are held, never otherwise.
function M.tick(worker: snapshot.Worker?): number?
    if worker == nil or #worker.held == 0 then return nil end
    return TICK_MS
end

return M
