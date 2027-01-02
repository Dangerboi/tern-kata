--!strict

local placement = require("./placement")
local releases = require("./releases")
local panecommands = require("./panecommands")
local waitingtext = require("./waitingtext")
local programstates = require("./programstates")
local waitingagents = require("./waitingagents")
local waitingmodel = require("./waitingmodel")
local attachmentview = require("./attachmentview")
local promptfile = require("./promptfile")
local mounts = require("./mounts")
local sidebarmodel = require("./sidebarmodel")
local sidebarmount = require("./sidebarmount")
local snapshot = require("./snapshot")
local workermount = require("./workermount")
local menumount = require("./menumount")
local issueref = require("./issueref")
local createmount = require("./createmount")
local quickcreate = require("./quickcreate")
local focusproject = require("./focusproject")
local pushread = require("./pushread")
local statepull = require("./statepull")
local panewatch = require("./panewatch")
local faceid = require("./faceid")
local heldnotice = require("./heldnotice")

-- The Panes `Update tern-kata` launched: they run the tern-kata program but are not a kata to link or mark.
-- Kept in `tern.kv` too, because a plugin reload (a local update brings the plugin along) empties this table while the
-- Pane is still open; `pane_closed` removes the id from both.
local KV_UPDATE_PANES = "update.panes"
local UPDATE_PANE_TTL = 24 * 60 * 60
local updatePanes: { [number]: boolean } = {}

-- `tern.kv` is shared by every window, so the key is read, changed by one id and written back in one step rather than
-- written from this VM's copy. Entries carry the time they were added; one older than a day is dropped, so an id left
-- behind by a Pane that ended while no window was open cannot outlive a later Pane that reuses it.
local function readUpdatePanes(): { { pane: number, at: number } }
    local entries: { { pane: number, at: number } } = {}
    local ok, saved = pcall(tern.kv.get, KV_UPDATE_PANES)
    if not ok or type(saved) ~= "table" then return entries end
    local now = os.time()
    for _, e in saved :: { any } do
        if type(e) == "table" and type(e.pane) == "number" and type(e.at) == "number" and now - e.at < UPDATE_PANE_TTL then
            table.insert(entries, {pane = e.pane, at = e.at})
        end
    end
    return entries
end

