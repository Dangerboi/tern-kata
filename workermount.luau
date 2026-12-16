--!strict

-- The mounted worker widget (workercard.luau is its model, ui-worker.luau its bundle) as a mount for the controller (mounts.luau):
-- in the widget bar, on while the user's choice (Toggle worker widget) is on and a worker runs on the session host, its model
-- built again every minute while runs are held, for their ages. What its card sends (Resume, Abandon, Open Jobs page) is turned
-- into a kata Pane act here; window.luau delivers it. It is also the only worker widget: the host-drawn one it replaced is moved from
-- the bar's `widgets` setting by `migrate`.

local mounts = require("./mounts")
local snapshot = require("./snapshot")
local widgets = require("./widgets")
local workercard = require("./workercard")

local M = {}

local TOGGLE = "mounts.worker"
-- Set once the move from the host-drawn widget has been looked at in this window's machine, so it runs once.
local MIGRATED = "mounts.worker.migrated"
-- The id the host-drawn widget had in the widget bar.
local OLD_WIDGET = "tern-kata/worker"

-- What the card's buttons send (ui-worker.luau `ui.send`): the verb, with the run's uid for Resume and Abandon.
local ACTS: { [string]: string } = { resume = "resume-run", abandon = "abandon-run", jobs = "show-jobs" }

-- The kata Pane act and its value for what the bundle sent; nil for anything else, and for a run button that names no run.
function M.act(ev: { key: string, ev: string, value: string, [string]: any }): (string?, string?)
    local act = ACTS[ev.ev]
    if act == nil or ev.ev ~= "jobs" and ev.value == "" then return nil, nil end
    return act, if ev.ev == "jobs" then "" else ev.value
end

-- The mount: `send` delivers an act to the kata Pane (window.luau's openKata).
function M.def(send: (cx: any, act: string, value: string) -> ()): mounts.Def
    return {
        id = "worker",
        title = "the worker widget",
        ui = "worker",
        slot = "statusbar.widget",
        toggle = TOGGLE,
        -- The worker is the focused pane's host's.
        follows_focus = true,
        model = function(state: snapshot.Snapshot, now: number): any?
            return workercard.of(state.worker, now)
        end,
        tick = function(state: snapshot.Snapshot): number?
            return workercard.tick(state.worker)
        end,
        event = function(ev: any, cx: any)
            local act, value = M.act(ev)
            if act ~= nil then send(cx, act, value :: string) end
        end,
    }
end

-- The window's settings and `tern.kv`, as `migrate` reads and writes them.
export type Migration = {
    get: (name: string) -> any,
    set: (name: string, value: any) -> (),
    kv: { get: (key: string) -> any, set: (key: string, value: any) -> () },
}

-- Once per window machine: an old `tern-kata/worker` in the bar's `widgets` setting (a host-drawn widget no plugin offers any more)
-- is removed and the mount turned on in its place; a bar without it leaves the mount off. The choice is remembered only after the
-- settings write went through, so a failed one is tried again at the next window. Other entries, the dead `tern-kata/waiting`
-- included, stay as they are. `pushed` says this window has received a state push (statepush.luau): only a host plugin that pushes
-- carries the worker section the mount draws, and the old widget is drawn by the host plugin itself, so with an older host plugin
-- (no push yet) the old widget is the only one and stays where it is.
-- Returns whether the migration is over for this machine (done now or earlier); false when it waits for a push or its write failed,
-- so the caller asks again.
function M.migrate(api: Migration, pushed: boolean): boolean
    if api.kv.get(MIGRATED) == true then return true end
    if not pushed then return false end
    local list = api.get("widgets")
    local kept, found = widgets.retire(if type(list) == "table" then list else {}, OLD_WIDGET)
    if found then
        if not pcall(api.set, "widgets", kept) then return false end
        api.kv.set(TOGGLE, true)
    end
    api.kv.set(MIGRATED, true)
    return true
end

-- The migration as the window asks it after every state push it reads, whether decoded or placed: `migration` gives the window's
-- settings and `tern.kv` for the context of the push, and `after` runs once the attempt has ended (the mounts are drawn again). An
-- attempt that raised or whose write failed is made again at the next push; one that ran to its end is not made again.
function M.migrator(migration: (cx: any) -> Migration, after: () -> ()): (cx: any) -> ()
    local over = false
    return function(cx: any)
        if over then return end
        local ok, done = pcall(function(): boolean return M.migrate(migration(cx), true) end)
        over = ok and done == true
        after()
    end
end

return M
