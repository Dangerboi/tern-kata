--!strict

-- The kata worker widget as plain data: its id, name, icon, styles and the commands a click runs, and what it shows for a
-- summary. No Tern call is made here, so the rule is tested by `luau test/workerwidget_test.luau`. host.luau (header) says
-- which half draws it; both halves register the `spec` below.

local workersummary = require("./workersummary")
local widgets = require("./widgets")

type Summary = workersummary.Summary

local M = {}

M.ID = "worker"
M.NAME = "kata worker"

-- The ids of the window commands a click runs; window.luau registers the commands under these ids.
M.OPEN_ID = "open"
M.SHOW_HELD_ID = "show-held-runs"
-- The ids of the buttons on a held run's card row; host.luau handles their `widget_action`, whose `row` is the run's uid.
M.RESUME_ID = "resume"
M.ABANDON_ID = "abandon"

-- Tern keeps a hover card's first 32 rows and leaves out a row whose label or text runs over 200 characters.
local CARD_ROWS = 32
local CARD_CHARS = 200
-- A card row's id, which a button needs, is 1 to 64 characters.
local ROW_ID_CHARS = 64
-- Tern draws each card row on one line and cuts it with an ellipsis. A row without a label spans the card (272 px of sans
-- text on 0.9.27, about 49 average characters), so a hold reason is wrapped by words at REASON_CHARS onto at most
-- REASON_LINES such rows. A job name, which a run's second row starts with, and the executor in the footer are cut at JOB_CHARS.
local REASON_CHARS = 44
local REASON_LINES = 3
local JOB_CHARS = 24

-- The words for a hold code, the Lua twin of `HoldWords` in internal/cronjob/words.go; a code from a newer kata stays as it is.
local HOLD_WORDS: { [string]: string } = {
    agent_quota = "Quota reached",
    agent_login = "Login required",
    interrupted = "Interrupted",
    launch_unproven = "Launch not confirmed",
    no_receipt = "No receipt from the agent",
    group_unproven = "Process group not confirmed",
    invalid_prompt = "Invalid prompt",
    execution_error = "Execution error",
    admission_rejected = "Admission rejected",
    create_rejected = "Create rejected",
    execution_not_enabled = "Not allowed to run here",
    inputs_unavailable = "Inputs unavailable",
    invalid_inputs = "Invalid inputs",
    secret_unavailable = "Secret unavailable",
    occupant_changed = "Terminal changed",
    agent_lost = "Agent lost",
    no_result = "No result from the agent",
    no_activity = "No activity",
    agent_error = "Agent error",
    launch_ambiguous = "Launch ambiguous",
    needs_human = "Needs a person",
    ["needs-human"] = "Needs a person",
    timeout = "Timeout not confirmed",
    failed = "Failed",
    paused_passed_over = "Passed over while paused",
    unsupported_step = "Unsupported step",
    wake_uncertain = "Wake not confirmed",
    not_delivered = "Not delivered",
    agent_not_started = "Agent did not start",
    gate_closed = "Skip exit",
    unsupported = "Unsupported",
    overlap_skipped = "Overlap skipped",
    catchup_missed = "Catch-up missed",
    condition_skipped = "Condition skipped",
}

-- A hold as the worker reports it is its code, or its code and its sentence ("agent_quota: out of tokens"): the code
-- becomes words and the sentence follows it.
local function holdWords(reason: string): string
    local code, rest = reason:match("^([%w_%.%-]+): (.*)$")
    if code == nil then return HOLD_WORDS[reason] or reason end
    local words = HOLD_WORDS[code]
    if words == nil then return reason end
    return words .. ": " .. (rest :: string)
end

-- The tooltip, which a Tern before 0.9.27 shows instead of the card (`card` below). Its lines are written so that what each
-- line is for survives Tern's cut at LINE_CHARS (widgets.fit): the first line is where the worker is, a held run is its hold
-- (whose words come first, "Quota reached: ...") and then its Issue, and the
-- executor, which can be a long host name, is last on the last line. The job is left out; the Issue names it. The host half's
-- widget shows the session host's worker in every window attached to it, while the window half's reads the worker of the
-- machine the window itself runs on, which on a remote window is not the session host.
local function title(summary: Summary, onHost: boolean): string
    local held: { string } = {}
    for _, run in summary.held do table.insert(held, holdWords(run.reason) .. " " .. run.ref) end
    local lines = {"Worker " .. (if onHost then "on the session host" else "on this machine")}
    for _, line in widgets.capped(held) do table.insert(lines, line) end
    table.insert(lines, widgets.fit(summary.running .. " running, process " .. summary.pid .. ", " .. summary.executor))
    return table.concat(lines, "\n")
end

-- The Issue's link as tern-kata's link route (window.luau) opens it, for a ref `<project>#<short id>`; nil for a ref it cannot
-- carry, which would make Tern leave the row out.
local function issueLink(ref: string): string?
    local project, short = ref:match("^(.+)#(%w+)$")
    if project == nil or short == nil or project:find("[%s%c/?#%%\\]") then return nil end
    return "https://kata.invalid/" .. project .. "/" .. short