local function changeUpdatePanes(id: number, add: boolean)
    local entries = readUpdatePanes()
    for i = #entries, 1, -1 do
        if entries[i].pane == id then table.remove(entries, i) end
    end
    if add then table.insert(entries, {pane = id, at = os.time()}) end
    tern.kv.set(KV_UPDATE_PANES, if #entries > 0 then entries else nil)
    if add then updatePanes[id] = true else updatePanes[id] = nil end
end

for _, e in readUpdatePanes() do updatePanes[e.pane] = true end
-- A kata Pane has the title `tern-kata` (which the binary sets), or a program whose file name is tern-kata or
-- tern-kata.exe, split on either path separator so Windows paths match. A longer name merely containing it does not.
local function isKataProgram(program: string?): boolean
    if program == nil then return false end
    local name = (program:match("[^/\\]*$") or ""):lower()
    return name == "tern-kata" or name == "tern-kata.exe"
end

local function isKata(info: PaneInfo?): boolean
    return info ~= nil and info.exited == nil and not updatePanes[info.pane]
        and (info.title == "tern-kata" or isKataProgram(info.program))
end

-- kata's mark, the katakana ka from kata's favicon, replaces the terminal icon on kata Panes' tab faces. Tern's program icons
-- take only its built-in names, and a terminal running tern-kata has no program key for a `data-program` rule, so the
-- stylesheet names each kata Pane by id. The mark is drawn black and tinted to the face's colour (dim, focused or a
-- state's) by Tern's monochrome filter, as Tern's own glyph faces are.
local MARK = "url(\"data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' viewBox='1.25 2.5 26 26' fill='none' "
    .. "stroke='black' stroke-width='2.4' stroke-linecap='round' stroke-linejoin='round'>"
    .. "<path d='M6.5 11.5 H22.5 V20.5 Q22.5 25 18 25.5'/><path d='M13.5 5.5 C13.5 14 10.5 20.5 6 25.5'/></svg>\")"
local marked: { [number]: boolean } = {}
local markCss = ""

local function restyleMarks()
    local faces: { string } = {}
    for pane in marked do
        table.insert(faces, string.format(".tn-face[data-pane='%s']", faceid.of(pane)))
    end
    table.sort(faces)
    local css = ""
    if #faces > 0 then
        local children: { string } = {}
        for i, face in faces do children[i] = face .. " > *" end
        css = table.concat(children, ",\n") .. " {\n\tdisplay: none;\n}\n"
            .. table.concat(faces, ",\n") .. " {\n\tbackground-image: " .. MARK .. ";\n"
            .. "\tbackground-size: contain;\n\tbackground-repeat: no-repeat;\n\tbackground-position: center;\n"
            .. "\tfilter: monochrome(currentColor 1 1px);\n}\n"
    end
    if css ~= markCss then
        markCss = css
        tern.css("mark", css)
    end
end

local function markIf(cx: WindowCx, pane: number)
    local kata = isKata(cx.session:pane(pane))
    if kata == (marked[pane] == true) then return end
    if kata then marked[pane] = true else marked[pane] = nil end
    restyleMarks()
end

-- Everything the plugin knows of one kata Pane while it is open, dropped together by `pane_closed`.
-- The actions owed to a kata Pane still starting, in the order they were asked for (a link's issue, Wrap up, Show held runs),
-- are sent over TSP once its surface is live so an issue reference never passes through a shell and none overwrites another.
type OwedAction = { act: string, value: string }
type PaneState = {
    -- The plugin started this Pane itself.
    launched: boolean,
    -- The pump's chain of looks; on while the plugin is waiting on the Pane to go live.
    looks: panewatch.Looks,
    -- When the current watch of the Pane began (panewatch.luau).
    watch: panewatch.Watch,
    -- The agent states went to the Pane since its title last said tern-kata.
    relayed: boolean,
    owed: { OwedAction },
}
local paneStates: { [number]: PaneState } = {}

local function paneState(pane: number): PaneState
    local st = paneStates[pane]
    if st then return st end
    local created: PaneState = {launched = false, looks = panewatch.looks(), watch = panewatch.start(tern.now()), relayed = false, owed = {}}
    paneStates[pane] = created
    return created
end

local function owe(pane: number, act: string, value: string)
    table.insert(paneState(pane).owed, {act = act, value = value})
end

-- Whether the Pane's own surface is a screen (not a shell, not yet drawn). A pure look: it notes nothing on the Pane's watch (`live` does).
local function surfaceUp(cx: WindowCx, info: PaneInfo): boolean
    local tree = cx.session:surface(info.pane, {depth = 1, nodes = 1})
    return type(tree) == "table" and tree.surface.mode == "screen"
end

-- Whether kata runs in the Pane: it has not quit and its own surface is up, a screen (kata opens `Mode: Screen, Discard: true`, so
-- once it quits Tern keeps no surface and a shell where it quit has none). The program name is no evidence: a `tern-kata worker`
-- typed by hand has that name and no surface, and a kata not yet showing its surface is covered by `waiting` (the title pump).
local function live(cx: WindowCx, info: PaneInfo?): boolean
    if info == nil or info.exited ~= nil then return false end
    local up = surfaceUp(cx, info)
    local st = paneStates[info.pane]
    if up and st then panewatch.sawSurface(st.watch) end
    return up
end

local function waiting(pane: number): boolean
    local st = paneStates[pane]
    return st ~= nil and (st.launched or st.looks.on)
end

-- Links reuse the first kata Pane of the focused Pane's tab that is waited on or live; a parked Pane has no tab. The action is
-- queued on that Pane and sent as soon as kata runs there: at once for a live Pane, when the Pane starts for one the plugin
-- waits on (`waiting`: it launched the Pane, or is pumping its title). Any other Pane found by its title alone may be a shell
-- where kata has quit, and a queued action would run whenever kata next started there, so such a Pane is not reused: a new
-- Pane is launched.
local function existingPane(cx: WindowCx): PaneInfo?
    local focused = cx.session:focused()
    local tab = focused and cx.session:tab_of(focused)
    if not tab then return nil end
    for _, info in cx.session:panes() do
        if info.tab == tab and isKata(info) and (waiting(info.pane) or live(cx, info)) then return info end
    end
    return nil
end

-- Background agents live in a session of this name (internal/model AgentSession), kept out of sight.
local AGENT_SESSION = "kata agents"

local function hiddenTabs(cx: WindowCx, all: { TabInfo }): { [number]: boolean }
    local sessions: { [number]: boolean } = {}
    for _, session in cx.sessions:list() do
        if session.name == AGENT_SESSION then sessions[session.id] = true end
    end
    local tabs: { [number]: boolean } = {}
    for _, tab in all do
        if sessions[tab.session] then tabs[tab.id] = true end
    end
    return tabs
end

-- What the daemon said of the panes (programstates.luau), for the agents Tern's list leaves out; `watchStates` below fills it.
local programWatch = programstates.watch()

local function commandLine(info: PaneInfo): string?
    return programstates.pane(programWatch, info).line
end

-- The window's agents with their states: Tern's own, and the Claude Code, pi and Codex agents it leaves out. Everything that
-- reads an agent's state reads it from this list.
local function agentsOf(cx: WindowCx): { AgentBlock }
    local panes: { programstates.Pane } = {}
    for _, info in cx.session:panes() do
        table.insert(panes, programstates.pane(programWatch, info))
    end
    return programstates.agents(programWatch, cx.agents:list(), panes) :: any
end

local function waitingMessage(cx: WindowCx, agent: AgentBlock, last: string): string
    local ok, transcript = pcall(function() return cx.agents:transcript(agent.pane, {last = 2}) end)
    return waitingtext.of(if ok then transcript else {}, last)
end

-- The `agents` section of this machine's own host, set once the mounts controller exists (below).
local ownAgents: () -> { [string]: string }?

-- The command line that names an agent's prompt file (promptfile.command), as the block is known now: the matchers that act at
-- once read it from here. The sidebar's rows resolve it as they are built (waitingmodel.luau), and the relay pass's tab
-- placement reads Tern's own command line alone (promptfile.relayAgent).
local function commandOf(agent: AgentBlock): string?
    return promptfile.command(agent.command, agent.pane, ownAgents())
end

-- Every agent block in the session as JSON for the Pane, which matches it against its own agents. The pane id goes as
-- decimal text; %.0f prints a whole number without an exponent. Tern's API gives the id only as a Luau number (a double),
-- so the text is exact only for ids up to 2^53: a larger id is already rounded here and matches no agent of the Pane.
-- A window on another machine numbers panes differently from the session host, so the id may match nothing there; the command
-- (it names the agent's prompt file) lets the Pane find its agent anyway. A missing last message or command is the empty string.
-- The last message of an agent waiting for you is what it waits on (waitingtext.luau), read from its transcript: Tern's last
-- message can be a cut-off thinking block. The transcript is read only for a waiting agent, and only its end.
-- `hidden` says whether the agent's tab is in the hidden session, so the Pane learns when an agent is opened or put away
-- without it; it is left out when the window cannot place the agent's tab.
local function agentStates(cx: WindowCx, tabs: { TabInfo }): string
    local list = tern.json.array({})
    local hidden = hiddenTabs(cx, tabs)
    for _, agent in agentsOf(cx) do
        local last = if type(agent.last_message) == "string" then agent.last_message else ""
        if agent.state == "waiting_input" then last = waitingMessage(cx, agent, last) end
        local tab = cx.session:tab_of(agent.pane)
        table.insert(list, {
            pane = string.format("%.0f", agent.pane),
            state = agent.state,
            last_message = last,
            command = commandOf(agent) or "",
            hidden = if tab then hidden[tab] == true else nil,
        })
    end
    return tern.json.encode(list)
end

-- Every delivery to a kata Pane goes through here: queued with `owe`, then sent over TSP (so an issue reference never passes
-- through a shell) once kata runs in the Pane. One failing action toasts and the rest still go.
local function sendOwed(cx: WindowCx, pane: number)
    local st = paneStates[pane]
    if not st or #st.owed == 0 or not live(cx, cx.session:pane(pane)) then return end
    while #st.owed > 0 do
        local item = st.owed[1]
        local ok, err = pcall(function()
            cx.session:event(pane, {ev = "action", id = "main.columns.list.issues", act = item.act, value = item.value})
        end)
        -- After the send: one Tern stopped in it is sent again rather than lost, so the Pane may get it twice.
        table.remove(st.owed, 1)
        if not ok then cx:toast("error", "Cannot send the action to tern-kata", tostring(err)) end
    end
end

-- Places new agent tabs; defined with the tab placement below, and run on every relay pass.
local placeAgents: (WindowCx, { TabInfo }, { PaneInfo }) -> ()

local function relayAll(cx: WindowCx, onlyNew: boolean)
    local tabs = cx.session:tabs()
    local panes = cx.session:panes()
    placeAgents(cx, tabs, panes)
    local json: string? = nil
    for _, info in panes do
        if isKata(info) then
            local st = paneState(info.pane)
            if not (onlyNew and st.relayed) and live(cx, info) then
                local current = json or agentStates(cx, tabs)
                json = current
                st.relayed = true
                owe(info.pane, "agent-states", current)
                sendOwed(cx, info.pane)
            end
        end
    end
end

local function showSessionOf(cx: WindowCx, tab: number?)
    for _, info in cx.session:tabs() do
        if info.id == tab then cx.sessions:switch(info.session) end
    end
end

local function deliver(cx: WindowCx, pane: number)
    sendOwed(cx, pane)
    local st = paneStates[pane]
    if not (st and st.relayed) then relayAll(cx, true) end
end

-- Startup-failure rule, the plugin's half of the contract with cmd/tern-kata: a kata Pane failing before it drew its screen
-- (no look saw its own surface live) with status 2 (a Go panic, or a command line tern-kata refused) or 3 (the binary's own
-- error) means tern-kata ran and failed. Status 1 can be either: it is PowerShell's not-found code, and on Windows Tern reports every failing launch as 1, so tern-kata's 3 never arrives.
-- Any other failing status is the shell's own not-found code (127, 9009), so it is not installed or not on PATH.
local function exitedRightAway(cx: WindowCx, pane: number, status: number)
    if status == 0 then return end
    if status == 2 or status == 3 then
        cx:toast("error", "Cannot start tern-kata", "It may be older than this plugin. Run Update tern-kata, or run tern-kata in a shell to see why.")
    elseif status == 1 then
        cx:toast("error", "Cannot start tern-kata", "It may be older than this plugin or not installed. Run Update tern-kata or Install tern-kata, or run tern-kata in a shell to see why.")
    else
        cx:toast("error", "Cannot start tern-kata", "It is not installed or not on PATH. Run Install tern-kata, or the install script in the README.")
    end
end

-- A launched kata Pane is watched until it closes, every 100 ms for the first 2 s and then once a second (a watch Tern stopped three
-- looks in a row of ends, until a click is sent to the Pane or it says tern-kata again). Tern closes the
-- Pane on a clean exit (a quick quit is fine) but keeps it, marked exited, on a failing one, so it is closed here: a failing exit
-- before the Pane drew its screen (no look saw its surface) and before it titled itself "kata tui" (tern-kata handing over to the
-- fallback, heard by the title event) means the binary is missing or failed at startup, and says so; one after either closes
-- silently (panewatch.luau `exitVerdict`; a failing exit seen before either gets one more look first, as the title event may come
-- after it). A look that finds the Pane's surface live counts as the Pane having drawn (`panewatch.launchedLook`).
-- Any other Pane the plugin waits on (a kata started from a shell, found by its title) is polled every 200 ms until its surface is
-- live, it has been relayed to, or 15 s are up. The 15 s is real time (panewatch.luau): a timer fires no sooner than
-- asked, and Tern may fire it much later, so the looks are not counted.

local function dropOwed(cx: WindowCx, st: PaneState)
    if #st.owed == 0 then return end
    st.owed = {}
    cx:toast("error", "Cannot send the click", "tern-kata is not running in that Pane.")
end

local function pump(pane: number)
    local st = paneState(pane)
    panewatch.waitFrom(st.looks, st.watch, tern.now())
    panewatch.keepLooking(st.looks, function(run)
        tern.timer(panewatch.delay(st.launched, st.watch, tern.now()), run)
    end, function(cx: WindowCx?)
        if not cx then return end
        if paneStates[pane] ~= st then
            st.looks.on = false
            return
        end
        local info = cx.session:pane(pane)
        if not info then
            dropOwed(cx, st)
            st.looks.on = false
            return
        end
        if st.launched then
            local act = panewatch.launchedLook(st.watch, info, function() return surfaceUp(cx, info) end)
            if act == "wait" then return end
            if act == "toast" or act == "close" then
                -- The Pane goes with what is owed to it: should the close be stopped, the next look says nothing of either.
                st.owed = {}
                if act == "toast" and info.exited ~= nil then
                    exitedRightAway(cx, pane, info.exited)
                    panewatch.saidFailure(st.watch)
                end
                cx.layout:close(pane)
                return
            end
            deliver(cx, pane)
        else
            local ready = marked[pane] and live(cx, info)
            if ready then deliver(cx, pane) end
            if ready or not marked[pane] or st.relayed or panewatch.waitedLongEnough(st.watch, tern.now()) then
                if not ready then dropOwed(cx, st) end
                st.looks.on = false
            end
        end
    end, function(cx: WindowCx?)
        if not cx or paneStates[pane] ~= st then return end
        local clicked = false
        for _, item in st.owed do clicked = clicked or item.act ~= "agent-states" end
        st.owed = {}
        if not clicked then return end
        cx:toast("error", "Cannot send the click", "Tern stopped the plugin for taking too long. Try again.")
    end)
end

-- A new Pane running `command`: a split of the focused Pane, so it starts on the session host, or a tab when none is focused
-- or `inTab` asks for one. Tern starts a new tab on the focused Pane's host, in its directory. `agent = false` (Tern 1.0.8, ignored
-- before) keeps it out of Tern's Agents list: a kata Pane is a program the person uses, not an agent.
local function launch(cx: WindowCx, command: string, inTab: boolean?): number?
    local target = cx.session:focused()
    if target and not inTab then return cx.layout:split(target, "right", {command = command, agent = false}) end
    return cx.layout:new_tab({command = command, agent = false})
end

-- Where Open tern-kata (palette, F9) puts a new kata Pane: a split beside the focused Pane unless the palette toggle chose
-- a tab. Links and the other commands open in the current tab either way, where they look for its kata Pane.
local KV_OPEN_IN_TAB = "open.in_tab"
local function openInTab(): boolean
    local ok, inTab = pcall(tern.kv.get, KV_OPEN_IN_TAB)
    return ok and inTab == true
end

local function openKata(cx: WindowCx, act: string?, value: string, inTab: boolean?)
    if act ~= nil then
        local existing = existingPane(cx)
        if existing then
            -- Owed and watched before the calls Tern may stop. The watch drops what an unmarked Pane is owed, so mark it.
            owe(existing.pane, act, value)
            marked[existing.pane] = true
            pump(existing.pane)
            restyleMarks()
            cx.layout:focus(existing.pane)
            sendOwed(cx, existing.pane)
            return
        end
    end
    local pane = launch(cx, panecommands.KATA, inTab)
    if not pane then return end
    paneState(pane).launched = true
    if act ~= nil then owe(pane, act, value) end
    pump(pane)
end

-- `W` starts an agent in a new tab. Tern opens a new tab right of the current tab. The agent's
-- prompt file is named `prompt-<starter>-<random>.md` (internal/data), `<starter>` being the block of the starting kata Pane, and
-- that name is in the command line of the new tab's Pane: the running line, else on Windows the one the host pushed, else the agent
-- block's `command`. The tab is moved right of the starting Pane's tab (placement.positionBeside: left of that tab it takes the tab's own position,
-- since it leaves a gap as it goes); no other tab is reordered.
-- Two ways find a new agent tab. `tab_created` fires for tabs opened on this window's own machine. A window on another machine
-- gets no `tab_created` for a tab the CLI opens on the session host, and numbers panes differently from the host, so
-- `<starter>` is no pane id there. Such a window places on `agent_state` and on every relay pass instead: an agent pane whose
-- command carries the marker is tried once, whatever the result (remembered in `placed` until its pane closes), and then never
-- touched again. The starter id is exact only on the session host's machine, so the move is a guess there. Unplaced agent tabs
-- are found anywhere in their session, since Tern may open them last or beside the current tab. In its session the tab moves
-- unless its run of tabs (candidates: agents tried in this pass, and agent tabs not handled yet: a pane not in `placed` whose
-- running line carries the marker, even if Tern lists no agent for it yet) directly follows a tab holding a kata Pane: such
-- a run is already beside one, possibly placed exactly by the host window, and stays where it is. So with no window on the
-- session host, `W` in a kata Pane while another kata Pane's tab is right before the agent tab does not move it. The host
-- window's exact placement is the `tab_created` one.
-- An agent Tern lists with no command line is placed by `tab_created` alone, when the host's push names its block within the
-- tries: a relay pass comes at any later time, when the user may have moved the tab, so it never moves one.
-- The starter is the kata Pane whose id is `<starter>`, else the focused Pane if it is a kata Pane (the Pane the user just pressed
-- `W` in), else the window's only kata Pane; with none of these nothing moves.
local PLACE_TRIES = 10
local placed: { [number]: boolean } = {}

-- An agent block's unset command is tern.json.null, not nil, so both readers accept any value and check for a string.
local markerOf = promptfile.starter

local function starterOf(cx: WindowCx, tab: number): number?
    for _, info in cx.session:panes() do
        if info.tab == tab then
            local block = markerOf(info.running and info.running.line)
            -- With cmd.exe there is no running line, and the host's push names the pane's agent before Tern lists it as one. Only
            -- there: elsewhere an old entry whose pane id is used again could move a tab that holds no agent.
            if block == nil and tern.runtime.os == "windows" then block = markerOf(promptfile.command(nil, info.pane, ownAgents())) end
            if block then return block end
        end
    end
    for _, agent in cx.agents:list() do
        local info = cx.session:pane(agent.pane)
        if info and info.tab == tab then
            local block = markerOf(commandOf(agent))
            if block then return block end
        end
    end
    return nil
end

local function tabRecs(tabs: { TabInfo }): { placement.TabRec }
    local recs: { placement.TabRec } = {}
    for i, info in tabs do recs[i] = {id = info.id, session = info.session, position = info.position} end
    return recs
end

local function paneRecs(panes: { PaneInfo }): { placement.PaneRec }
    local recs: { placement.PaneRec } = {}
    for i, info in panes do
        recs[i] = {pane = info.pane, tab = info.tab, kata = isKata(info), marker = markerOf(info.running and info.running.line)}
    end
    return recs
end

local function placeTab(cx: WindowCx, tab: number, homeTab: number?)
    if not homeTab then return end
    local starterTab: TabInfo? = nil
    local newTab: TabInfo? = nil
    for _, info in cx.session:tabs() do
        if info.id == homeTab then starterTab = info end
        if info.id == tab then newTab = info end
    end
    if not starterTab or not newTab then return end
    local position = placement.positionBeside(starterTab, newTab)
    if position then cx.layout:order_tab(tab, position) end
end

local function placeAgentTab(cx: WindowCx, tab: number, tries: number)
    local starter = starterOf(cx, tab)
    if not starter then
        if tries > 1 then
            tern.timer(200, function(cx2)
                if cx2 then placeAgentTab(cx2, tab, tries - 1) end
            end)
        end
        return
    end
    -- A background agent's tab is in the hidden session and stays where it is.
    if not hiddenTabs(cx, cx.session:tabs())[tab] then
        -- Here the starter's own id is exact, since the tab is on this window's machine; a starter that is gone leaves the tab
        -- where Tern opened it.
        local home = cx.session:pane(starter)
        placeTab(cx, tab, home and home.tab)
    end
    for _, info in cx.session:panes() do
        if info.tab == tab then placed[info.pane] = true end
    end
end

-- Agent panes not placed yet whose command carries the marker, each tried once; where their tabs go is `placement.plan`, from
-- one snapshot of the window's tabs and panes taken by the relay pass. A background agent's tab is in the hidden session, which
-- is not ordered by the Pane that started it, so such an agent is never placed. The host window's exact placement is
-- `placeAgentTab`.
placeAgents = function(cx: WindowCx, tabs: { TabInfo }, panes: { PaneInfo })
    local agents: { placement.AgentRec } = {}
    for _, agent in cx.agents:list() do
        table.insert(agents, promptfile.relayAgent(agent.pane, agent.command))
    end
    local plan = placement.plan({
        tabs = tabRecs(tabs),
        panes = paneRecs(panes),
        agents = agents,
        hidden = hiddenTabs(cx, tabs),
        placed = placed,
        focused = cx.session:focused(),
    })
    for _, pane in plan.tried do placed[pane] = true end
    for _, move in plan.moves do cx.layout:order_tab(move.tab, move.position) end
end

-- Tern's notification for an agent that waits for the user focuses the agent where it lives, and a background agent lives in
-- the hidden session, which is meant to stay out of sight: the user would land in a session of nothing but agents. So focus
-- in that session opens the agent beside a kata Pane, as a click on its Agent badge does, and shows that Pane's session. The
-- kata Pane is the one the agent's prompt file names (this window's own Pane, when the id is exact), else the one this window
-- focused last, else its only one; with none the agent stays. The move leaves the hidden session, so the focus it raises
-- finds nothing to open. The relay that follows tells the Pane at once, so it records the agent as open.
local lastKata: number? = nil

local isPromptCommand = promptfile.has

local function openFocusedAgent(cx: WindowCx, pane: number, tab: number)
    if not hiddenTabs(cx, cx.session:tabs())[tab] then return end
    local command: string? = nil
    for _, agent in agentsOf(cx) do
        if agent.pane == pane then command = commandOf(agent) end
    end
    if not isPromptCommand(command) then return end
    local kata = placement.kataPaneFor(paneRecs(cx.session:panes()), markerOf(command), lastKata)
    if not kata or not kata.tab then return end
    if not cx.layout:move(pane, kata.pane, "right") then return end
    showSessionOf(cx, kata.tab)
    cx.layout:focus(pane)
    relayAll(cx, false)
end

tern.on("focus", function(ev: FocusEvent, cx: WindowCx)
    if isKata(cx.session:pane(ev.pane)) then
        lastKata = ev.pane
        return
    end
    openFocusedAgent(cx, ev.pane, ev.tab)
end)

-- The kata agents that wait for you, for the Go to the agent waiting for you command. `waitOrder` numbers each agent's move into
-- waiting (a later move, a larger number); it is empty after a plugin reload, which leaves the agents already waiting last, in
-- Tern's order. Tern's own Agents widget shows the waiting agents in the widget bar.
local waitOrder: { [number]: number } = {}
local waitStamp = 0
local GO_WAITING_ID = "go-to-waiting-agent"

-- When this window saw each agent begin to wait (os.time), and the agents as the Kata sidebar's Waiting on you section reads them
-- (`watchWaiting` takes them again on each event). An agent already waiting at load has no time.
local waitSince: { [number]: number } = {}
local waitInputs: { waitingmodel.Input } = {}

local function waitingPanes(cx: WindowCx): { number }
    local agents: { waitingagents.Agent } = {}
    for _, agent in agentsOf(cx) do
        table.insert(agents, {pane = agent.pane, command = commandOf(agent), state = agent.state :: string})
    end
    return waitingagents.waiting(agents, waitOrder, isPromptCommand)
end

-- The window mounts: the plugin's own UI in Tern's window slots (mounts.luau). Each mount is a Def in a module of its own, defined here;
-- the host half's state push (snapshot.luau) is what they are drawn from. A command that toggles a mount is `toggleCommand`.
-- Goes to the agent in `pane`, as Go to waiting agent does: a parked agent is dealt into the current tab first, the agent is opened beside
-- its kata Pane when it is in the hidden session, its session is shown and it is focused. Tern's `cx.layout:focus` does not say that it
-- raises the `focus` event, so the agent is opened here by the handler's own path (a no-op for an agent outside the hidden session)
-- before it is focused.
local function goToAgent(cx: WindowCx, pane: number)
    local info = cx.session:pane(pane)
    if not info then
        cx:toast("warning", "That agent is gone.")
        return
    end
    if info.parked or not info.tab then
        local ok, err = cx.layout:unpark(pane)
        if not ok then
            cx:toast("error", "Cannot bring back the waiting agent", err)
            return
        end
        info = cx.session:pane(pane)
    end
    local shown = if info then info.tab else nil
    if not shown then return end
    openFocusedAgent(cx, pane, shown)
    local now = cx.session:pane(pane)
    local tab = if now then now.tab else nil
    showSessionOf(cx, tab)
    cx.layout:focus(pane)
end

-- The window's host list; nil when it cannot be read.
local function listHosts(cx: WindowCx): { ManagedHost }?
    local ok, hosts = pcall(function(): { ManagedHost } return cx.hosts:list() end)
    if not ok then return nil end
    return hosts
end

-- The host of the list `pane` belongs to; nil when none lists it (or no pane).
local function hostOf(hosts: { ManagedHost }, pane: number?): ManagedHost?
    if pane == nil then return nil end
    for _, host in hosts do
        if table.find(host.panes, pane) ~= nil then return host end
    end
    return nil
end

-- The environment of the push read (pushread.luau); the window machine's pieces it needs are defined below.
local pushEnv: pushread.Env
local controller = mounts.new({
    mount = function(id: string, spec: any) tern.ui.mount(id, spec) end,
    update = function(id: string, model: any) tern.ui.update(id, model) end,
    unmount = function(id: string): boolean return tern.ui.unmount(id) end,
    kv = tern.kv,
    now = os.time,
    timer = function(ms: number, fn: () -> ()): { cancel: (any) -> () }
        local handle = tern.timer(ms, function() fn() end)
        return { cancel = function() handle:cancel() end }
    end,
    log = function(text: string) tern.log.warn(text) end,
    later = function(run: (cx: any) -> ()) tern.timer(1, run) end,
    redraw = function() tern.chrome.refresh() end,
    read_push = function(c: mounts.Controller, pane: number, url: string, cx: any, mayDecode: boolean): string
        return pushread.read(c, pushEnv, pane, url, cx, mayDecode)
    end,
})
ownAgents = function(): { [string]: string }?
    return controller:own().agents
end
local workerMount = workermount.def(function(cx: WindowCx, act: string, value: string) openKata(cx, act, value) end)
controller:define(workerMount)
-- The sidebar's ＋ opens the quick-create modal, defined below with the commands; what its waiting agents ask is read by watchWaiting,
-- below, once the panel is mounted in this window.
local openCreate: (cx: WindowCx, body: string?) -> ()
local watchWaiting: (cx: WindowCx, closed: number?) -> ()
local sidebar = sidebarmount.def(openKata, function(cx: WindowCx) openCreate(cx) end, goToAgent, function(): waitingmodel.Watch
    return { agents = waitInputs, order = waitOrder, since = waitSince, own = ownAgents() }
end, function(cx: WindowCx)
    watchWaiting(cx)
    controller:refresh()
end)
controller:define(sidebar)

-- Whether `pane` is on the window machine's own host (the host of its own Tern, as against one a remote tab attaches), and the id
-- Tern gives the machine it is on; both nil when the window cannot tell.
local function ownPane(cx: WindowCx, pane: number?): (boolean?, number?)
    local hosts = listHosts(cx)
    local host = if hosts ~= nil then hostOf(hosts, pane) else nil
    if host == nil then return nil, nil end
    return host.kind == "local", host.id
end

local function hostIds(hosts: { ManagedHost }): mounts.HostIds
    local out: mounts.HostIds = {}
    for _, host in hosts do out[host.id] = true end
    return out
end

-- A focused pane of another host asks its host for the state (statepull.luau); the answer is queued as a push of a pane of that
-- host, so it is read by the same rules.
local statePull = statepull.new({
    now = tern.now,
    hosts = listHosts :: any,
    send = function(cx: any, id: number, done: (cx: any, answer: any) -> ())
        local sent = pcall(function()
            cx.hosts:send(id, { op = "state" }, { timeout_ms = statepull.TIMEOUT_MS }):next(function(answer: any, _err: any, cx2: any)
                done(cx2, answer)
            end)
        end)
        if not sent then done(nil, nil) end
    end,
    accept = function(pane: number, url: string)
        if snapshot.claims(url) then controller:push(pane, url) end
    end,
    focused = function(cx: any): number? return cx.session:focused() end,
    later = function(ms: number, run: (cx: any) -> ()) tern.timer(ms, function(cx) run(cx) end) end,
})

-- The mounts draw the state of the focused pane's host, so the pane is handed over with its folder.
local function syncFocus(cx: WindowCx, pane: number?, folder: string?)
    local target = pane or cx.session:focused()
    if folder == nil then
        local info = if target ~= nil then cx.session:pane(target) else nil
        folder = if info ~= nil then info.cwd else nil
    end
    local hosts = listHosts(cx)
    local own: boolean? = nil
    local machine: number? = nil
    if hosts ~= nil then
        controller:reconcile(hostIds(hosts))
        local host = hostOf(hosts, target)
        if host ~= nil then own, machine = host.kind == "local", host.id end
    end
    controller:focus(if folder ~= "" then folder else nil, target, own, machine)
    statePull:focus(cx, target, hosts :: any)
end

-- The Issue actions menu (menumount.luau, rows in issuemenu.luau): a choice is a Pane act, sent as a link opens an Issue, or a copy made here.
local issueMenu = menumount.new(controller, function(cx: WindowCx, choice: any)
    if choice.copy ~= nil then
        cx:copy(choice.copy)
        cx:toast("info", "Copied " .. choice.copy)
    else
        openKata(cx, choice.act, choice.value)
    end
end)
controller:define(issueMenu.def)

-- Opens the Issue actions menu for Issue `shortID` of Project `project`. The link route calls it for an Alt-click of a kata link.
local function openIssueMenu(project: string, shortID: string)
    issueMenu.open(project, shortID)
end

-- Issue actions…: the picker lists the ready Issues of the focused folder's Project; a row opens the menu of its Issue. The picker takes
-- choices only, so the last row asks for a typed reference (a bare id of that Project, `project#id` or a kata link), read by the
-- link route's rule (issueref.luau); a reference the rule refuses toasts and opens no menu.
local function openTyped(cx: WindowCx, bound: string?, kind: string?)
    cx:prompt({
        placeholder = "Issue id, project#id or a kata link",
        action = "open",
    }):next(function(text, _err, cx2)
        if not text or not cx2 then return end
        local project, shortID, why = issueref.typed(text, bound, kind)
        if not project or not shortID then
            cx2:toast("error", why or "Not an Issue reference")
            return
        end
        openIssueMenu(project, shortID)
    end)
end

tern.command({
    id = "issue-actions",
    title = "Issue actions…",
    description = "Pick a ready Issue of the focused folder's Project, or type a reference, and open its actions menu.",
    icon = "kata",
    run = function(cx)
        syncFocus(cx)
        local state, view = controller:read()
        local focus = focusproject.of(state, view.folder)
        local bound = if focus.kind == "project" then focus.project else nil
        cx:pick({
            items = issueref.items(focus),
            placeholder = if bound ~= nil then "Issue of " .. bound .. ", or type a reference" else "Type an Issue reference (project#id or a kata link)",
            action = "open",
        }):next(function(choice, _err, cx2)
            if not choice or not cx2 then return end
            if choice.typed then
                openTyped(cx2, bound, focus.kind)
            else
                openIssueMenu(choice.project, choice.id)
            end
        end)
    end,
})

-- The quick-create modal (createmount.luau, rules in quickcreate.luau): Create sends the kata Pane a `create-issue` act, as a link sends
-- `select-issue`, which starts the Pane when none runs and moves focus to it; the Pane's toast says how it went. The idempotency key
-- is made when the modal opens, from the clock and a counter, so another window or a later opening never repeats it.
local keysMade = 0
local function mintKey(): string
    keysMade += 1
    return string.format("tk-%x-%x-%x-%x", os.time(), math.floor(os.clock() * 1000000), keysMade, math.random(0, 0xffffff))
end
local quickCreate = createmount.new(controller, mintKey,
    function(cx: WindowCx, request: any)
        local sent: { [string]: any } = {
            project = request.project, title = request.title, priority = request.priority,
            labels = tern.json.array(request.labels), body = request.body, claim = request.claim, key = request.key,
        }
        openKata(cx, "create-issue", tern.json.encode(sent))
    end,
    function(cx: WindowCx) openKata(cx, nil, "") end)
controller:define(quickCreate.def)

-- `refuse` is asked when a toggle is turned on and answers a message when the mount cannot show, which then stays off.
local function toggleCommand(def: mounts.Def, title: string, on: string, off: string, refuse: ((cx: WindowCx) -> string?)?)
    tern.command({
        id = "toggle-" .. def.id,
        title = title,
        description = on,
        icon = "kata",
        run = function(cx)
            if refuse ~= nil and not controller:enabled(def.id) then
                local why = refuse(cx)
                if why ~= nil then
                    cx:toast("warning", why)
                    return
                end
            end
            local now_on = controller:toggle(def.id)
            cx:toast("info", if now_on then on else off)
        end,
    })
end
toggleCommand(workerMount, "Toggle worker widget", "The worker widget shows in the widget bar while a worker runs on the session host.", "The worker widget is off.")

toggleCommand(sidebar, "Toggle Kata sidebar", "The Kata sidebar lists the ready Issues of the focused folder's Project.", "The Kata sidebar is off.",
    function(cx: WindowCx): string?
        return sidebarmodel.refusal(cx.settings:get("tabs"), cx.settings:get("tabs_autohide"))
    end)

-- The folder of the focused pane is what the Kata sidebar follows. A `cwd` event of the focused pane carries the new folder itself.
tern.on("focus", function(ev: FocusEvent, cx: WindowCx) syncFocus(cx, ev.pane) end)
tern.on("cwd", function(ev: CwdEvent, cx: WindowCx)
    if ev.pane == cx.session:focused() then syncFocus(cx, ev.pane, ev.path) end
end)

-- A form already open keeps its text, which is said when there was new text for it.
local function showCreate(cx: WindowCx, focus: focusproject.Focus, body: string?)
    if quickCreate.open(focus, body) then cx:toast("info", "The open form kept its text.") end
end

-- The modal files the Issue in the Project bound to the focused pane's folder, as the sidebar shows it.
openCreate = function(cx: WindowCx, body: string?)
    syncFocus(cx)
    local state, view = controller:read()
    showCreate(cx, focusproject.of(state, view.folder), body)
end
tern.command({
    id = "new-kata-issue",
    title = "New kata Issue…",
    description = "Create an Issue in the focused folder's Project.",
    icon = "kata",
    keys = {"ctrl+shift+f8"},
    run = function(cx)
        openCreate(cx, quickcreate.focusedBody(cx.session:focused(), function(pane: number): quickcreate.Selection?
            return cx.session:selection(pane) :: any
        end))
    end,
})

-- "New kata Issue…" on picked diff lines, for the Project of their repository. The state read is that of the git block's host; the
-- mounts go back to the focused pane's after. Guarded: a Tern older than the minimum has no `tern.git.line_item`, and unguarded this
-- file would end here.
if tern.git ~= nil and tern.git.line_item ~= nil then
    tern.git.line_item({
        id = "new-kata-issue",
        title = "New kata Issue…",
        -- Tern's own icon: a menu item cannot name the package's.
        icon = "plus",
        run = function(info, cx)
            local focused = cx.session:focused()
            local pane: number? = info.pane or focused
            syncFocus(cx, pane)
            local state = controller:read()
            if pane ~= focused then syncFocus(cx) end
            showCreate(cx, focusproject.ofRepo(state, info.root), quickcreate.linesBody(info))
        end,
    })
end

-- A tab's own menu opens the Issue of the agent in the tab's focused pane, in the current tab as a link does. Guarded: Tern has
-- `tab_item` since 1.1.0. An agent on another host is not offered: this window knows panes of its own machine by their block only.
if tern.chrome.tab_item ~= nil then
    local function agentIssue(info: TabMenuInfo): string?
        return promptfile.issueRef(info.tab.pane, ownAgents())
    end
    tern.chrome.tab_item({
        id = "open-agent-issue",
        title = function(info) return "Open " .. (agentIssue(info) or "") end,
        icon = "list",
        available = function(info) return promptfile.openable(agentIssue(info)) ~= nil end,
        -- In a call of its own: the closing menu gives the focus back to the pane that had it, which would take it from the kata Pane.
        run = function(info)
            local project, shortID = promptfile.openable(agentIssue(info))
            if project == nil or shortID == nil then return end
            tern.timer(1, function(cx: WindowCx?)
                if cx then openKata(cx, "select-issue", project .. "/" .. shortID) end
            end)
        end,
    })
end

-- The agents as the sidebar's Waiting on you section reads them, taken from the window's own list: what a waiting agent asks is read
-- from its transcript (waitingMessage), which only a waiting agent has.
function watchWaiting(cx: WindowCx, closed: number?)
    -- Only the Kata sidebar draws what an agent asks, and reading it opens a transcript: nothing is read while the sidebar is off. A
    -- sidebar mounted in this window (its toggle here or in another window, a window start or a reload) reads once then.
    if not controller:wanted(sidebar.id) then
        waitInputs = {}
        return
    end
    local inputs: { waitingmodel.Input } = {}
    for _, agent in agentsOf(cx) do
        if agent.pane == closed then continue end
        local state = agent.state :: string
        local message = ""
        -- An agent with no command line may be named by a push still to come, after its last event, so what it asks is read now.
        local command: string? = if type(agent.command) == "string" then agent.command else nil
        if state == "waiting_input" and promptfile.mayWait(agent.pane, command) then
            message = waitingMessage(cx, agent, if type(agent.last_message) == "string" then agent.last_message else "")
        end
        table.insert(inputs, { pane = agent.pane, command = command, state = state, message = message })
    end
    waitInputs = inputs
end

local function startMounts(cx: WindowCx)
    syncFocus(cx)
    controller:start()
end

-- Window start, and the load of a plugin reloaded: a reload drops every mount and runs this file again, not window_start.
tern.on("window_start", startMounts)
tern.timer(1, function(cx)
    if cx then startMounts(cx) end
end)
tern.on("pane_closed", function(ev, cx)
    waitSince[ev.pane] = nil
    controller:forget(ev.pane)
    statePull:drop(ev.pane)
    -- The closed pane may have been the one that named the focused pane's host, and no focus event need follow.
    syncFocus(cx)
    watchWaiting(cx, ev.pane)
    controller:refresh()
end)

tern.command({
    id = "show-held-runs",
    title = "Show held runs",
    description = "List the worker's runs that wait for you to resume or abandon them.",
    icon = "kata",
    run = function(cx)
        openKata(cx, "show-held-runs", "")
    end,
})

tern.command({
    id = GO_WAITING_ID,
    title = "Go to waiting agent",
    description = "Focus the agent that waits for you; a parked one is brought back first.",
    icon = "kata",
    keys = {"shift+f9"},
    run = function(cx)
        local pane = waitingPanes(cx)[1]
        if not pane then
            cx:toast("info", "No agent is waiting for you.")
            return
        end
        goToAgent(cx, pane)
    end,
})

tern.on("tab_created", function(ev, cx)
    placeAgentTab(cx, ev.tab, PLACE_TRIES)
end)

tern.on("pane_closed", function(ev, cx)
    paneStates[ev.pane] = nil
    if updatePanes[ev.pane] then
        changeUpdatePanes(ev.pane, false)
    end
    waitOrder[ev.pane] = nil
    placed[ev.pane] = nil
    if lastKata == ev.pane then lastKata = nil end
    if marked[ev.pane] then
        marked[ev.pane] = nil
        restyleMarks()
    end
    -- An agent that quits cleanly closes its block without an agent_state event; the relay that follows leaves the block out, and
    -- the kata Panes drop its entry when Tern no longer lists it.
    tern.timer(200, function(cx2)
        if cx2 then relayAll(cx2, false) end
    end)
end)

local function markAll(cx: WindowCx)
    for _, info in cx.session:panes() do
        if isKata(info) then marked[info.pane] = true end
    end
    restyleMarks()
    -- Agents already there were placed (or put somewhere on purpose) before this run: only later ones are moved.
    for _, agent in cx.agents:list() do placed[agent.pane] = true end
    relayAll(cx, false)
end

-- The kata Panes already open: at window start, and after a plugin reload, which runs this file again but not window_start.
tern.on("window_start", markAll)
tern.timer(1, function(cx)
    if cx then markAll(cx) end
end)

-- tern-kata sets its title as it starts, so a title event finds a kata Pane started from any shell; other titles, such as an
-- agent's spinner, cost no lookup. The title is also set before the surface opens and again on every run in the same pane, so a
-- new one clears the sent mark, and a Pane without a surface is retried until it has one (15 s at most).

local function followTitle(cx: WindowCx, ev: any)
    markIf(cx, ev.pane)
    if not marked[ev.pane] then return end
    local st = paneState(ev.pane)
    if ev.title == "tern-kata" then st.relayed = false end
    if st.relayed then return end
    -- Watched first: delivering reads transcripts, and Tern may stop the call there. The look ends once it is delivered.
    pump(ev.pane)
    deliver(cx, ev.pane)
end

tern.on("title", function(ev, cx)
    -- Before the calls Tern may stop. A Pane with no state yet has no watch the hand-over to the fallback could belong to.
    local watched = paneStates[ev.pane]
    if watched then panewatch.sawTitle(watched.watch, ev.title) end
    if ev.title == "tern-kata" or marked[ev.pane] then followTitle(cx, ev) end
end)

local function agentChanged(cx: WindowCx, pane: number, new: string?)
    if new == "waiting_input" then
        -- A new subscription says again that an agent waits: it has waited since the first word of it.
        if waitOrder[pane] == nil then
            waitStamp += 1
            waitOrder[pane] = waitStamp
            waitSince[pane] = os.time()
        end
    else
        waitOrder[pane] = nil
        waitSince[pane] = nil
    end
    watchWaiting(cx)
    controller:refresh()
    relayAll(cx, false)
end

tern.on("agent_state", function(ev, cx)
    agentChanged(cx, ev.pane, ev.new)
end)

-- One subscription to the daemon's states per window. It ends with a daemon that stops or restarts, and is made again: the new
-- one starts with every running pane's state, so the old ones are dropped. One that prints nothing, on a Tern without the events
-- or with no daemon, is made again ever later, at last once a minute (programstates.retryDelay).
local stateWatcher: Child? = nil
local statesEnded = false
local stateFailures = 0
-- Changes heard before the window knew the pane or its command line, or with no cx: what each pane last said.
local unsent: { [number]: { new: string? } } = {}

local function commandOfPane(cx: WindowCx, info: PaneInfo): string?
    local line = commandLine(info)
    if line ~= nil then return line end
    for _, agent in cx.agents:list() do
        if agent.pane == info.pane then return commandOf(agent) end
    end
    return nil
end

local function sendStates(cx: WindowCx)
    for pane, change in unsent do
        local info = cx.session:pane(pane)
        local line = if info ~= nil then commandOfPane(cx, info) else nil
        if line == nil then continue end
        unsent[pane] = nil
        if programstates.covers(line) then agentChanged(cx, pane, change.new) end
    end
end

local function sendStatesSoon()
    tern.timer(500, function(cx)
        if not cx then return end
        sendStates(cx)
        relayAll(cx, false)
    end)
end

-- The daemon says nothing of an agent killed, or run again, in a shell that stays: its command's start and end do.
tern.on("command_started", function(ev: CommandStartedEvent)
    programstates.started(programWatch, ev.pane, ev.line)
    if programstates.covers(ev.line) then unsent[ev.pane] = nil end
    if next(unsent) ~= nil or programstates.covers(ev.line) then sendStatesSoon() end
end)
tern.on("command_finished", function(ev: CommandFinishedEvent)
    if programstates.finished(programWatch, ev.pane, ev.line, ev.status) then unsent[ev.pane] = {new = "ended"} end
    if next(unsent) ~= nil or programstates.covers(ev.line) then sendStatesSoon() end
end)

-- How many times the watcher was started; only the newest start's child is heard.
local stateRuns = 0
local function watchStates()
    if statesEnded or stateWatcher ~= nil or tern.process == nil then return end
    table.clear(programWatch.states)
    local heard, retrying = false, false
    stateRuns += 1
    local run = stateRuns
    local function ended()
        -- A child started by a spawn Tern stopped is not held here, and may end after the next one began.
        if run ~= stateRuns then return end
        stateWatcher = nil
        stateFailures = if heard then 0 else stateFailures + 1
        tern.timer(programstates.retryDelay(stateFailures), watchStates)
        retrying = true
    end
    local child: Child? = nil
    -- Armed before the spawn, in which Tern may stop this call: a silent child is ended, and with none and no retry out the
    -- watch starts again.
    tern.timer(programstates.SILENT_MS, function()
        if heard or run ~= stateRuns then return end
        if child ~= nil and stateWatcher == child then
            child:kill("kill")
        elseif not retrying then
            watchStates()
        end
    end)
    local ok, spawned = pcall(tern.process.spawn, programstates.ARGV, {
        stdout = function(line: string, cx: WindowCx?)
            if run ~= stateRuns then return end
            local decoded, event = pcall(tern.json.decode, line)
            if not decoded or not programstates.isEvent(event) then return end
            heard = true
            local pane, _, new = programstates.apply(programWatch, event)
            if pane == nil then return end
            if event.event == "pane_closed" then
                unsent[pane] = nil
                return
            end
            unsent[pane] = {new = new}
            if cx ~= nil then sendStates(cx) end
            -- An exit is read from the pane, which may learn of it after this line: the relay runs again shortly.
            if unsent[pane] ~= nil or new == "exited" then sendStatesSoon() end
        end,
        exit = ended,
    })
    if not ok then
        ended()
        return
    end
    child = spawned
    stateWatcher = child
end

tern.on("window_start", watchStates)
tern.timer(1, watchStates)
tern.on("unload", function()
    statesEnded = true
    if stateWatcher ~= nil then stateWatcher:kill() end
end)

-- The release check: window start, then every hour while the window stays open. The decisions are in releases.luau; this
-- reads the clock, the environment, the store and the network. A failed fetch is a check like any other and stays silent.
local KV_LAST_CHECK = "release_check.last"
local KV_TOASTED = "release_check.toasted"
-- How many checks toasted the release KV_TOASTED names. A key of its own keeps KV_TOASTED a bare version, which a plugin
-- from before the second toast reads as a string.
local KV_TOASTED_TIMES = "release_check.toasted_times"
local KV_OFF = "release_check.off"

local function envOff(): boolean
    local value = tern.getenv("TERN_KATA_NO_UPDATE_CHECK")
    return value ~= nil and value ~= ""
end

local function ownVersion(): string?
    local ok, toml = pcall(tern.fs.read, tern.plugin.dir .. "/plugin.toml")
    if not ok or type(toml) ~= "string" then return nil end
    return releases.pluginVersion(toml)
end

-- `tern plugin dir`, asked once per load. A failed or raising ask (iOS) leaves nil, which counts the copy as installed.
local pluginDirAsked = false
local pluginDir: string? = nil
local pluginDirWaiting: { () -> () } = {}

local function withPluginDir(fn: () -> ())
    if pluginDirAsked then fn(); return end
    table.insert(pluginDirWaiting, fn)
    if #pluginDirWaiting > 1 then return end
    local function answer(dir: string?)
        pluginDirAsked = true
        pluginDir = dir
        local waiting = pluginDirWaiting
        pluginDirWaiting = {}
        for _, waiter in waiting do waiter() end
    end
    local ok = pcall(function()
        tern.process.run({"tern", "plugin", "dir"}, {timeout_ms = 10000}, function(result)
            local dir = result.status == 0 and result.stdout:match("^%s*(.-)%s*$") or nil
            answer(dir ~= "" and dir or nil)
        end)
    end)
    if not ok then answer(nil) end
end

local function versionTextUrl(): string
    local base = releases.releaseBase(tern.getenv("TERN_KATA_BASE_URL"), nil)
    return (base:gsub("/+$", "")) .. "/version.txt"
end

local function currentCheck(): releases.Check
    return {
        envOff = envOff(),
        linked = releases.isLinked(tern.plugin.dir, pluginDir),
        toggleOff = tern.kv.get(KV_OFF) == true,
        now = os.time(),
        lastCheck = (function(): number?
            local last = tern.kv.get(KV_LAST_CHECK)
            return type(last) == "number" and last or nil
        end)(),
    }
end

local function releaseCheck()
    -- While the window stays open the check comes round again; it fetches only when an hour has passed since the last one.
    -- Armed first, so a check Tern stops midway does not end the round; a few seconds over the hour, as the clock read below
    -- can be a second past this one.
    local again = tern.timer((releases.CHECK_EVERY + 5) * 1000, releaseCheck)
    withPluginDir(function()
        local check = currentCheck()
        -- The variable and a linked plugin hold for the whole load; only the toggle can change meanwhile.
        local off = releases.offBecause(check)
        if off ~= nil and off ~= "toggle" then again:cancel() end
        if releases.shouldCheck(check) then
            -- Stored before the fetch: a failure counts as a check, and so does a second window starting meanwhile.
            tern.kv.set(KV_LAST_CHECK, check.now)
            tern.fetch(versionTextUrl(), {timeout_ms = 15000}, function(result, cx2)
                if not cx2 or result.error ~= nil or result.status ~= 200 then return end
                local own = ownVersion()
                if not own then return end
                local stored, times = tern.kv.get(KV_TOASTED), tern.kv.get(KV_TOASTED_TIMES)
                local text, version, count = releases.toast(result.body, own, if type(stored) == "string" then stored else nil,
                    if type(times) == "number" then times else nil)
                if text and version then
                    tern.kv.set(KV_TOASTED, version)
                    tern.kv.set(KV_TOASTED_TIMES, count)
                    cx2:toast("info", text)
                end
            end)
        end
    end)
end

local function lastStderrLine(text: string): string
    local line = ""
    for l in text:gmatch("[^\r\n]+") do line = l end
    return line
end

-- The window machine's plugin step of Update tern-kata leaves its pending key behind; the plugin that loads after a
-- successful install is the version it names. A key of another version waits (the install may still be running) until
-- it is 10 minutes old.
local KV_PENDING = "update.pending"

-- Run once per load of this file: at window start, and after a plugin reload, which runs the file again without
-- window_start (the plugin the install left behind reports its update and carries the hourly check on).
local loaded = false

-- Set below when this Tern raised at an event the plugin needs: the window half says why the plugin is not whole.
local oldTern = false

local function warnOldTern(cx: WindowCx)
    local function warn(to: any, output: string?) to:toast("error", releases.oldTern(output)) end
    local ok = pcall(function()
        tern.process.run({"tern", "--version"}, {timeout_ms = 10000}, function(result, cx2)
            if cx2 then warn(cx2, if result.status == 0 then result.stdout else nil) end
        end)
    end)
    if not ok then warn(cx, nil) end
end

local function onLoad(cx: WindowCx)
    if loaded then return end
    loaded = true
    -- In a call of its own, so one stopped below does not leave the window without its release checks.
    tern.timer(1, releaseCheck)
    if oldTern then warnOldTern(cx) end
    local pending = tern.kv.get(KV_PENDING)
    if pending ~= nil then
        local own = ownVersion()
        local outcome = if own then releases.pendingOutcome(pending, own, os.time()) else "wait"
        if outcome == "updated" and not (pending :: any).done
            and os.time() - (pending :: any).at <= releases.PENDING_TTL then
            -- The step may still fail after it copied the plugin: its end tells, unless the old VM saw it end well. A step that
            -- never reported (Tern closed while it ran) leaves the key to the load after the 10 minutes, which reports the update.
            outcome = "wait"
        end
        if outcome == "updated" then
            tern.kv.set(KV_PENDING, nil)
            cx:toast("success", "Updated the tern-kata plugin to v" .. (pending :: any).version .. ".")
        elseif outcome == "drop" then
            tern.kv.set(KV_PENDING, nil)
        end
    end
end

-- A plugin step still running when this plugin reloaded (its install replaced the files) ends as an event here, since its
-- callback went with the old VM. While the key is set an event is the step's end only when its stdout holds the step's marker line:
-- other children (`tern plugin dir`) end the same way. Clearing the key here also keeps onLoad, which runs on the same load, from
-- reporting a success a second time.
tern.on("process_exit", function(ev: ProcessExitEvent, cx: WindowCx)
    local pending: any = tern.kv.get(KV_PENDING)
    if pending == nil or not ev.stdout:find(releases.STEP_MARKER, 1, true) then return end
    tern.kv.set(KV_PENDING, nil)
    if ev.status == 0 then
        cx:toast("success", "Updated the tern-kata plugin to v" .. tostring(pending.version) .. ".")
    else
        local line = lastStderrLine(ev.stderr)
        cx:toast("error", "Cannot update the tern-kata plugin", line ~= "" and line or ("The install script exited with status " .. tostring(ev.status) .. "."))
    end
end)

tern.on("window_start", onLoad)
tern.timer(1, function(cx)
    if cx then onLoad(cx) end
end)

tern.command({
    id = "update-checks",
    title = "Toggle update checks",
    description = "Turn the look for a newer tern-kata release on or off.",
    icon = "kata",
    run = function(cx)
        withPluginDir(function()
            local off, text = releases.toggle(currentCheck())
            tern.kv.set(KV_OFF, off)
            cx:toast("info", text)
        end)
    end,
})

-- An Attachment the Pane opens floats as a preview, unless the side panel is chosen.
local KV_ATTACHMENTS_SIDE = "attachments.side_panel"
local function attachmentsInSidePanel(): boolean
    local ok, side = pcall(tern.kv.get, KV_ATTACHMENTS_SIDE)
    return ok and side == true
end
tern.route.open(function(req, cx)
    -- The Pane has this window bring back an agent parked here (promptfile.unparkAsk): the only way it has to a window on another
    -- machine. The focus stays: the Pane then focuses or moves the agent, and so learns whether it is back. A request for an agent
    -- this window does not know (Tern lists no command line for one on a Windows host's cmd.exe) is left to Tern, which shows the
    -- file: its text says what to do.
    local ask = if req.how == "preview" then promptfile.unparkAsk(req.path) else nil
    if ask ~= nil then
        for _, agent in agentsOf(cx) do
            local info = if promptfile.key(commandOf(agent)) == ask then cx.session:pane(agent.pane) else nil
            -- One already in a tab is back: the person was faster.
            if info ~= nil and (info.tab ~= nil or cx.layout:unpark(agent.pane, {focus = false})) then return {handled = true} end
        end
        return nil
    end
    if not attachmentview.claims(req.path, req.how) or attachmentsInSidePanel() then return nil end
    return {path = req.path, how = "glimpse"}
end)
tern.command({
    id = "attachments-side-panel",
    title = "Toggle Attachments panel",
    description = "Open Attachments in the side panel, or as a floating preview.",
    icon = "kata",
    run = function(cx)
        local nowSide, text = attachmentview.toggle(attachmentsInSidePanel())
        tern.kv.set(KV_ATTACHMENTS_SIDE, if nowSide then true else nil)
        cx:toast("info", text)
    end,
})

tern.command({
    id = "open",
    title = "Open tern-kata",
    description = "Open a kata Pane on the focused folder's Project.",
    icon = "kata",
    keys = {"f9"},
    run = function(cx) openKata(cx, nil, "", openInTab()) end,
})

tern.command({
    id = "open-in-tab",
    title = "Toggle tern-kata in a tab",
    description = "Open tern-kata in a new tab, or in a split beside the focused Pane.",
    icon = "kata",
    run = function(cx)
        local inTab = not openInTab()
        tern.kv.set(KV_OPEN_IN_TAB, if inTab then true else nil)
        cx:toast("info", if inTab
            then "Open tern-kata opens the Pane in a new tab."
            else "Open tern-kata opens the Pane in a split beside the focused Pane.")
    end,
})

tern.command({
    id = "wrap-up-agents",
    title = "Wrap up all agents",
    description = "Ask every running agent to commit what it has and comment its status.",
    icon = "kata",
    run = function(cx)
        openKata(cx, "wrap-up-sweep", "")
    end,
})

-- The install one-liners per shell family; the session host's OS is not visible from the window, so the user picks.
-- The trailing read keeps the Pane open to show the script's output (a clean exit closes the Pane).
local installScripts = panecommands.SCRIPTS
local installChoices: { PickItem } = {
    {label = "Linux or macOS (sh)", command = "curl -fsSL " .. installScripts .. "install.sh | sh",
        pause = "printf 'Press Enter to close '; read _"},
    {label = "Windows (PowerShell)", command = panecommands.INSTALL_WINDOWS},
}
for _, choice in installChoices do choice.detail = choice.command end

tern.command({
    id = "install",
    title = "Install tern-kata",
    description = "Run the install script in a new Pane on the session host.",
    icon = "kata",
    run = function(cx)
        cx:pick({
            items = installChoices,
            placeholder = "Run the install script in a new Pane on the session host",
            action = "install",
        }):next(function(choice, err, cx2)
            if not choice or not cx2 then return end
            launch(cx2, choice.pause and (choice.command .. "; " .. choice.pause) or choice.command)
        end)
    end,
})

-- Update tern-kata: the session host first, in a Pane on the focused Pane's host. The window machine's plugin follows when
-- the update ended well and that host is another machine; on the window's own machine the update brought the plugin along.
local function updatePlugin(cx: WindowCx, version: string)
    tern.kv.set(KV_PENDING, {version = version, at = os.time()})
    local argv, env, stdin = releases.pluginStep(version, tern.runtime.os, tern.getenv("TERN_KATA_BASE_URL"))
    -- Tern starts the process in this plugin's folder, which the install replaces: on Windows a folder a process works in
    -- can't be replaced ("os error 32"), so the step runs in the home folder.
    local home = tern.getenv(if tern.runtime.os == "windows" then "USERPROFILE" else "HOME")
    local ok = pcall(function()
        tern.process.run(argv, {cwd = home, env = env, stdin = stdin, timeout_ms = 5 * 60 * 1000}, function(result, cx2)
            -- Success reloads the plugin, so this callback usually never runs; the new one reports it. A step that ended
            -- before the reload reached this VM marks the key done, which tells the new load the step ended well.
            if result.status == 0 then
                local pending: any = tern.kv.get(KV_PENDING)
                if type(pending) == "table" then
                    pending.done = true
                    tern.kv.set(KV_PENDING, pending)
                end
                return
            end
            tern.kv.set(KV_PENDING, nil)
            if cx2 then
                local line = lastStderrLine(result.stderr)
                cx2:toast("error", "Cannot update the tern-kata plugin", line ~= "" and line or ("The install script exited with status " .. result.status .. "."))
            end
        end)
    end)
    if not ok then
        tern.kv.set(KV_PENDING, nil)
        cx:toast("error", "Cannot update the plugin on this device", "tern-kata was updated on the session host. Update the plugin on a machine that can run the install script.")
    end
end

-- Polls once a second until the update's Pane ends: a non-zero exit marks it exited and the Pane stays to be read (a
-- failure); a Pane that is gone, or marked exited with status 0, is success. A window plugin already at the release's
-- version is not installed again, as `tern-kata update` leaves a plugin copy of the same version alone, and a linked one
-- (a checkout) is left as it is, as the install script would.
local function watchUpdate(pane: number, version: string, remote: boolean)
    local looks = panewatch.looks()
    panewatch.keepLooking(looks, function(run) tern.timer(1000, run) end, function(cx: WindowCx?)
        if not cx then return end
        local info = cx.session:pane(pane)
        if info and info.exited == nil then return end
        if (info and info.exited ~= 0) or not remote then
            looks.on = false
            return
        end
        local upToDate = ownVersion() == version
        -- Ended before it acts: a look stopped from here on must not install or toast a second time.
        looks.on = false
        if upToDate then
            cx:toast("info", "The tern-kata plugin v" .. version .. " is up to date.")
            return
        end
        withPluginDir(function()
            if releases.isLinked(tern.plugin.dir, pluginDir) then
                cx:toast("info", "The tern-kata plugin is linked, so it stays as it is.")
                return
            end
            updatePlugin(cx, version)
        end)
    end, function(cx: WindowCx?)
        if not cx or not remote then return end -- only the plugin step of a remote host's update is left to this watch
        cx:toast("error", "This machine's plugin was not updated", "Tern stopped it for taking too long. When the update in the Pane has ended, run Update tern-kata again.")
    end)
end

tern.command({
    id = "update",
    title = "Update tern-kata",
    description = "Update tern-kata on the session host, then this machine's plugin.",
    icon = "kata",
    run = function(cx)
        local remote = cx.hosts:current().kind == "remote"
        tern.fetch(versionTextUrl(), {timeout_ms = 15000}, function(result, cx2)
            if not cx2 then return end
            local version = if result.error == nil and result.status == 200 then releases.release(result.body) else nil
            if not version then
                cx2:toast("error", "Cannot update tern-kata", "version.txt of the latest release is unreadable.")
                return
            end
            local pane = launch(cx2, panecommands.UPDATE)
            if pane then
                changeUpdatePanes(pane, true)
                watchUpdate(pane, version, remote)
            end
        end)
    end,
})

-- A state push read: its pane's host is learned from the pane the push came in, and every mount is drawn from the state of the focused
-- pane's host (mounts.luau).
-- The host-drawn worker widget this plugin used to offer is gone: its id leaves the bar's `widgets` setting and the mount shows in
-- its place (workermount.migrate), once a push has shown that the session host's plugin carries the worker section the mount draws.
-- Not over until it ran to its end: a failed settings write is tried again at the next push read.
local migrateWorkerWidget = workermount.migrator(function(cx: any): workermount.Migration
    return {
        get = function(name: string): any return cx.settings:get(name) end,
        set = function(name: string, value: any) cx.settings:set(name, value) end,
        kv = tern.kv,
    }
end, function() controller:refresh() end)
-- A run the worker newly holds is announced (heldnotice.luau): a system notification while Tern is in the background, else a warning
-- toast. Each host has its own notification, taken back once that host holds no run (also one posted before a plugin reload: Tern
-- takes back an id shown or not). A click shows the held runs when the focused pane is on that host (the host the worker widget
-- shows), and otherwise says so rather than show another host's.
local heldSeen: heldnotice.Seen = {}
local function announceHeld(cx: WindowCx, snap: snapshot.Snapshot, key: string)
    local id = heldnotice.ID .. "/" .. key
    local _, none = heldnotice.notice(heldSeen, key, snap.worker, function(notice)
        if not cx:notify({title = notice.title, body = notice.body, id = id}) then
            cx:toast("warning", notice.title, notice.body)
        end
    end)
    if none then cx:remove_notification(id) end
end
-- A Tern without this event is older than the minimum and has no cx:notify either. Unguarded, the registration would end this
-- file here, and F9, kata links and Update tern-kata with it.
oldTern = not releases.register(tern.on :: any, "notification_action", function(ev: { id: string, pane: number? }, cx: WindowCx)
    local prefix = heldnotice.ID .. "/"
    if string.sub(ev.id, 1, #prefix) ~= prefix then return end
    syncFocus(cx)
    local shown = controller:shown_host()
    if shown == nil then
        cx:toast("warning", "Cannot tell this pane's host yet", "Change folder or run a command in it, then run Show held runs.")
        return
    elseif shown ~= string.sub(ev.id, #prefix + 1) then
        cx:toast("warning", "Those runs are held on another host", "Focus a pane of that host, then run Show held runs.")
        return
    end
    openKata(cx, "show-held-runs", "")
end)
pushEnv = {
    json = tern.json,
    own = function(cx: any, pane: number): (boolean?, number?) return ownPane(cx, pane) end,
    migrate = migrateWorkerWidget,
    received = if oldTern then function() end else announceHeld,
}
-- The host sends its state at every event of every pane it keeps, so most pushes repeat the text last read for their key: those only
-- say which host the pane is of (pushread.luau). The controller owns the queue: a closed pane's queued push is dropped by
-- controller:forget, in pane_closed.

tern.route.link(function(link, cx)
    -- The host half's state push arrives as a link (statepush.luau). It is claimed whatever it holds and never shown as one.
    if snapshot.claims(link.url) then
        -- Queued: the route has 50 ms and a push is decoded and drawn from a timer (pushqueue.luau).
        statePull:pushed(link.pane)
        controller:push(link.pane, link.url)
        return {handled = true}
    end
    local project, shortID = issueref.link(link.url)
    if not project or not shortID then return nil end
    -- Alt with the click that opens a link (Ctrl+Alt in a terminal, Alt in a chat) opens the Issue actions menu instead of the Issue.
    if link.mods.alt then
        openIssueMenu(project, shortID)
        return {handled = true}
    end
    openKata(cx, "select-issue", project .. "/" .. shortID)
    return {handled = true}
end)
