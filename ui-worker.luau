--!strict

-- The `[ui.worker]` bundle: the worker widget of the widget bar and its card. It only draws the model workercard.luau builds
-- (window.luau mounts it and hands it each new one); a UI bundle has no clock, I/O or window API. A click on the widget opens the
-- card above it as a popover layer of this instance, and Escape or a press outside closes it. The card is read-only: Resume and
-- Abandon come later.

local WIDGET = "wk"
local CARD = "card"
local CLOSE = "close"
-- The ring of slots in use is drawn in this many steps (ui-worker.css has a rule for each): a UI bundle cannot set a style attribute.
local RING_STEPS = 20

local open = false
-- What the held-run rows were last built from, so a model that changes only the widget does not rebuild them.
local drawn = ""
local rows: { string } = {}

local function setOpen(ui: any, on: boolean)
    open = on
    ui.attr(WIDGET, "aria-expanded", if on then "true" else "false")
    ui.classes(CARD, if on then "wk-card open" else "wk-card")
    if on then
        ui.layer(CARD, "popover", { focus = CLOSE })
        ui.anchor(CARD, WIDGET, { side = "above", gap = 6 })
        ui.after(30, function(later: any) later.focus(CLOSE) end, CARD)
    else
        ui.layer(CARD, "hidden")
    end
end

local function row(ui: any, index: number, item: any)
    local key = "r" .. index
    ui.el(key, "list", "div")
    ui.classes(key, "wk-run")
    ui.el(key .. "-head", key, "div")
    ui.classes(key .. "-head", "wk-head")
    if item.chip ~= nil then
        ui.el(key .. "-chip", key .. "-head", "span")
        ui.classes(key .. "-chip", "wk-chip")
        ui.text(key .. "-chip", item.chip)
    end
    ui.el(key .. "-title", key .. "-head", "span")
    ui.classes(key .. "-title", "wk-title")
    ui.text(key .. "-title", item.title)
    ui.el(key .. "-by", key, "div")
    ui.classes(key .. "-by", "wk-by")
    ui.text(key .. "-by", item.byline)
    ui.el(key .. "-why", key, "div")
    ui.classes(key .. "-why", "wk-why")
    ui.text(key .. "-why", item.reason)
    table.insert(rows, key)
end

local function signature(model: any): string
    local parts: { string } = { tostring(model.more), model.footer.name, model.footer.activity }
    for _, item in model.rows do
        table.insert(parts, table.concat({ item.uid, item.chip or "", item.title, item.byline, item.reason }, "\31"))
    end
    return table.concat(parts, "\30")
end

local function draw(ui: any, model: any)
    ui.text("txt", model.text)
    ui.attr(WIDGET, "data-tone", model.tone)
    ui.attr(WIDGET, "aria-label", "kata worker: " .. model.text)
    ui.attr("ring", "data-fill", tostring(math.floor(model.value * RING_STEPS + 0.5)))
    local sig = signature(model)
    if sig == drawn then return end
    drawn = sig
    for _, key in rows do ui.remove(key) end
    rows = {}
    for index, item in model.rows do row(ui, index, item) end
    if model.more > 0 then
        ui.el("more", "list", "div")
        ui.classes("more", "wk-more")
        ui.text("more", "and " .. model.more .. " more held")
        table.insert(rows, "more")
    end
    ui.text("foot-name", model.footer.name)
    ui.text("foot-activity", model.footer.activity)
end

return {
    mount = function(ui: any, model: any)
        ui.el(WIDGET, "", "button")
        ui.classes(WIDGET, "wk")
        ui.attr(WIDGET, "aria-haspopup", "dialog")
        ui.bind(WIDGET, "click")
        ui.el("ring", WIDGET, "span")
        ui.classes("ring", "wk-ring")
        ui.el("txt", WIDGET, "span")
        ui.classes("txt", "wk-text")

        ui.el(CARD, "", "div")
        ui.classes(CARD, "wk-card")
        ui.attr(CARD, "role", "dialog")
        ui.attr(CARD, "aria-label", "kata worker")
        ui.bind(CARD, "dismiss")
        ui.shortcut(CARD, "escape", "close")
        ui.el("top", CARD, "div")
        ui.classes("top", "wk-top")
        ui.el("top-name", "top", "span")
        ui.classes("top-name", "wk-top-name")
        ui.text("top-name", "kata worker")
        ui.el(CLOSE, "top", "button")
        ui.classes(CLOSE, "wk-close")
        ui.attr(CLOSE, "aria-label", "Close")
        ui.text(CLOSE, "×")
        ui.bind(CLOSE, "click")
        ui.el("list", CARD, "div")
        ui.classes("list", "wk-list")
        ui.el("foot", CARD, "div")
        ui.classes("foot", "wk-foot")
        ui.el("foot-name", "foot", "span")
        ui.classes("foot-name", "wk-foot-name")
        ui.el("foot-activity", "foot", "span")
        ui.classes("foot-activity", "wk-foot-activity")
        setOpen(ui, false)
        draw(ui, model)
    end,
    update = function(ui: any, model: any)
        draw(ui, model)
    end,
    event = function(ui: any, ev: any)
        if ev.key == WIDGET and ev.ev == "click" then
            setOpen(ui, not open)
        elseif ev.key == CARD and ev.ev == "dismiss" then
            setOpen(ui, false)
        elseif ev.key == CLOSE and ev.ev == "click" or ev.key == CARD and ev.ev == "shortcut" and ev.value == "close" then
            setOpen(ui, false)
        end
    end,
}
