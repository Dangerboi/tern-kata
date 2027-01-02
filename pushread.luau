--!strict

-- The window half's reading of one state push (statepush.luau, snapshot.luau), outside Tern so `luau test/pushread_test.luau` tests
-- its order: the host id and the payload text are read from the url without decoding; a push whose text repeats the last of its key
-- (the host's id, or the pane when the url names none) only says which host its pane is of; anything else is decoded, if the tick may,
-- and received. The worker widget migration is asked after every push that was read, placed or decoded, so a failed settings
-- write is tried again at the next one. window.luau gives it Tern's `tern.json`, the controller, the pane's `own` test and the migration.

local mounts = require("./mounts")
local snapshot = require("./snapshot")

local M = {}

export type Env = {
    json: snapshot.Json,
    -- Whether `pane` is on the window machine's own host (nil: not known), and the id Tern gives the machine it is on (nil: not known).
    own: (cx: any, pane: number) -> (boolean?, number?),
    -- Does nothing once the migration is over.
    migrate: (cx: any) -> (),
    -- A decoded push, with its key: the host id its url names, or `?<pane>` when it names none (as the controller keys it).
    received: (cx: any, snap: snapshot.Snapshot, key: string) -> (),
}

-- Reads one push and says what it cost: "decoded", "placed" (a repeat, no decode) or "deferred" (it needs a decode `mayDecode` forbids).
function M.read(controller: mounts.Controller, env: Env, pane: number, url: string, cx: any, mayDecode: boolean): string
    local raw = snapshot.payloadOf(url)
    local own, machine = env.own(cx, pane)
    if raw ~= nil and controller:repeated(snapshot.hostOf(url), raw, pane, own, machine) then
        env.migrate(cx)
        return "placed"
    end
    if not mayDecode then return "deferred" end
    local snap = snapshot.decode(url, env.json)
    if snap == nil then return "decoded" end
    local host = snapshot.hostOf(url)
    -- Before the controller notes the text as read, so a push Tern stopped here is told again at its next read: every call after
    -- the stop raises. Another error of it does not keep the push from being drawn.
    local told, err = (pcall :: any)(env.received, cx, snap, host or ("?" .. pane))
    controller:receive(snap, raw, pane, own, host, machine)
    env.migrate(cx)
    if not told then error(err, 0) end
    return "decoded"
end

return M
