--!strict

-- The `[ui.worker]` bundle: the worker widget of the widget bar and its card. It draws the model workercard.luau builds
-- (window.luau mounts it and hands it each new one); a UI bundle has no clock, I/O or window API. A click on the widget opens the
-- card above it as a popover layer of this instance, and Escape or a press outside closes it.
-- A held run's row has a button when the worker would resume it (Resume) or only abandon it (Abandon), and the card's foot has Open
-- Jobs page. A button sends its act to the mount (`ui.send`; workermount.luau turns it into a kata Pane act) and closes the card, since
-- the Pane takes the focus. The keyboard works in the card: ↑ and ↓ move between the runs, Enter presses the selected run's button.
-- The run list scrolls inside the card, so no held run is dropped. Under it, each job with a spend limit has a meter for each
-- window of the limit; that section scrolls by itself, and up and down do not enter it.

local WIDGET = "wk"
local CARD = "card"
local CLOSE = "close"
local LIST = "list"
local JOBS = "jobs"
local SPEND = "spend"
-- The ring of slots in use is drawn in this many steps (ui-worker.css has a rule for each): a UI bundle cannot set a style attribute.
local RING_STEPS = 20

local open = false
-- What the held-run rows were built for (their uids, buttons and chips), so a model that changes only their text does not rebuild them.
local drawn = ""
-- The rows' keys, in order, and for each its run's uid and button (nil for no button); `selected` is the row up/down is on.
local rows: { string } = {}
local runs: { [string]: { uid: string, action: string? } } = {}
local selected = 0
local selectedUid = ""
local moreDrawn = false
-- The keys of the spend section's job rows and of its "more" line, to remove at a rebuild, and what they were built for. Apart
-- from `drawn`, so a change of a limit leaves the held runs and the focus on one of their buttons alone.
local spendDrawn: { string } = {}
local spendShape = ""

