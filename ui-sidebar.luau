--!strict

-- The `[ui.sidebar]` bundle: the Kata sidebar, the ready Issues of the focused folder's Project in Tern's sidebar. It only draws the
-- model sidebarmodel.luau builds (window.luau mounts it and hands it each new one); a UI bundle has no clock, I/O or window API.
-- A click on a row, or Enter on a focused one, sends `select-issue` with the Issue's ref; ↑ and ↓ move between rows; the foot button
-- sends `open-pane`; the ＋ in the head, shown for a bound folder, sends `create`. The window half (sidebarmount.luau) turns both into
-- kata Pane acts. Above the head, while a kata agent waits for you, is the Waiting on you section: a row for each (the Issue's ref, how
-- long it has waited and the first line of what it asks); a click, or Enter on a focused one, sends `go-waiting` with the agent's pane
-- id, and the window goes to the agent.

local WAIT = "wait"
local WAIT_LIST = "wlist"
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
-- The waiting rows drawn, by key, in order; the pane id each goes to; and the one with focus.
local waits: { string } = {}
local panes: { [string]: string } = {}
local waitFocused = 0
local waitDrawn = ""
-- What the rows were last built from, so a model that changes only the head does not rebuild them.
local drawn = ""

local function signature(model: any): string
    local parts: { string } = { tostring(model.more) }
    for _, row in model.rows do
        table.insert(parts, table.concat({ row.id, row.title, row.tone, row.ref }, "\31"))
    end
    return table.concat(parts, "\30")
end

local function waitSignature(model: any): string
    local parts: { string } = {}
    for _, item in model.waiting do
        table.insert(parts, table.concat({ tostring(item.pane), item.ref, item.text, item.age }, "\31"))
    end
    return table.concat(parts, "\30")
end

local function waitRow(ui: any, index: number, item: any)
    local key = "w" .. index
    ui.el(key, WAIT_LIST, "button")
    ui.classes(key, "sw-row")
    ui.attr(key, "title", item.ref .. ": " .. item.text)
    ui.bind(key, "click")
    ui.bind(key, "focus")
    ui.el(key .. "-top", key, "span")
    ui.classes(key .. "-top", "sw-top")
    ui.el(key .. "-ref", key .. "-top", "span")
    ui.classes(key .. "-ref", "sw-ref")
    ui.text(key .. "-ref", item.ref)
    ui.el(key .. "-age", key .. "-top", "span")
    ui.classes(key .. "-age", "sw-age")
    ui.text(key .. "-age", item.age)
    ui.el(key .. "-text", key, "span")
    ui.classes(key .. "-text", "sw-text")
    ui.text(key .. "-text", item.text)
    table.insert(waits, key)
    panes[key] = tostring(item.pane)
end

local function drawWaiting(ui: any, model: any)
    ui.classes(WAIT, if #model.waiting > 0 then "sw on" else "sw")
    local sig = waitSignature(model)
    if sig == waitDrawn then return end
    waitDrawn = sig
    for _, key in waits do
        ui.remove(key)
        panes[key] = nil
    end
    waits = {}
    waitFocused = 0
    for index, item in model.waiting do waitRow(ui, index, item) end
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
    drawWaiting(ui, model)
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

local function moveWaitFocus(ui: any, by: number)
    if #waits == 0 then return end
    local at = math.clamp((if waitFocused == 0 then (if by > 0 then 0 else #waits + 1) else waitFocused) + by, 1, #waits)
    ui.focus(waits[at])
end

return {
    mount = function(ui: any, model: any)
        ui.el("panel", "", "div")
        ui.classes("panel", "sb")
        ui.el(WAIT, "panel", "div")
        ui.classes(WAIT, "sw")
        ui.el(WAIT .. "-head", WAIT, "div")
        ui.classes(WAIT .. "-head", "sw-head")
        ui.text(WAIT .. "-head", "Waiting on you")
        ui.el(WAIT_LIST, WAIT, "div")
        ui.attr(WAIT_LIST, "role", "listbox")
        ui.attr(WAIT_LIST, "aria-label", "Agents waiting on you")
        ui.shortcut(WAIT_LIST, "down", "wnext")
        ui.shortcut(WAIT_LIST, "up", "wprev")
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
        if ev.ev == "click" and panes[ev.key] ~= nil then
            ui.send("wait", "go-waiting", panes[ev.key])
        elseif ev.ev == "focus" and panes[ev.key] ~= nil then
            waitFocused = table.find(waits, ev.key) or 0
        elseif ev.ev == "shortcut" and ev.value == "wnext" then
            moveWaitFocus(ui, 1)
        elseif ev.ev == "shortcut" and ev.value == "wprev" then
            moveWaitFocus(ui, -1)
        elseif ev.ev == "click" and refs[ev.key] ~= nil then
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
