--!strict

-- The `[ui.sidebar]` bundle: the Kata sidebar, the ready Issues of the focused folder's Project in Tern's sidebar. It only draws the
-- model sidebarmodel.luau builds (window.luau mounts it and hands it each new one); a UI bundle has no clock, I/O or window API.
-- A click on a row, or Enter on a focused one, sends `select-issue` with the Issue's ref; ↑ and ↓ move between rows; the foot button
-- sends `open-pane`; the ＋ in the head, shown for a bound folder, sends `create`. The window half (sidebarmount.luau) turns both into kata Pane acts.

local HEAD = "head"
local NAME = "name"
local COUNT = "count"
local STALE = "stale"
local CREATE = "create"
local MESSAGE = "msg"
local LIST = "list"
local MORE = "more"
local FOOT = "foot"

-- The rows drawn, by key, in order; and the one with focus.
local rows: { string } = {}
local refs: { [string]: string } = {}
local focused = 0
-- What the rows were last built from, so a model that changes only the head does not rebuild them.
local drawn = ""

local function signature(model: any): string
    local parts: { string } = { tostring(model.more) }
    for _, row in model.rows do
        table.insert(parts, table.concat({ row.id, row.title, row.tone, row.ref }, "\31"))
    end
    return table.concat(parts, "\30")
end

local function row(ui: any, index: number, item: any)
    local key = "r" .. index
    ui.el(key, LIST, "button")
    ui.classes(key, "sb-row")
    ui.attr(key, "title", item.ref .. ": " .. item.title)
    ui.bind(key, "click")
    ui.bind(key, "focus")
    ui.el(key .. "-dot", key, "span")
    ui.classes(key .. "-dot", "sb-dot")
    ui.attr(key .. "-dot", "data-tone", item.tone)
    ui.el(key .. "-id", key, "span")
    ui.classes(key .. "-id", "sb-id")
    ui.text(key .. "-id", item.id)
    ui.el(key .. "-title", key, "span")
    ui.classes(key .. "-title", "sb-title")
    ui.text(key .. "-title", item.title)
    table.insert(rows, key)
    refs[key] = item.ref
end

local function draw(ui: any, model: any)
    ui.text(NAME, model.title)
    ui.text(COUNT, if model.count ~= nil then model.count else "")
    ui.classes(STALE, if model.stale then "sb-stale on" else "sb-stale")
    ui.classes(CREATE, if model.create then "sb-create on" else "sb-create")
    ui.text(MESSAGE, if model.message ~= nil then model.message else "")
    ui.classes(MESSAGE, if model.message ~= nil then "sb-msg on" else "sb-msg")
    ui.text(MORE, if model.more > 0 then "and " .. model.more .. " more in the Pane" else "")
    ui.classes(MORE, if model.more > 0 then "sb-more on" else "sb-more")
    local sig = signature(model)
    if sig == drawn then return end
    drawn = sig
    for _, key in rows do
        ui.remove(key)
        refs[key] = nil
    end
    rows = {}
    focused = 0
    for index, item in model.rows do row(ui, index, item) end
end

local function moveFocus(ui: any, by: number)
    if #rows == 0 then return end
    local at = math.clamp((if focused == 0 then (if by > 0 then 0 else #rows + 1) else focused) + by, 1, #rows)
    ui.focus(rows[at])
end

return {
    mount = function(ui: any, model: any)
        ui.el("panel", "", "div")
        ui.classes("panel", "sb")
        ui.el(HEAD, "panel", "div")
        ui.classes(HEAD, "sb-head")
        ui.el(NAME, HEAD, "span")
        ui.classes(NAME, "sb-name")
        ui.el(COUNT, HEAD, "span")
        ui.classes(COUNT, "sb-count")
        ui.el(STALE, HEAD, "span")
        ui.classes(STALE, "sb-stale")
        ui.text(STALE, "stale")
        ui.attr(STALE, "title", "The session host could not be read; these are the last Issues it gave")
        ui.el(CREATE, HEAD, "button")
        ui.classes(CREATE, "sb-create")
        ui.text(CREATE, "＋")
        ui.attr(CREATE, "aria-label", "New kata Issue")
        ui.attr(CREATE, "title", "New kata Issue")
        ui.bind(CREATE, "click")
        ui.el(MESSAGE, "panel", "div")
        ui.classes(MESSAGE, "sb-msg")
        ui.el(LIST, "panel", "div")
        ui.classes(LIST, "sb-list")
        ui.attr(LIST, "role", "listbox")
        ui.attr(LIST, "aria-label", "Ready Issues")
        ui.shortcut(LIST, "down", "next")
        ui.shortcut(LIST, "up", "prev")
        ui.el(MORE, "panel", "div")
        ui.classes(MORE, "sb-more")
        ui.el(FOOT, "panel", "button")
        ui.classes(FOOT, "sb-foot")
        ui.text(FOOT, "Open Kata Pane")
        ui.bind(FOOT, "click")
        draw(ui, model)
    end,
    update = function(ui: any, model: any)
        draw(ui, model)
    end,
    event = function(ui: any, ev: any)
        if ev.ev == "click" and refs[ev.key] ~= nil then
            ui.send("row", "select-issue", refs[ev.key])
        elseif ev.ev == "click" and ev.key == CREATE then
            ui.send(CREATE, "create", "")
        elseif ev.ev == "click" and ev.key == FOOT then
            ui.send(FOOT, "open-pane", "")
        elseif ev.ev == "focus" and refs[ev.key] ~= nil then
            focused = table.find(rows, ev.key) or 0
        elseif ev.ev == "shortcut" and ev.value == "next" then
            moveFocus(ui, 1)
        elseif ev.ev == "shortcut" and ev.value == "prev" then
            moveFocus(ui, -1)
        end
    end,
}
