--!strict

-- The Kata sidebar (sidebarmodel.luau is its model, ui-sidebar.luau its bundle) as a mount for the controller (mounts.luau): in
-- Tern's sidebar, on while the user's choice (Toggle Kata sidebar) is on, drawn again when the focus moves to a pane in another
-- folder. `open` is how a row or the foot reaches the kata Pane: window.luau gives it `openKata`. `create` opens the quick-create
-- modal for the folder the sidebar shows.

local focusproject = require("./focusproject")
local mounts = require("./mounts")
local sidebarmodel = require("./sidebarmodel")
local snapshot = require("./snapshot")

local M = {}

M.ID = "sidebar"
M.TOGGLE = "mounts.sidebar"

function M.def(open: (cx: any, act: string?, value: string) -> (), create: (cx: any) -> ()): mounts.Def
    return {
        id = M.ID,
        ui = "sidebar",
        slot = "sidebar.panel",
        toggle = M.TOGGLE,
        follows_focus = true,
        model = function(state: snapshot.Snapshot, _now: number, view: mounts.View): any?
            return sidebarmodel.of(focusproject.of(state, view.folder))
        end,
        event = function(ev: any, cx: any)
            if ev.ev == "select-issue" and type(ev.value) == "string" and ev.value ~= "" then
                open(cx, "select-issue", ev.value)
            elseif ev.ev == "create" then
                create(cx)
            elseif ev.ev == "open-pane" then
                open(cx, nil, "")
            end
        end,
    }
end

return M
