--!strict

-- The Issue actions menu's rows and what each choice does, on plain data (`luau test/issuemenu_test.luau`). window.luau mounts the
-- menu (ui-menu.luau draws it) and acts on a choice; the link route's one rule turns a link into the Issue's Project and short id.

local M = {}

export type Row = { id: string, label: string, disabled: boolean?, destructive: boolean? }

export type Model = {
    -- `project#id`, the head of the menu.
    ref: string,
    rows: { Row },
}

-- What a choice does: a Pane act with its value (the Pane takes `project/id`), or text to copy in the window.
export type Choice = { act: string?, value: string?, copy: string? }

local ROWS: { Row } = {
    { id = "open", label = "Open in Kata Pane" },
    { id = "comment", label = "Comment…" },
    { id = "claim", label = "Claim" },
    { id = "close", label = "Close as done…" },
    { id = "copy-ref", label = "Copy ref" },
    { id = "copy-link", label = "Copy link" },
}

local ACTS: { [string]: string } = {
    open = "select-issue",
    comment = "comment-issue",
    claim = "claim-issue",
    close = "close-issue",
}

function M.of(project: string, shortID: string): Model
    return { ref = project .. "#" .. shortID, rows = ROWS }
end

-- The choice for a row id the menu answered; nil for a cancel (`""`) or a row it does not have.
function M.choose(id: string, project: string, shortID: string): Choice?
    local act = ACTS[id]
    if act ~= nil then return { act = act, value = project .. "/" .. shortID } end
    if id == "copy-ref" then return { copy = project .. "#" .. shortID } end
    if id == "copy-link" then return { copy = "kata://" .. project .. "/" .. shortID } end
    return nil
end

return M
