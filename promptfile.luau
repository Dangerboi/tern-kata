--!strict

-- The one rule for naming a tern-kata agent's prompt file in text (a command line, a tab's running line): the whole path
-- `agent-prompts/prompt-<random>.md` or `agent-prompts/prompt-<starter>-<random>.md`, with either slash. It is not followed by a
-- name character or a dot, so `<prompt>.md.token` (a secret file beside it) is another file. The path may stand as the `@<path>`
-- word omp reads or as the wrapper's `--prompt-file=<path>` flag, which a reopened chat's line keeps. Go (internal/model
-- promptTail) and the omp extension (promptFileFromArgv, which reads omp's own `@` words) apply the same rule.

local M = {}

-- Where the first prompt file in `text` starts and ends, nil when there is none.
function M.span(text: string?): (number?, number?)
    if type(text) ~= "string" then return nil, nil end
    local init = 1
    while true do
        local s, e = text:find("agent%-prompts[/\\]prompt%-[%w_%-]+%.md", init)
        if s == nil or e == nil then return nil, nil end
        local after = text:sub(e + 1, e + 1)
        if after == "" or not after:find("[%w_.]") then return s, e end
        init = e + 1
    end
end

-- The prompt file `text` names, as one key whatever its folder, slash or surroundings: `agent-prompts/prompt-<...>.md`. The host half's
-- agents section (snapshot.luau) and an agent's command line both reach it, so the two meet on the same text. nil when there is none.
function M.key(text: string?): string?
    local s, e = M.span(text)
    if s == nil or e == nil or type(text) ~= "string" then return nil end
    return (text:sub(s, e):gsub("\\", "/"))
end

function M.has(text: string?): boolean
    return (M.span(text)) ~= nil
end

-- The key in the `agents` section (snapshot.luau) of the agent in `block`.
function M.blockKey(block: string): string
    return "block:" .. block
end

-- The text that names the prompt file of the agent in `pane`: `command`, the agent block's command line as Tern lists it. Tern
-- lists none (tern.json.null) for a program it started without a shell, as cmd.exe's arguments are; then it is the key that
-- `agents`, the `agents` section of this machine's own host, holds for the block, or nil. A pane id of this machine is its
-- block id, and another host's pane ids are tagged above any block id, so they match none.
function M.command(command: any, pane: number, agents: { [string]: string }?): string?
    if type(command) == "string" then return command end
    if agents == nil then return nil end
    return agents[M.blockKey(string.format("%.0f", pane))]
end

-- The `project#id` of the Issue the agent in `pane` works on, when `agents` (see command) knows the pane's block.
function M.issueRef(pane: number, agents: { [string]: string }?): string?
    local key = M.command(nil, pane, agents)
    return if key ~= nil and agents ~= nil then agents[key] else nil
end

-- The Project and short id of `ref` (see issueRef), nil when tern-kata could not open it: `select-issue`
-- takes `<project>/<short_id>` and refuses these characters in either part (internal/model ParseIssueRef).
function M.openable(ref: string?): (string?, string?)
    if ref == nil then return nil, nil end
    local project, shortID = ref:match("^([^#]+)#([^#]+)$")
    if project == nil or shortID == nil or (project .. shortID):find("[/?%%\\%z\r\n]") then return nil, nil end
    return project, shortID
end

-- The block of the kata Pane that started the agent, which the file's name carries; nil for a split agent's name.
function M.starter(text: string?): number?
    local s, e = M.span(text)
    if s == nil or e == nil or type(text) ~= "string" then return nil end
    local block = text:sub(s, e):match("prompt%-(%d+)%-[%w_%-]+%.md$")
    return block and tonumber(block) or nil
end

-- Whether the agent in `pane` can be a waiting row, so what it asks is worth reading (it opens a transcript): `command`, Tern's
-- own command line, names a prompt file, or there is none and the pane is this machine's, whose host's push may still name it.
-- Tern packs another machine's pane id with bit 52 set.
function M.mayWait(pane: number, command: any): boolean
    if type(command) == "string" then return M.has(command) end
    return pane < 2 ^ 52
end

-- The agent in `pane` as the relay pass's tab placement reads it (placement.plan): the starter from `command`, Tern's own
-- command line, alone. One listed with none has no marker there, though its block may be known by then (`command` above).
function M.relayAgent(pane: number, command: any): { pane: number, marker: number? }
    return { pane = pane, marker = M.starter(command) }
end

-- The key of the agent the kata Pane asks this window to bring back from its parked panes, for the file the Pane opens to ask
-- (internal/data askWindowToUnpark): `unpark-agent/<the prompt file's name>`. nil for any other path.
function M.unparkAsk(path: string): string?
    local name = path:match("[/\\]unpark%-agent[/\\](prompt%-[%w_%-]+%.md)$")
    return if name ~= nil then "agent-prompts/" .. name else nil
end

-- Whether `path` is a prompt file and nothing else.
function M.isPath(path: string): boolean
    local s, e = M.span(path)
    return s ~= nil and e == #path
end

return M
