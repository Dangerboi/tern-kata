--!strict

-- The Kata sidebar's model: what `ui-sidebar.luau` draws for the focused folder (focusproject.luau reads it from the Host state
-- push). Pure data: `luau test/sidebarmodel_test.luau`.

local focusproject = require("./focusproject")
local waitingmodel = require("./waitingmodel")

local M = {}

export type Wait = waitingmodel.Row
export type Row = { id: string, title: string, ref: string, tone: string }
export type Model = {
    -- The Project's name, or "Kata" when no Project is shown.
    title: string,
    -- The ready count for the head ("3", "20 of 37"); nil with no Project.
    count: string?,
    -- A line in place of the list, or nil when there are rows.
    message: string?,
    rows: { Row },
    -- Ready Issues the cut left out.
    more: number,
    -- The list is the last good one after a failed read.
    stale: boolean,
    -- The head offers ＋, which opens the quick-create modal for the Project: only a bound folder has one.
    create: boolean,
    -- The kata agents that wait for you (waitingmodel.luau), whatever folder is shown; no section when there are none.
    waiting: { Wait },
}

local MESSAGES: { [string]: string } = {
    none = "This pane has no folder",
    reading = "reading…",
    unbound = "No Project here",
    unreadable = "Cannot read the session host",
    outdated = "update tern-kata",
    missing = "tern-kata is not installed on the session host",
}

-- The priority dot: "p0" (most urgent) to "p4", "none" for an Issue with no priority.
local function tone(priority: number?): string
    if priority == nil or priority < 0 or priority > 4 then return "none" end
    return "p" .. math.floor(priority)
end

function M.of(focus: focusproject.Focus, waiting: { Wait }?): Model
    local model: Model = { title = "Kata", count = nil, message = MESSAGES[focus.kind], rows = {}, more = 0, stale = false, create = false, waiting = waiting or {} }
    if focus.kind == "error" then
        model.message = "Cannot read this folder's Binding: " .. (focus.err or "")
    end
    if focus.kind ~= "project" then return model end
    local project = focus.project :: string
    model.title = project
    model.create = true
    model.stale = focus.stale
    if not focus.onDaemon then
        model.message = "Project not on the daemon"
        return model
    end
    for _, issue in focus.issues do
        table.insert(model.rows, { id = issue.id, title = issue.title, ref = focusproject.ref(project, issue.id), tone = tone(issue.priority) })
    end
    model.more = math.max(0, focus.total - #focus.issues)
    model.count = if model.more > 0 then #focus.issues .. " of " .. focus.total else tostring(focus.total)
    if #model.rows == 0 then model.message = "Nothing ready" end
    return model
end

-- The sidebar panel shows only with Tern's side tabs, and not while they auto-hide (the panel is hidden with them). `tabs` is
-- `cx.settings:get("tabs")`, "Horizontal" or "Vertical"; `autohide` is `cx.settings:get("tabs_autohide")`.
function M.sideTabs(tabs: any, autohide: any?): boolean
    return tabs == "Vertical" and autohide ~= true
end

-- Why Toggle Kata sidebar cannot show the panel now, or nil when it can.
function M.refusal(tabs: any, autohide: any): string?
    if tabs ~= "Vertical" then
        return "The Kata sidebar shows only with side tabs: turn them on in Settings > Appearance > Tabs."
    end
    if autohide == true then
        return "The Kata sidebar is hidden while the side tabs auto-hide: turn auto-hide off in Settings > Appearance > Tabs."
    end
    return nil
end

return M
