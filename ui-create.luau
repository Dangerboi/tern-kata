--!strict

-- The `[ui.create]` bundle: the quick-create modal. It draws the form for the Project the model names, or, for a folder with no
-- Project, a message and a button that opens the kata Pane. It keeps what the person typed; a UI bundle has no I/O, so Create
-- sends the whole form to the window half (createmount.luau) as one string (quickcreate.encode), which checks it, sends the kata
-- Pane its `create-issue` act and takes the modal away. Esc and Cancel send `cancel`.

local quickcreate = require("quickcreate")

local MODAL = "modal"
local TITLE = "title"
local LABELS = "labels"
local BODY = "body"
local CLAIM = "claim"
local CHIPS = "chips"
local FOOT_ERROR = "err"
local PRIORITY = "prio"

local title = ""
local labels = ""
local body = ""
local priority = 1
local claim = false
-- The chips drawn, by key, and the model.again last seen, so a second opening of the modal focuses the title once.
local chips: { string } = {}
local seen = 0

-- The node that takes focus when the modal opens or is asked for again: the title, or Cancel when there is no form.
local first = TITLE

local function focusFirst(ui: any)
    ui.after(30, function(later: any) later.focus(first) end, MODAL)
end

local function drawChips(ui: any)
    for _, key in chips do ui.remove(key) end
    chips = {}
    for index, word in quickcreate.chips(labels) do
        local key = "chip" .. index
        ui.el(key, CHIPS, "span")
        ui.classes(key, "qc-chip")
        ui.text(key, word)
        table.insert(chips, key)
    end
end

local function drawPriority(ui: any)
    for index = 1, #quickcreate.PRIORITIES do
        ui.attr(PRIORITY .. index, "aria-checked", if index == priority then "true" else "false")
        ui.classes(PRIORITY .. index, if index == priority then "qc-opt on" else "qc-opt")
    end
end

local function drawClaim(ui: any)
    ui.attr(CLAIM, "aria-checked", if claim then "true" else "false")
    ui.classes(CLAIM, if claim then "qc-switch on" else "qc-switch")
end

local function field(ui: any, key: string, parent: string, tag: string, label: string, placeholder: string)
    ui.el(key .. "-row", parent, "label")
    ui.classes(key .. "-row", "qc-row")
    ui.el(key .. "-label", key .. "-row", "span")
    ui.classes(key .. "-label", "qc-label")
    ui.text(key .. "-label", label)
    ui.el(key, key .. "-row", tag)
    ui.classes(key, "qc-field")
    ui.attr(key, "placeholder", placeholder)
    ui.attr(key, "aria-label", label)
    ui.bind(key, "input")
end

local function button(ui: any, key: string, parent: string, text: string, class: string)
    ui.el(key, parent, "button")
    ui.classes(key, class)
    ui.text(key, text)
    ui.bind(key, "click")
end

local function draw(ui: any, model: any)
    ui.text(FOOT_ERROR, if model.error ~= nil then model.error else "")
    ui.classes(FOOT_ERROR, if model.error ~= nil then "qc-err on" else "qc-err")
    if model.again ~= seen then
        seen = model.again
        focusFirst(ui)
    end
end