end

-- How long ago `since` was at `now` (Unix seconds), in the largest whole unit, with no space: "<1m", "12m", "3h", "2d", "1w". The widget
-- redraws once a minute, so there are no seconds.
function M.age(since: number, now: number): string
    local seconds = math.max(0, now - since)
    if seconds < 60 then return "<1m" end
    if seconds < 3600 then return seconds // 60 .. "m" end
    if seconds < 86400 then return seconds // 3600 .. "h" end
    if seconds < 7 * 86400 then return seconds // 86400 .. "d" end
    return seconds // (7 * 86400) .. "w"
end

-- The rows of one held run, as a heading, a byline and a body:
-- 1. its Issue, in the accent tone: the ref as the label and the Issue's title as the text, which opens the Issue (the ref is
--    the text when the worker gave no title, as a binary from before titles does);
-- 2. its job and how long it has been held, with a button: Resume when the worker would resume the run, and Abandon when it
--    would not but would abandon it, which is then the only way to settle it (as `worker status` says). That row has the
--    error tone with Abandon, which the stylesheet draws the button in, and the muted tone otherwise. Neither button is
--    offered while the worker would take neither verb (its hold is still being reported, or its agent's process is still
--    there), nor by the window half's widget, as only the session host's half runs the command;
-- 3. the worker's sentence for the hold, wrapped on full-width rows.
local function heldRows(run: workersummary.Held, onHost: boolean, now: number): { WidgetCardRow }
    local ref = if run.ref ~= "" then widgets.cut(run.ref, CARD_CHARS) else "no Issue"
    local titled = run.title ~= ""
    local head: WidgetCardRow = {
        label = if titled then ref else nil,
        text = if titled then widgets.cut(run.title, CARD_CHARS) else ref,
        href = issueLink(run.ref),
        tone = "accent",
    }
    local byline = if run.job ~= "" then widgets.cut(run.job, JOB_CHARS) else "Held"
    if run.heldAt ~= nil then byline ..= " · " .. M.age(run.heldAt, now) end
    local meta: WidgetCardRow = {label = byline, text = "", tone = "muted"}
    if onHost and #run.uid >= 1 and #run.uid <= ROW_ID_CHARS then
        if run.resumable then
            meta.id = run.uid
            meta.actions = {{id = M.RESUME_ID, label = "Resume"}}
        elseif run.abandonable then
            meta.id = run.uid
            meta.tone = "error"
            meta.actions = {{id = M.ABANDON_ID, label = "Abandon"}}
        end
    end
    local rows = {head, meta}
    for _, line in widgets.wrap(holdWords(run.reason), REASON_CHARS, REASON_LINES) do
        table.insert(rows, {text = line, tone = "warn"})
    end
    return rows
end

