--!strict

-- The quick-create modal as a mount for the controller (mounts.luau): opened by a command (or the sidebar's ＋) for the focused
-- folder's Project, it goes when the form is sent or cancelled. Create checks the form (quickcreate.luau), hands the kata Pane its
-- `create-issue` request and closes the modal; the Pane's toast says how it went. `send` and `openPane` are how window.luau reaches
-- the Pane; the modal never waits for either.

local mounts = require("./mounts")
local quickcreate = require("./quickcreate")

local M = {}

export type Create = {
    def: mounts.Def,
    -- Shows the modal for `focus` (focusproject.of's answer). While one is open the open one takes focus and keeps its text and key.
    open: (focus: quickcreate.Focus) -> (),
}

function M.new(
    controller: mounts.Controller,
    mint: () -> string,
    send: (cx: any, request: quickcreate.Request) -> (),
    openPane: (cx: any) -> ()
): Create
    local isOpen = false
    local model: quickcreate.Model = { project = nil, message = nil, error = nil, again = 0 }
    local keyer: quickcreate.Keyer? = nil
    local def: mounts.Def = {
        id = "create",
        title = "the Quick-create modal",
        ui = "create",
        slot = "overlay.modal",
        on_demand = true,
        event = function(ev: any, cx: any)
            if ev.ev == "create" then
                local project = model.project
                local form = quickcreate.decode(tostring(ev.value))
                local current = keyer
                if not isOpen or project == nil or form == nil or current == nil then return end
                local refusal = quickcreate.refusal(form)
                if refusal ~= nil then
                    model = { project = model.project, message = model.message, error = refusal, again = model.again }
                    controller:open("create", model)
                    return
                end
                local request = quickcreate.request(form, project, "")
                request.key = quickcreate.keyFor(current, request, mint)
                isOpen = false
                controller:close("create")
                send(cx, request)
            elseif ev.ev == "open-pane" then
                if not isOpen then return end
                isOpen = false
                controller:close("create")
                openPane(cx)
            elseif ev.ev == "cancel" then
                if not isOpen then return end
                isOpen = false
                controller:close("create")
            end
        end,
        closed = function()
            isOpen = false
        end,
    }
    return {
        def = def,
        open = function(focus: quickcreate.Focus)
            if isOpen then
                local again = { project = model.project, message = model.message, error = nil, again = model.again + 1 }
                local shown = controller:open("create", again)
                if shown == "updated" then
                    model = again
                    return
                end
                -- The open one was gone (Tern dismissed it and its `closed` had not come), or Tern refused the mount: this opening is a
                -- new one, for `focus`.
                isOpen = false
                if shown == nil then return end
            end
            isOpen = true
            keyer = quickcreate.newKeyer(mint)
            model = quickcreate.of(focus)
            if controller:open("create", model) == nil then isOpen = false end
        end,
    }
end

return M