local function form(ui: any, model: any)
    ui.el("head", MODAL, "div")
    ui.classes("head", "qc-head")
    ui.el("name", "head", "span")
    ui.classes("name", "qc-name")
    ui.text("name", "New kata Issue")
    ui.el("project", "head", "span")
    ui.classes("project", "qc-project")
    ui.text("project", model.project)
    ui.el("form", MODAL, "div")
    ui.classes("form", "qc-form")
    field(ui, TITLE, "form", "input", "Title", "What needs doing")
    ui.shortcut(TITLE, "enter", "create")

    ui.el("prio-row", "form", "div")
    ui.classes("prio-row", "qc-row")
    ui.el("prio-label", "prio-row", "span")
    ui.classes("prio-label", "qc-label")
    ui.text("prio-label", "Priority")
    ui.el(PRIORITY, "prio-row", "div")
    ui.classes(PRIORITY, "qc-opts")
    ui.attr(PRIORITY, "role", "radiogroup")
    ui.attr(PRIORITY, "aria-label", "Priority")
    for index, name in quickcreate.PRIORITIES do
        local key = PRIORITY .. index
        button(ui, key, PRIORITY, name, "qc-opt")
        ui.attr(key, "role", "radio")
    end
    drawPriority(ui)

    field(ui, LABELS, "form", "input", "Labels", "comma, separated")
    ui.shortcut(LABELS, "enter", "create")
    ui.el(CHIPS, "form", "div")
    ui.classes(CHIPS, "qc-chips")
    field(ui, BODY, "form", "textarea", "Body", "Optional")
    if body ~= "" then ui.field(BODY, body) end

    ui.el("claim-row", "form", "div")
    ui.classes("claim-row", "qc-row")
    ui.el("claim-label", "claim-row", "span")
    ui.classes("claim-label", "qc-label")
    ui.text("claim-label", "Claim it")
    ui.el(CLAIM, "claim-row", "button")
    ui.attr(CLAIM, "role", "switch")
    ui.attr(CLAIM, "aria-label", "Claim it")
    ui.bind(CLAIM, "click")
    drawClaim(ui)

    ui.el("foot", MODAL, "div")
    ui.classes("foot", "qc-foot")
    ui.el(FOOT_ERROR, "foot", "span")
    ui.attr(FOOT_ERROR, "role", "alert")
    button(ui, "cancel", "foot", "Cancel", "qc-btn")
    button(ui, "create", "foot", "Create", "qc-btn qc-primary")
end

local function message(ui: any, model: any)
    ui.el("head", MODAL, "div")
    ui.classes("head", "qc-head")
    ui.el("name", "head", "span")
    ui.classes("name", "qc-name")
    ui.text("name", "New kata Issue")
    ui.el("msg", MODAL, "div")
    ui.classes("msg", "qc-msg")
    ui.text("msg", model.message)
    ui.el("foot", MODAL, "div")
    ui.classes("foot", "qc-foot")
    ui.el(FOOT_ERROR, "foot", "span")
    button(ui, "cancel", "foot", "Cancel", "qc-btn")
    button(ui, "open-pane", "foot", "Open kata Pane", "qc-btn qc-primary")
end

local function send(ui: any)
    ui.send("create", "create", quickcreate.encode({ title = title, priority = priority, labels = labels, body = body, claim = claim }))
end

return {
    mount = function(ui: any, model: any)
        ui.el(MODAL, "", "div")
        ui.classes(MODAL, "qc")
        ui.attr(MODAL, "role", "dialog")
        ui.attr(MODAL, "aria-modal", "true")
        ui.attr(MODAL, "aria-label", "New kata Issue")
        ui.bind(MODAL, "dismiss")
        ui.shortcut(MODAL, "escape", "cancel")
        -- Sent as it is unless the person edits it; `update` never sets it again.
        body = model.body or ""
        if model.project ~= nil then form(ui, model) else message(ui, model) end
        first = if model.project ~= nil then TITLE else "cancel"
        ui.layer(MODAL, "modal", { focus = first })
        seen = model.again
        focusFirst(ui)
        draw(ui, model)
    end,
    update = function(ui: any, model: any)
        draw(ui, model)
    end,
    event = function(ui: any, ev: any)
        if ev.ev == "input" then
            ui.text(FOOT_ERROR, "")
            ui.classes(FOOT_ERROR, "qc-err")
            if ev.key == TITLE then title = tostring(ev.value)
            elseif ev.key == LABELS then
                labels = tostring(ev.value)
                drawChips(ui)
            elseif ev.key == BODY then body = tostring(ev.value) end
        elseif ev.ev == "click" then
            if ev.key == "create" then send(ui)
            elseif ev.key == "cancel" then ui.send("cancel", "cancel", "")
            elseif ev.key == "open-pane" then ui.send("open-pane", "open-pane", "")
            elseif ev.key == CLAIM then
                claim = not claim
                drawClaim(ui)
            elseif ev.key:sub(1, #PRIORITY) == PRIORITY then
                priority = tonumber(ev.key:sub(#PRIORITY + 1)) or priority
                drawPriority(ui)
            end
        elseif ev.ev == "shortcut" and ev.value == "create" then send(ui)
        elseif ev.ev == "shortcut" and ev.value == "cancel" or ev.ev == "dismiss" then ui.send("cancel", "cancel", "")
        end
    end,
}
