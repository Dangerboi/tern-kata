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
    -- Shows the modal for `focus` (focusproject.of's answer), its Body starting as `body`. While one is open the open one takes focus
    -- and keeps its text and key. True when that open form left a `body` unused that it did not start from, for the caller to say so.
    open: (focus: quickcreate.Focus, body: string?) -> boolean,
}

function M.new(
    controller: mounts.Controller,
    mint: () -> string,
    send: (cx: any, request: quickcreate.Request) -> (),
    openPane: (cx: any) -> ()
): Create
    local isOpen = false
    local model: quickcreate.Model = { project = nil, message = nil, body = nil, error = nil, again = 0 }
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
                    model = { project = model.project, message = model.message, body = model.body, error = refusal, again = model.again }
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
        open = function(focus: quickcreate.Focus, body: string?): boolean
            local function begin(): quickcreate.Model
                isOpen = true
                keyer = quickcreate.newKeyer(mint)
                model = quickcreate.of(focus, body)
                return model
            end
            local shown
            if isOpen then
                -- Focuses the open one; when it was gone (Tern dismissed it and its `closed` had not come), this opening is a new one,
                -- for `focus`.
                local again = { project = model.project, message = model.message, body = model.body, error = nil, again = model.again + 1 }
                shown = controller:open("create", again, begin)
                if shown == "updated" then model = again end
            else
                shown = controller:open("create", begin())
            end
            if shown == nil then isOpen = false end
            return body ~= nil and body ~= model.body and shown == "updated" and model.project ~= nil
        end,
    }
end

return M
