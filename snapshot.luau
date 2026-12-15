--!strict

-- The snapshot of host state the Host state push carries to windows, as plain data: no Tern call is made here, so the rules are
-- tested by `luau test/snapshot_test.luau`. The host half (host.luau) builds a `Snapshot` and hands the window's
-- `cx:open` a url made by `encode`; the window half (window.luau) claims the url, reads it with `decode`, and starts from the
-- copy in `tern.kv` (`cut` writes it, `read` reads it back). JSON is not done here (Tern has `tern.json`, a test its own
-- stand-in): the functions that need it take it as `json`.
--
-- The url is `tern-kata:state?v=<VERSION>&d=<the snapshot as JSON, percent-encoded>`. A window without this plugin's window half
-- drops the url (Tern logs "no plugin claimed the link" and shows nothing), so the push is safe to send to every window. A
-- version the reader does not know is ignored, whole.
--
-- A snapshot is a set of sections, each a field of the table (`worker` today). A section is one entry of `SECTIONS`: how it is
-- cut to what the push may carry, how a value read back is checked, and how one unit of it is shed when the encoding is over
-- MAX_BYTES. A new section is a new entry there and a field in `Snapshot`; no existing section or reader changes. A field the
-- table has no section for is left out, and a section that fails its check is dropped without taking the others.

local widgets = require("./widgets")
local workersummary = require("./workersummary")

local M = {}

M.VERSION = 1
M.PREFIX = "tern-kata:state"
-- The `tern.kv` key of the copy of the snapshot the host half writes, which a window on the session host's machine starts from.
M.KV_KEY = "state.snapshot"
-- What one encoded snapshot may weigh in JSON, before percent-encoding. Tern documents no limit on a url, and a window decodes it
-- inside the 50 ms a link route has.
M.MAX_BYTES = 32768
-- Held runs a snapshot carries; the rest are counted in `heldMore`.
M.MAX_HELD = 40
M.TITLE_CHARS = 80
M.REASON_CHARS = 300
M.NAME_CHARS = 80

export type Held = workersummary.Held
-- The worker's summary as the push carries it: `heldMore` held runs came after the last of `held` and were left out (a summary
-- to be sent has none left out yet, so it may leave `heldMore` unset; one read back always has it).
export type Worker = {
    executor: string, pid: number, running: number, capacity: number, inUse: number, held: { Held }, heldMore: number?,
}
export type Snapshot = { worker: Worker? }

export type Json = { encode: (any) -> string, decode: (string) -> any }

