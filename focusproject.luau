--!strict

-- The one reader of a folder's Project and its ready Issues in the Host state push (snapshot.luau's `bindings` and `ready`
-- sections). The Kata sidebar draws it; a command that needs the focused folder's Project (a quick-create, an Issue picker) asks
-- it the same question, so every one of them says "reading", "no Project" and "stale" by the same rule. Pure data, no Tern call:
-- `luau test/focusproject_test.luau`.
--
-- `kind` says what is known of the folder:
--   "none"       no folder to ask about (no focused pane, or one with no folder);
--   "reading"    the host has not read this folder yet (it is not in the snapshot): never to be shown as "no Project";
--   "unopened"   a repository whose top folder the host has not read (`ofRepo` alone): it reads the folders terminals are in, each
--                exactly, so one in a subfolder does not tell it and waiting alone does not help;
--   "unbound"    the snapshot lists the folder with no Binding;
--   "error"      the folder's Binding could not be read (`err` says why);
--   "project"    a bound folder: `project`, `total` ready Issues of which `issues` are listed (the first rows, in kata's priority
--                order), `onDaemon` false when the daemon has no Project of that name, `stale` when the list is the last good one
--                after a failed read;
--   "unreadable" the last read failed and this folder was never read;
--   "outdated"   the tern-kata binary on the session host has no `snapshot`; "missing" it has no tern-kata.

local snapshot = require("./snapshot")

local M = {}

export type Focus = {
    kind: string,
    project: string?,
    err: string?,
    total: number,
    issues: { snapshot.ReadyIssue },
    onDaemon: boolean,
    stale: boolean,
}

local function focus(kind: string, extra: { [string]: any }?): Focus
    local out: Focus = { kind = kind, project = nil, err = nil, total = 0, issues = {}, onDaemon = true, stale = false }
    if extra ~= nil then for key, value in extra do (out :: any)[key] = value end end
    return out
end

function M.of(state: snapshot.Snapshot, folder: string?): Focus
    if folder == nil or folder == "" then return focus("none") end
    local bindings = state.bindings
    if bindings == nil then return focus("reading") end
    if bindings.status == "outdated" or bindings.status == "missing" then return focus(bindings.status) end
    local stale = bindings.status == "stale"
    local entry = bindings.folders[folder]
    if entry == nil then return focus(if stale then "unreadable" else "reading") end
    if entry.err ~= nil then return focus("error", { err = entry.err }) end
    local name = entry.project
    if name == nil then return focus("unbound") end
    local ready = if state.ready ~= nil then state.ready[name] else nil
    if ready == nil then return focus("reading") end
    return focus("project", { project = name, total = ready.total, issues = ready.issues, onDaemon = ready.onDaemon, stale = stale })
end

-- `path` with `/` separators and none at its end, so paths compare by whole segments.
local function normal(path: string): string
    return (path:gsub("\\", "/"):gsub("/+$", ""))
end

-- What is known for an Issue about a diff of the repository at `root`: the folder of the pane showing it when that folder is `root`
-- or under it and the host has read its Binding, else `root`.
function M.ofRepo(state: snapshot.Snapshot, folder: string?, root: string): Focus
    local base = normal(root)
    local bindings = state.bindings
    if folder ~= nil and folder ~= "" then
        local inside = normal(folder)
        local known = bindings ~= nil and bindings.folders[folder] ~= nil
        if known and (inside == base or inside:sub(1, #base + 1) == base .. "/") then return M.of(state, folder) end
    end
    -- The snapshot names folders as their panes do, which on Windows may write the separators another way than git.
    local key = root
    if bindings ~= nil and bindings.folders[root] == nil then
        for name in bindings.folders do
            if normal(name) == base then
                key = name
                break
            end
        end
    end
    if bindings ~= nil and bindings.status == "ok" and bindings.folders[key] == nil then return focus("unopened") end
    return M.of(state, key)
end

-- The ref the kata Pane opens an Issue by: the Project's name and the short id.
function M.ref(project: string, id: string): string
    return project .. "/" .. id
end

return M