-- The hover card (Tern 0.9.27+; an older Tern shows `title`): each held run as heldRows lays it out, then one footer row:
-- which worker this is (its executor, and "this machine" on the window half's widget, which reads its own machine's worker
-- rather than the session host's) and what it is doing, "1 running · 2 of 4 slots" as `worker status` counts slots in use.
-- Its pid is left to the tooltip and `worker status`. Held runs past Tern's row limit become one "and N more held" row.
local function card(summary: Summary, onHost: boolean, now: number): { WidgetCardRow }
    local rows: { WidgetCardRow } = {}
    -- The footer row closes the card.
    local limit = CARD_ROWS - 1
    for index, run in summary.held do
        local block = heldRows(run, onHost, now)
        local more = if index < #summary.held then 1 else 0
        if #rows + #block + more > limit then
            table.insert(rows, {text = "and " .. (#summary.held - index + 1) .. " more held", tone = "muted"})
            break
        end
        for _, row in block do table.insert(rows, row) end
    end
    local names = {}
    if summary.executor ~= "" then table.insert(names, widgets.cut(summary.executor, JOB_CHARS)) end
    if not onHost then table.insert(names, "this machine") end
    local activity = if summary.running > 0 then summary.running .. " running" else "idle"
    if summary.capacity > 0 then activity ..= " · " .. summary.inUse .. " of " .. summary.capacity .. " slots" end
    table.insert(rows, {label = if #names > 0 then table.concat(names, " · ") else "Worker", text = activity})
    return rows
end

local function view(summary: Summary?, onHost: boolean, plugin: string, now: number): WidgetView?
    if summary == nil then return nil end
    local value = if summary.capacity > 0 then summary.inUse / summary.capacity else 0
    local held = #summary.held
    if held > 0 then
        return {text = held .. " held", tone = "warning", title = title(summary, onHost), card = card(summary, onHost, now), command = widgets.commandId(plugin, M.SHOW_HELD_ID), value = value}
    end
    local text = if summary.running > 0 then summary.running .. " running" else "idle"
    return {text = text, tone = "muted", title = title(summary, onHost), card = card(summary, onHost, now), command = widgets.commandId(plugin, M.OPEN_ID), value = value}
end

-- What the widget shows changes with the clock while runs are held (their ages): a caller that redraws only when this key
-- changes, besides the summary itself, keeps the ages current to the minute.
function M.clockKey(summary: Summary?, now: number): string
    if summary == nil or #summary.held == 0 then return "" end
    return tostring(now // 60)
end

-- What `tern.chrome.widget(M.ID, ...)` takes, for the half that draws the session host's worker (`onHost`) or this machine's;
-- `summary` is read at each render, and `clock` (Unix seconds; os.time by default) dates the held runs.
function M.spec(plugin: string, onHost: boolean, summary: () -> Summary?, clock: (() -> number)?): WidgetSpec
    local now: () -> number = clock or function() return os.time() end
    return {
        name = M.NAME,
        description = "What the kata worker on " .. (if onHost then "the session host" else "this machine") .. " is running, and the runs held for you; a click opens them",
        icon = "server",
        styles = {"text", "ring"} :: { WidgetStyle },
        render = function(_pane): WidgetView?
            return view(summary(), onHost, plugin, now())
        end,
    }
end

-- The window's stylesheet for this widget's hover card, which Tern draws as `.wgc[data-widget="<plugin>/<id>"]` with one
-- `.wgc-plugin-row` per card row (`.bare` without a label, `data-tone` its tone). It gives the card the built-in Agents card's
-- hierarchy, where Tern draws every plugin row alike. A held run's heading (the accent row) is its Issue ref as a chip and its
-- title in bold, cut with an ellipsis; its byline (the row after the heading) is muted, with the button at its end; its
-- reason is a muted paragraph behind a rule in the warning colour. Runs are spaced apart, and the worker's row sits under a
-- line as the card's footer when runs are held. Resume is a solid pill in the theme's accent fill (with white text, as the
-- Pane's selected rows use it); Abandon, on an error-toned byline, an outlined pill in the error colour, so the button that
-- ends a run does not look like the one that continues it. Tern's own card buttons are plain text. A window without this
-- plugin, or a Tern whose card markup changed, draws the card plain, the heading in the accent colour.
function M.css(plugin: string): string
    local card = '.wgc[data-widget="' .. plugin .. "/" .. M.ID .. '"]'
    local head = card .. ' .wgc-plugin-row[data-tone="accent"]'
    local byline = head .. " + .wgc-plugin-row"
    local abandon = card .. ' .wgc-plugin-row[data-tone="error"] .wgc-plugin-act'
    return table.concat({
        head .. ":not(:first-child) {\n\tmargin-top: 10px;\n}",
        head .. " .wgc-k {\n\tflex: none;\n\talign-self: center;\n\tmargin-right: 2px;\n\tpadding: 0 5px;\n\tborder-radius: 4px;\n\tline-height: 18px;\n\tfont-family: var(--mono);\n\tfont-size: 11.5px;\n\tcolor: var(--t1);\n\tbackground-color: color-mix(in srgb, var(--t1) 8%, transparent);\n}",
        head .. " .wgc-v {\n\tflex: 1 1 auto;\n\tmin-width: 0;\n\toverflow: hidden;\n\ttext-overflow: ellipsis;\n\twhite-space: nowrap;\n\ttext-align: left;\n\tfont-family: inherit;\n\tfont-size: 13px;\n\tfont-weight: 600;\n\tcolor: var(--t1);\n\ttext-decoration: none;\n}",
        head .. " .wgc-plugin-link:hover {\n\tcolor: var(--accent);\n\ttext-decoration: underline;\n}",
        byline .. " {\n\tmin-height: 0;\n}",
        byline .. " .wgc-k {\n\tflex: 1 1 auto;\n\tmin-width: 0;\n\toverflow: hidden;\n\ttext-overflow: ellipsis;\n\twhite-space: nowrap;\n\tcolor: var(--t2);\n}",
        card .. ' .wgc-plugin-row.bare[data-tone="warn"] {\n\tmin-height: 0;\n\theight: 18px;\n\tmargin-left: 2px;\n\tpadding-left: 10px;\n\tborder-left: 2px solid var(--warn);\n}',
        card .. ' .wgc-plugin-row.bare[data-tone="warn"] .wgc-v {\n\tcolor: var(--t2);\n}',
        card .. " .wgc-plugin-row:last-child:not(:first-child) {\n\tmargin-top: 8px;\n\tpadding-top: 6px;\n\tborder-top: 1px solid color-mix(in srgb, var(--t1) 12%, transparent);\n}",
        card .. " .wgc-plugin-act {\n\tflex: none;\n\tmargin-left: auto;\n\tborder: 1px solid transparent;\n\tborder-radius: 999px;\n\tpadding: 0 10px;\n\tcolor: #fff;\n\tbackground-color: var(--accent-fill);\n}",
        card .. " .wgc-plugin-act:hover {\n\tbackground-color: color-mix(in srgb, var(--accent-fill) 85%, #000);\n}",
        abandon .. " {\n\tcolor: var(--bad);\n\tbackground-color: transparent;\n\tborder-color: color-mix(in srgb, var(--bad) 55%, transparent);\n}",
        abandon .. ":hover {\n\tbackground-color: color-mix(in srgb, var(--bad) 14%, transparent);\n}",
    }, "\n") .. "\n"
end

return M