local function select(ui: any, index: number)
    if #rows == 0 then
        selected, selectedUid = 0, ""
        return
    end
    index = math.max(1, math.min(#rows, index))
    for position, key in rows do
        local on = position == index
        ui.classes(key, if on then "wk-run sel" else "wk-run")
        ui.attr(key, "aria-current", if on then "true" else "false")
    end
    selected, selectedUid = index, runs[rows[index]].uid
    ui.scroll_into_view(rows[index], "nearest")
end

local function setOpen(ui: any, on: boolean)
    open = on
    ui.attr(WIDGET, "aria-expanded", if on then "true" else "false")
    ui.classes(CARD, if on then "wk-card open" else "wk-card")
    if on then
        ui.layer(CARD, "popover", { focus = LIST })
        ui.anchor(CARD, WIDGET, { side = "above", gap = 6 })
        ui.after(30, function(later: any) later.focus(LIST) end, CARD)
    else
        ui.layer(CARD, "hidden")
    end
end

local function fill(ui: any, key: string, item: any)
    if item.chip ~= nil then ui.text(key .. "-chip", item.chip) end
    ui.text(key .. "-title", item.title)
    ui.text(key .. "-byt", item.byline)
    ui.text(key .. "-why", item.reason)
end

local function row(ui: any, index: number, item: any)
    local key = "r" .. index
    ui.el(key, LIST, "div")
    ui.classes(key, "wk-run")
    ui.el(key .. "-head", key, "div")
    ui.classes(key .. "-head", "wk-head")
    if item.chip ~= nil then
        ui.el(key .. "-chip", key .. "-head", "span")
        ui.classes(key .. "-chip", "wk-chip")
    end
    ui.el(key .. "-title", key .. "-head", "span")
    ui.classes(key .. "-title", "wk-title")
    ui.el(key .. "-by", key, "div")
    ui.classes(key .. "-by", "wk-by")
    ui.el(key .. "-byt", key .. "-by", "span")
    ui.classes(key .. "-byt", "wk-byt")
    if item.action ~= nil then
        ui.el(key .. "-act", key .. "-by", "button")
        ui.classes(key .. "-act", if item.action == "abandon" then "wk-act abandon" else "wk-act")
        ui.text(key .. "-act", if item.action == "abandon" then "Abandon" else "Resume")
        ui.bind(key .. "-act", "click")
    end
    ui.el(key .. "-why", key, "div")
    ui.classes(key .. "-why", "wk-why")
    fill(ui, key, item)
    table.insert(rows, key)
    runs[key] = { uid = item.uid, action = item.action }
end

local function fillSpend(ui: any, key: string, job: any)
    ui.text(key .. "-name", job.name)
    for position, item in job.meters do
        local window = key .. "-w" .. position
        ui.attr(window, "data-tone", if item.reached then "warning" else "muted")
        ui.attr(window .. "-meter", "data-fill", tostring(item.fill))
        ui.attr(window .. "-meter", "aria-label", item.label)
        ui.attr(window .. "-meter", "aria-valuenow", tostring(item.now))
        ui.attr(window .. "-meter", "aria-valuemax", tostring(item.max))
        ui.text(window .. "-text", item.text)
    end
end

local function spendRow(ui: any, index: number, job: any)
    local key = "s" .. index
    ui.el(key, SPEND, "div")
    ui.classes(key, "wk-job")
    ui.el(key .. "-name", key, "div")
    ui.classes(key .. "-name", "wk-job-name")
    for position in job.meters do
        local window = key .. "-w" .. position
        ui.el(window, key, "div")
        ui.classes(window, "wk-window")
        ui.el(window .. "-meter", window, "div")
        ui.classes(window .. "-meter", "wk-meter")
        ui.attr(window .. "-meter", "role", "meter")
        ui.attr(window .. "-meter", "aria-valuemin", "0")
        ui.el(window .. "-text", window, "div")
        ui.classes(window .. "-text", "wk-spent")
    end
    fillSpend(ui, key, job)
    table.insert(spendDrawn, key)
end

local function drawSpend(ui: any, model: any)
    local parts: { string } = { tostring(model.spendMore) }
    for _, job in model.spend do
        table.insert(parts, "job " .. job.uid)
        for _, item in job.meters do table.insert(parts, item.per) end
    end
    local shape = table.concat(parts, " ")
    if shape == spendShape then
        for index, job in model.spend do fillSpend(ui, "s" .. index, job) end
        return
    end
    spendShape = shape
    for _, key in spendDrawn do ui.remove(key) end
    spendDrawn = {}
    for index, job in model.spend do spendRow(ui, index, job) end
    if model.spendMore > 0 then
        local jobs = if model.spendMore == 1 then " more job" else " more jobs"
        ui.el("spend-more", SPEND, "div")
        ui.classes("spend-more", "wk-more")
        ui.text("spend-more", "and " .. model.spendMore .. jobs .. " with a spend limit")
        table.insert(spendDrawn, "spend-more")
    end
    ui.classes(SPEND, if #spendDrawn > 0 then "wk-spend on" else "wk-spend")
end

local function structure(model: any): string
    local parts: { string } = { tostring(model.more) }
    for _, item in model.rows do
        table.insert(parts, table.concat({ item.uid, item.action or "", if item.chip ~= nil then "c" else "" }, ""))
    end
    return table.concat(parts, "")
end

local function draw(ui: any, model: any)
    ui.text("txt", model.text)
    ui.attr(WIDGET, "data-tone", model.tone)
    ui.attr(WIDGET, "aria-label", "kata worker: " .. model.text)
    ui.attr("ring", "data-fill", tostring(math.floor(model.value * RING_STEPS + 0.5)))
    ui.text("foot-name", model.footer.name)
    ui.text("foot-activity", model.footer.activity)
    drawSpend(ui, model)
    local sig = structure(model)
    if sig == drawn then
        for index, item in model.rows do fill(ui, rows[index], item) end
        return
    end
    drawn = sig
    for _, key in rows do ui.remove(key) end
    if moreDrawn then ui.remove("more") end
    rows, runs = {}, {}
    for index, item in model.rows do row(ui, index, item) end
    moreDrawn = model.more > 0
    if moreDrawn then
        ui.el("more", LIST, "div")
        ui.classes("more", "wk-more")
        ui.text("more", "and " .. model.more .. " more held")
    end
    -- The run the user was on stays selected when it is still there, else the row at the same place.
    local index = math.max(1, math.min(#rows, selected))
    for position, key in rows do
        if runs[key].uid == selectedUid then index = position end
    end
    select(ui, index)
end

-- Sends the selected run's button, or a button's own act, to the mount and closes the card.
local function press(ui: any, key: string, action: string, uid: string)
    ui.send(key, action, uid)
    setOpen(ui, false)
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
        ui.el(LIST, CARD, "div")
        ui.classes(LIST, "wk-list")
        ui.attr(LIST, "tabindex", "0")
        ui.attr(LIST, "aria-label", "Held runs")
        ui.shortcut(LIST, "up", "prev")
        ui.shortcut(LIST, "down", "next")
        ui.shortcut(LIST, "enter", "press")
        ui.el(SPEND, CARD, "div")
        ui.attr(SPEND, "tabindex", "0")
        ui.attr(SPEND, "role", "group")
        ui.attr(SPEND, "aria-label", "Spend limits")
        ui.el("spend-head", SPEND, "div")
        ui.classes("spend-head", "wk-spend-head")
        ui.text("spend-head", "Spend limits")
        ui.el("foot", CARD, "div")
        ui.classes("foot", "wk-foot")
        ui.el("foot-name", "foot", "span")
        ui.classes("foot-name", "wk-foot-name")
        ui.el("foot-activity", "foot", "span")
        ui.classes("foot-activity", "wk-foot-activity")
        ui.el(JOBS, "foot", "button")
        ui.classes(JOBS, "wk-jobs")
        ui.text(JOBS, "Open Jobs page")
        ui.bind(JOBS, "click")
        setOpen(ui, false)
        draw(ui, model)
    end,
    update = function(ui: any, model: any)
        draw(ui, model)
    end,
    event = function(ui: any, ev: any)
        local run = runs[(ev.key :: string):match("^(r%d+)%-act$") or ""]
        if ev.key == WIDGET and ev.ev == "click" then
            setOpen(ui, not open)
        elseif ev.key == CARD and ev.ev == "dismiss" then
            setOpen(ui, false)
        elseif ev.key == CLOSE and ev.ev == "click" or ev.key == CARD and ev.ev == "shortcut" and ev.value == "close" then
            setOpen(ui, false)
        elseif ev.key == JOBS and ev.ev == "click" then
            press(ui, JOBS, "jobs", "")
        elseif run ~= nil and ev.ev == "click" then
            press(ui, ev.key, run.action :: string, run.uid)
        elseif ev.key == LIST and ev.ev == "shortcut" then
            if ev.value == "prev" then
                select(ui, selected - 1)
            elseif ev.value == "next" then
                select(ui, selected + 1)
            elseif ev.value == "press" and selected > 0 then
                local current = runs[rows[selected]]
                if current.action ~= nil then press(ui, rows[selected] .. "-act", current.action, current.uid) end
            end
        end
    end,
}
