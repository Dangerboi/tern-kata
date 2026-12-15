--!strict

-- The quick-create modal's rules, on plain data (`luau test/quickcreate_test.luau`). The `[ui.create]` bundle (ui-create.luau) loads
-- this file as one of its `modules` for the chips and the priority choices; createmount.luau uses it in the window for the
-- validation, the request it sends the kata Pane (the `create-issue` act) and the idempotency key. It requires nothing, so both
-- can load it.

local M = {}

-- The Priority choice: none, then P0 to P4. A Form holds the 1-based index of the one chosen.
M.PRIORITIES = { "None", "P0", "P1", "P2", "P3", "P4" }

export type Form = { title: string, priority: number, labels: string, body: string, claim: boolean }

-- What the Pane's `create-issue` act reads (internal/model/quick_create.go). `priority` is nil for none.
export type Request = {
    project: string,
    title: string,
    priority: number?,
    labels: { string },
    body: string,
    claim: boolean,
    key: string,
}

local function trim(text: string): string
    return (text:gsub("^%s+", ""):gsub("%s+$", ""))
end

-- The words of a Labels field: each comma-separated word, trimmed, the empty ones dropped. The Create card's rule.
function M.chips(text: string): { string }
    local chips: { string } = {}
    for word in text:gmatch("[^,]+") do
        local chip = trim(word)
        if chip ~= "" then table.insert(chips, chip) end
    end
    return chips
end

-- Why the form cannot be sent, for the modal's foot; nil when it can.
function M.refusal(form: Form): string?
    if trim(form.title) == "" then return "Enter a title to create the Issue." end
    return nil
end

function M.request(form: Form, project: string, key: string): Request
    return {
        project = project,
        title = trim(form.title),
        priority = if form.priority >= 2 and form.priority <= #M.PRIORITIES then form.priority - 2 else nil,
        labels = M.chips(form.labels),
        body = form.body,
        claim = form.claim,
        key = key,
    }
end

-- What the request says apart from its key: two requests with the same signature are a resend.
function M.signature(request: Request): string
    local priority = if request.priority ~= nil then tostring(request.priority) else ""
    return table.concat({ request.project, request.title, priority, table.concat(request.labels, "\30"), request.body, if request.claim then "1" else "0" }, "\31")
end

export type Keyer = { key: string, signature: string? }

-- The key a modal sends with: made when it opens (kata reads a repeat of a key as the same Issue), and made again once the request
-- differs from the one the last send carried, since kata refuses a key reused with other text (the Pane's `mintKey` does the same).
function M.newKeyer(mint: () -> string): Keyer
    return { key = mint(), signature = nil }
end

function M.keyFor(keyer: Keyer, request: Request, mint: () -> string): string
    local signature = M.signature(request)
    if keyer.signature ~= nil and keyer.signature ~= signature then keyer.key = mint() end
    keyer.signature = signature
    return keyer.key
end

-- The bundle sends the form as one string; the unit separator is no text a person types into these fields.
local SEP = "\31"

local function clean(text: string): string
    return (text:gsub(SEP, ""))
end

function M.encode(form: Form): string
    return table.concat({ clean(form.title), tostring(form.priority), clean(form.labels), clean(form.body), if form.claim then "1" else "0" }, SEP)
end

function M.decode(text: string): Form?
    local parts: { string } = {}
    for part in (text .. SEP):gmatch("(.-)" .. SEP) do table.insert(parts, part) end
    local priority = tonumber(parts[2])
    if #parts ~= 5 or priority == nil then return nil end
    return { title = parts[1], priority = priority, labels = parts[3], body = parts[4], claim = parts[5] == "1" }
end

export type Focus = { kind: string, project: string?, err: string? }

-- What the modal shows. A bound folder gives the form for its Project; every other state says why there is none (the kinds are
-- focusproject.luau's) and the modal offers to open the kata Pane instead.
export type Model = {
    project: string?,
    message: string?,
    -- The foot's line: why a send was refused.
    error: string?,
    -- Changes when the modal is asked for again while it is open, so the bundle focuses its title again.
    again: number,
}

local MESSAGES: { [string]: string } = {
    unbound = "This folder has no kata Project.",
    none = "This pane has no folder, so there is no kata Project.",
    reading = "Still reading this folder's Project: try again in a moment.",
    unreadable = "Cannot read the session host, so the Project of this folder is unknown.",
    outdated = "Update tern-kata on the session host to read this folder's Project.",
    missing = "tern-kata is not installed on the session host.",
}

function M.of(focus: Focus): Model
    if focus.kind == "project" and focus.project ~= nil then
        return { project = focus.project, message = nil, error = nil, again = 0 }
    end
    local message = if focus.kind == "error" then "Cannot read this folder's Binding: " .. (focus.err or "") else MESSAGES[focus.kind] or "This folder has no kata Project."
    return { project = nil, message = message, error = nil, again = 0 }
end

return M
