--!strict

-- The mounted worker widget (workercard.luau is its model, ui-worker.luau its bundle) as a mount for the controller (mounts.luau):
-- in the widget bar, on while the user's choice (Toggle worker widget) is on and a worker runs on the session host, its model
-- built again every minute while runs are held, for their ages.

local mounts = require("./mounts")
local snapshot = require("./snapshot")
local workercard = require("./workercard")

local def: mounts.Def = {
    id = "worker",
    ui = "worker",
    slot = "statusbar.widget",
    toggle = "mounts.worker",
    model = function(state: snapshot.Snapshot, now: number): any?
        return workercard.of(state.worker, now)
    end,
    tick = function(state: snapshot.Snapshot): number?
        return workercard.tick(state.worker)
    end,
}

return def
