--!strict

-- The Kata sidebar (sidebarmodel.luau is its model, ui-sidebar.luau its bundle) as a mount for the controller (mounts.luau): in
-- Tern's sidebar, on while the user's choice (Toggle Kata sidebar) is on, drawn again when the focus moves to a pane in another
-- folder. `open` is how a row or the foot reaches the kata Pane: window.luau gives it `openKata`; `create` opens the quick-create
-- modal for the folder the sidebar shows. The Waiting on you section (waitingmodel.luau) is the window's own: `watch` says what the
-- window sees of its agents, `go` goes to one as Go to waiting agent does, and the model is built again every minute while an agent
-- waits, for the ages. `seen` runs once the panel is mounted in this window, to read what the waiting agents ask: the window reads it
-- only while the sidebar is on here, and the panel can come from a toggle in another window or a reload.

local focusproject = require("./focusproject")
local mounts = require("./mounts")
local sidebarmodel = require("./sidebarmodel")
local snapshot = require("./snapshot")
local waitingmodel = require("./waitingmodel")

local M = {}

M.ID = "sidebar"
M.TOGGLE = "mounts.sidebar"

-- Ms between two builds of the model while an agent waits: ages are minutes at the finest.
M.TICK_MS = 60000

local function rowsOf(watch: () -> waitingmodel.Watch, state: snapshot.Snapshot, now: number): { waitingmodel.Row }
    local seen = watch()
    return waitingmodel.rows(seen.agents, seen.order, seen.since, state.agents or {}, now, seen.own)
end

function M.def(open: (cx: any, act: string?, value: string) -> (), create: (cx: any) -> (), go: (cx: any, pane: number) -> (), watch: () -> waitingmodel.Watch,
    seen: (cx: any) -> ()): mounts.Def
    return {
        id = M.ID,
        title = "the Kata sidebar",
        ui = "sidebar",
        slot = "sidebar.panel",
        toggle = M.TOGGLE,
        follows_focus = true,
        model = function(state: snapshot.Snapshot, now: number, view: mounts.View): any?
            return sidebarmodel.of(focusproject.of(state, view.folder), rowsOf(watch, state, now))
        end,
        tick = function(state: snapshot.Snapshot): number?
            return if #rowsOf(watch, state, os.time()) > 0 then M.TICK_MS else nil
        end,
        mounted = seen,
        event = function(ev: any, cx: any)
            if ev.ev == "select-issue" and type(ev.value) == "string" and ev.value ~= "" then
                open(cx, "select-issue", ev.value)
            elseif ev.ev == "create" then
                create(cx)
            elseif ev.ev == "go-waiting" and type(ev.value) == "string" and tonumber(ev.value) ~= nil then
                go(cx, tonumber(ev.value) :: number)
            elseif ev.ev == "open-pane" then
                open(cx, nil, "")
            end
        end,
    }
end

return M
