--!strict

-- The one rule that reads an Issue reference: a kata link (the link route's) or what the user types in the Issue actions picker.
-- A typed `project#id` or bare `id` is turned into a kata link and read by the link rule, so what the rule refuses is refused
-- everywhere. Pure data, no Tern call: `luau test/issueref_test.luau`.

local focusproject = require("./focusproject")

local M = {}

-- A kata link's Project and the Issue's short id, nil for any other URL.
function M.link(url: string): (string?, string?)
    local project, shortID = url:match("^kata://([^/]+)/([^/?#]+)$")
    -- Tern's chat markdown links https but not custom schemes; .invalid never resolves, so only this route opens it.
    if not project then project, shortID = url:match("^https://kata%.invalid/([^/]+)/([^/?#]+)$") end
    -- References are literal URL segments: encoded or ambiguous separators are declined.
    if not project or not shortID or project:find("[?#%%\\]") or shortID:find("[%%\\]")
        or (project .. shortID):find("[%z\r\n]") then return nil, nil end
    return project, shortID
end

local NO_PROJECT = "A bare id needs a folder bound to a Project: type project#id instead."

-- Why a bare id has no Project to go with, by what is known of the focused folder (`focusproject.of`'s kind): a folder the host has not
-- read yet or cannot read now, or a host whose tern-kata cannot say, is not a folder with no Project.
local NO_PROJECT_YET: { [string]: string } = {
    reading = "The session host is still reading this folder: try again in a moment, or type project#id.",
    unreadable = "The session host cannot be read right now: try again later, or type project#id.",
    outdated = "The tern-kata on the session host is older than the plugin (run `tern-kata update`): type project#id instead.",
    missing = "tern-kata is not installed on the session host: type project#id instead.",
}

-- What was typed: `project#id`, a kata link, or a bare `id` of the focused folder's Project `bound`; `kind` is what is known of the
-- folder (`focusproject.of`'s kind), which words the refusal of a bare id with no Project. Returns the Project and short id, or nil and
-- the reason the text is refused.
function M.typed(text: string, bound: string?, kind: string?): (string?, string?, string?)
    text = text:match("^%s*(.-)%s*$") :: string
    local url: string
    if text:find("://", 1, true) then
        url = text
    elseif text:find("#", 1, true) then
        local project, shortID = text:match("^([^#/%s]+)#([^#/%s]+)$")
        if project == nil or shortID == nil then return nil, nil, "Not an Issue reference: " .. text end
        url = "kata://" .. (project :: string) .. "/" .. (shortID :: string)
    elseif text:find("^[^/%s]+$") then
        if bound == nil then return nil, nil, NO_PROJECT_YET[kind or ""] or NO_PROJECT end
        url = "kata://" .. bound .. "/" .. text
    else
        return nil, nil, if text == "" then "Type an Issue reference." else "Not an Issue reference: " .. text
    end
    local project, shortID = M.link(url)
    if not project or not shortID then return nil, nil, "Not an Issue reference: " .. text end
    return project, shortID, nil
end

-- The picker's rows for what is known of the focused folder (`focusproject.of`): its Project's ready Issues in kata's order, then a
-- row that asks for a typed reference, since the picker takes choices only. A folder with no Project data has the typed row alone.
function M.items(focus: focusproject.Focus): { any }
    local items: { any } = {}
    if focus.kind == "project" and focus.project ~= nil then
        for _, issue in focus.issues do
            table.insert(items, { label = issue.id .. "  " .. issue.title, detail = focus.project, project = focus.project, id = issue.id })
        end
    end
    table.insert(items, { label = "Type an Issue reference…", detail = "id, project#id or a kata link", typed = true })
    return items
end

return M
