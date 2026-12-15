--!strict

-- The `[ui.menu]` bundle: the Issue actions menu. It draws the Issue's ref as a head and Tern's own menu below it (`ui.menu`), and
-- sends the row that was chosen, or "" for a cancel, as a `choose` event; window.luau (menumount.luau) acts on it and unmounts the
-- mount. A UI bundle has no I/O and no pointer position, so the head sits where ui-menu's CSS puts it, where the palette opens.

local HEAD = "head"

local function show(ui: any, model: any)
    ui.text(HEAD, model.ref)
    ui.attr(HEAD, "aria-label", "Issue actions for " .. model.ref)
    ui.menu(HEAD, model.rows)
end

return {
    mount = function(ui: any, model: any)
        ui.el(HEAD, "", "div")
        ui.classes(HEAD, "im-head")
        show(ui, model)
    end,
    update = function(ui: any, model: any)
        show(ui, model)
    end,
    event = function(ui: any, ev: any)
        if ev.ev == "menu" then ui.send(HEAD, "choose", ev.value) end
    end,
}
