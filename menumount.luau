--!strict

-- The Issue actions menu as a mount for the controller (mounts.luau): opened for one Issue, it goes when a row is chosen or the
-- menu is cancelled. What a chosen row does is `onChoice`'s (window.luau: a Pane act, or a copy in the window); which row does what
-- is issuemenu.luau's.

local issuemenu = require("./issuemenu")
local mounts = require("./mounts")

local M = {}

export type Menu = {
    def: mounts.Def,
    -- Shows the menu for the Issue `shortID` of Project `project`; one menu at a time, a second opening replaces the first.
    open: (project: string, shortID: string) -> (),
}

function M.new(controller: mounts.Controller, onChoice: (cx: any, choice: issuemenu.Choice) -> ()): Menu
    local project: string? = nil
    local shortID = ""
    local def: mounts.Def = {
        id = "menu",
        title = "the Issue actions menu",
        ui = "menu",
        slot = "context.menu",
        on_demand = true,
        event = function(ev: any, cx: any)
            if ev.ev ~= "choose" then return end
            local target = project
            project = nil
            controller:close("menu")
            if target == nil then return end
            local choice = issuemenu.choose(tostring(ev.value), target, shortID)
            if choice ~= nil then onChoice(cx, choice) end
        end,
        closed = function()
            project = nil
        end,
    }
    return {
        def = def,
        open = function(p: string, id: string)
            project, shortID = p, id
            if controller:open("menu", issuemenu.of(p, id)) == nil then project = nil end
        end,
    }
end

return M