type Section = {
    name: string,
    -- The value as the push may carry it, or nil to carry none; takes a value of the section's own type.
    cut: (value: any) -> any?,
    -- A value read back (decoded JSON, or `tern.kv`'s copy) as the section's type, or nil when it is not one.
    clean: (value: any) -> any?,
    -- Drops one unit of an encoded value, the least useful; false when there is nothing left to drop.
    shed: (value: any) -> boolean,
}

local function text(value: any): string
    return if type(value) == "string" then value else ""
end

local function whole(value: any): number
    return if type(value) == "number" and value == value and value >= 0 then value else 0
end

local function list(value: any): { any }
    return if type(value) == "table" then value else {}
end

local function cutHeld(run: Held): Held
    return {
        uid = run.uid, job = widgets.cut(run.job, M.NAME_CHARS), ref = widgets.cut(run.ref, M.NAME_CHARS),
        title = widgets.cut(run.title, M.TITLE_CHARS), reason = widgets.cut(run.reason, M.REASON_CHARS),
        resumable = run.resumable, abandonable = run.abandonable, heldAt = run.heldAt,
    }
end

local function cutWorker(value: any): any?
    local summary = value :: Worker
    local held: { Held } = {}
    for index = 1, math.min(#summary.held, M.MAX_HELD) do table.insert(held, cutHeld(summary.held[index])) end
    return {
        executor = widgets.cut(summary.executor, M.NAME_CHARS), pid = summary.pid, running = summary.running,
        capacity = summary.capacity, inUse = summary.inUse, held = held,
        heldMore = (summary.heldMore or 0) + #summary.held - #held,
    }
end

local function cleanWorker(value: any): any?
    if type(value) ~= "table" or type(value.executor) ~= "string" or type(value.pid) ~= "number" then return nil end
    local held: { Held } = {}
    for _, run in list(value.held) do
        if type(run) ~= "table" then continue end
        table.insert(held, {
            uid = text(run.uid), job = text(run.job), ref = text(run.ref), title = text(run.title), reason = text(run.reason),
            resumable = run.resumable == true, abandonable = run.abandonable == true,
            heldAt = if type(run.heldAt) == "number" then run.heldAt else nil,
        })
    end
    local worker: Worker = {
        executor = value.executor, pid = value.pid, running = whole(value.running), capacity = whole(value.capacity),
        inUse = whole(value.inUse), held = held, heldMore = whole(value.heldMore),
    }
    return worker
end

local function shedWorker(value: any): boolean
    local worker = value :: Worker
    if #worker.held == 0 then return false end
    table.remove(worker.held)
    worker.heldMore = (worker.heldMore or 0) + 1
    return true
end

-- In the order a snapshot's fields are written; the last section sheds first.
local SECTIONS: { Section } = {
    { name = "worker", cut = cutWorker, clean = cleanWorker, shed = shedWorker },
}

-- The snapshot as the push and `tern.kv` carry it: versioned, every section cut, none over MAX_BYTES once encoded as JSON (the
-- sections shed their least useful units, the last section first, until it fits). `json` measures it.
function M.cut(snap: Snapshot, json: Json?): { [string]: any }
    local out: { [string]: any } = { v = M.VERSION }
    for _, section in SECTIONS do
        local value = (snap :: any)[section.name]
        if value ~= nil then out[section.name] = section.cut(value) end
    end
    if json == nil then return out end
    local size = #json.encode(out)
    for index = #SECTIONS, 1, -1 do
        local section = SECTIONS[index]
        while size > M.MAX_BYTES and out[section.name] ~= nil and section.shed(out[section.name]) do
            size = #json.encode(out)
        end
    end
    return out
end

-- The snapshot of a value read back: decoded JSON or `tern.kv`'s copy. nil for anything that is not a snapshot of a version this
-- reader knows.
function M.read(value: any): Snapshot?
    if type(value) ~= "table" or value.v ~= M.VERSION then return nil end
    local snap: { [string]: any } = {}
    for _, section in SECTIONS do
        if value[section.name] ~= nil then snap[section.name] = section.clean(value[section.name]) end
    end
    return snap :: Snapshot
end

-- Percent-encodes every byte but the unreserved ones, so the JSON travels as one query value; and back. A `%` not followed by two
-- hex digits stays as it is.
function M.escape(raw: string): string
    return (raw:gsub("[^%w%-_.~]", function(c: string): string return string.format("%%%02X", string.byte(c)) end))
end

function M.unescape(encoded: string): string
    return (encoded:gsub("%%(%x%x)", function(hex: string): string return string.char(tonumber(hex, 16) :: number) end))
end

-- Whether a link is a state url; a prefix test, since the window half asks it of every link clicked in Tern.
function M.claims(url: string): boolean
    local prefix = M.PREFIX .. "?"
    return url:sub(1, #prefix) == prefix
end

-- The url that carries `text`, a snapshot's `cut` as JSON.
function M.url(text: string): string
    return M.PREFIX .. "?v=" .. M.VERSION .. "&d=" .. M.escape(text)
end

function M.encode(snap: Snapshot, json: Json): string
    return M.url(json.encode(M.cut(snap, json)))
end

-- The snapshot a state url carries; nil when it is not one, names a version this reader does not know, or its JSON is not a
-- snapshot. The version is read before the JSON is decoded.
function M.decode(url: string, json: Json): Snapshot?
    if not M.claims(url) then return nil end
    local version = url:match("[?&]v=(%d+)")
    if tonumber(version) ~= M.VERSION then return nil end
    local data = url:match("[?&]d=([^&]*)")
    if data == nil then return nil end
    local ok, decoded = pcall(json.decode, M.unescape(data))
    if not ok then return nil end
    return M.read(decoded)
end

return M
