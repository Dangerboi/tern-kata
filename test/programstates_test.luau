--!strict

-- Tests of the Claude Code, pi and Codex agent states on plain data, outside Tern: `luau test/programstates_test.luau`.

local programstates = require("../programstates")
local harness = require("./harness")
local test = harness.test

local function line(program: string): string
    return "tern-kata agent --address-prefix=dana/a --ref=demo#abc -- " .. program .. " --flag @/s/tern-kata/agent-prompts/prompt-7-x.md"
end

local function changed(event: any): (string?, string?, programstates.Watch)
    local watch = programstates.watch()
    programstates.apply(watch, {event = "status_changed", pane = 4, state = "working"})
    local _, old, new = programstates.apply(watch, event)
    return old, new, watch
end

local function same(got: any, want: any)
    assert(got == want, `got {got}, want {want}`)
end

local function status(watch: programstates.Watch, pane: number, state: string, outcome: string?)
    return programstates.apply(watch, {event = "status_changed", pane = pane, state = state, outcome = outcome})
end

local function relayed(watch: programstates.Watch, listed: { any }, panes: { programstates.Pane }): string
    local got = {}
    for _, agent in programstates.agents(watch, listed, panes) do table.insert(got, `{agent.pane}:{agent.state}`) end
    return table.concat(got, " ")
end

test("a line changes the pane's state", function()
    local watch = programstates.watch()
    for _, step in {"working", "waiting_input", "working", "idle"} do
        local pane, _, new = status(watch, 4, step)
        same(pane, 4)
        same(new, step)
        same(watch.states[4], step)
    end
    same(status(watch, 4, "idle", "done"), nil)
end)

test("an exit is news but not a state, a closed or sleeping pane has none", function()
    local _, new, watch = changed({event = "pane_exited", pane = 4, status = 1})
    same(new, "exited")
    same(watch.states[4], "working")
    for _, event in {"pane_closed", "pane_hibernated"} do
        local old, gone, after = changed({event = event, pane = 4})
        same(old, "working")
        same(gone, nil)
        same(after.reported[4], nil)
    end
end)

test("an idle from a program that has not reported is no state", function()
    local watch = programstates.watch()
    local panes = {{pane = 4, line = line("claude")}}
    local listed = {{pane = 5, command = line("codex"), state = "idle"}, {pane = 6, command = line("omp"), state = "idle"}}
    for _, pane in {4, 5, 6} do status(watch, pane, "idle") end
    same(relayed(watch, listed, panes), "5: 6:idle 4:")
    status(watch, 4, "idle", "done")
    status(watch, 5, "waiting_input")
    status(watch, 5, "idle")
    same(relayed(watch, listed, panes), "5:idle 6:idle 4:idle")
    -- A new subscription says the same bare idle of an agent that reported before.
    table.clear(watch.states)
    status(watch, 5, "idle")
    same(relayed(watch, listed, {}), "5:idle 6:idle")
end)

test("a living agent run again in its block is not taken for gone", function()
    local watch = programstates.watch()
    status(watch, 4, "idle", "done")
    programstates.apply(watch, {event = "pane_exited", pane = 4})
    same(relayed(watch, {}, {{pane = 4, line = line("claude"), exited = true}}), "4:exited")
    -- Tern prints nothing for the new run: its word for the pane is what it was.
    same(relayed(watch, {}, {{pane = 4, line = line("claude"), exited = false}}), "4:idle")
end)

test("an exit no subscription saw is read from the pane, and a window opened after it forgets it at the next run", function()
    local watch = programstates.watch()
    local listed = {{pane = 4, command = line("claude"), state = "idle"}}
    same(relayed(watch, listed, {{pane = 4, exited = true}}), "4:exited")
    status(watch, 4, "idle")
    same(relayed(watch, listed, {{pane = 4, exited = false}}), "4:idle")
    same(relayed(watch, {}, {{pane = 7, line = line("pi"), exited = true}}), "7:exited")
    same(relayed(watch, {}, {{pane = 8, line = line("pi"), exited = false}}), "8:")
end)

test("an agent typed into a shell is gone once its line ended, not while suspended", function()
    local claude = line("claude")
    local function ended(status: number, program: string?, last: string?): boolean
        local _, gone = programstates.line({program = program or "/bin/zsh", last = {line = last or claude, status = status}})
        return gone
    end
    -- Quit, killed, terminated, crashed.
    for _, status in {0, 1, 137, 143} do same(ended(status), true) end
    for status = 145, 150 do same(ended(status), false) end
    same(ended(0, "/usr/bin/fish"), false)
    same(ended(137, "/usr/bin/fish"), true)
    -- A tmux or a wrapper script at the prompt says nothing of the agent inside.
    same(ended(0, nil, "tmux attach"), false)
    local typed, gone = programstates.line({running = {line = claude}, last = {line = claude, status = 137}})
    same(typed, claude)
    same(gone, false)

    local watch = programstates.watch()
    status(watch, 4, "working")
    local said, exited = programstates.line({last = {line = claude, status = 137}})
    same(relayed(watch, {}, {{pane = 4, line = said, exited = exited}}), "4:exited")
end)

test("an agent gone from its shell stays exited until an agent's line runs there again", function()
    local claude, codex = line("claude"), line("codex")
    local watch = programstates.watch()
    local function pane(info: any): string
        info.pane, info.program = 4, "/bin/zsh"
        return relayed(watch, {}, {programstates.pane(watch, info)})
    end
    status(watch, 4, "working")
    same(programstates.finished(watch, 4, "/bin/zsh", claude, 137), true)
    same(pane({last = {line = claude, status = 137}}), "4:exited")
    same(pane({running = {line = "ls"}, last = {line = claude, status = 137}}), "4:exited")
    same(programstates.finished(watch, 4, "/bin/zsh", "ls", 0), false)
    same(pane({last = {line = "ls", status = 0}}), "4:exited")
    -- The next agent's line is unknown until its program reports, and its suspend is no exit.
    programstates.started(watch, 4, codex)
    same(pane({running = {line = codex}}), "4:")
    status(watch, 4, "idle")
    same(pane({running = {line = codex}}), "4:")
    same(programstates.finished(watch, 4, "/bin/zsh", codex, 148), false)
    same(pane({last = {line = "ls", status = 0}}), "")
end)

test("a line that starts the agent in the background has not ended it", function()
    for _, typed in {line("claude") .. " &", line("claude") .. "&!"} do
        local _, gone = programstates.line({program = "/bin/zsh", last = {line = typed, status = 0}})
        same(gone, false)
    end
end)

test("an agent that never reported stays unknown after a new subscription", function()
    local watch = programstates.watch()
    local listed = {{pane = 5, command = line("claude"), state = "idle"}}
    status(watch, 5, "idle")
    table.clear(watch.states)
    same(relayed(watch, listed, {}), "5:")
end)

test("only an event of the daemon counts as heard", function()
    same(programstates.isEvent({event = "status_changed", pane = 4, state = "idle"}), true)
    same(programstates.isEvent({error = "unknown kind"}), false)
    same(programstates.isEvent("settings loaded"), false)
end)

test("another host's pane and another line change nothing", function()
    local watch = programstates.watch()
    same(status(watch, 2 ^ 52 + 4, "working"), nil)
    same(programstates.apply(watch, {event = "pane_started", pane = 4}), nil)
    same(programstates.apply(watch, "settings loaded"), nil)
    same(next(watch.states), nil)
    same(relayed(watch, {}, {{pane = 2 ^ 52 + 4, line = line("claude")}}), "")
end)

test("only the three programs' agents are added, once, and Tern's own entries stay as they are", function()
    local listed = {{pane = 1, command = line("omp"), state = "idle", last_message = "hi"}}
    local watch = programstates.watch()
    for _, pane in {1, 2, 3, 4, 5, 6, 8} do status(watch, pane, if pane == 2 then "waiting_input" else "working") end
    local agents = programstates.agents(watch, listed, {
        {pane = 1, line = line("claude")},
        {pane = 2, line = line("claude")},
        {pane = 3, line = line("/usr/local/bin/pi")},
        {pane = 4, line = line("'C:\\my tools\\codex.exe'")},
        {pane = 5, line = line("aider")},
        {pane = 6, line = "claude @/home/u/notes.md"},
        {pane = 8, line = nil},
    })
    local got = {}
    for _, agent in agents do table.insert(got, `{agent.pane}:{agent.state}`) end
    same(table.concat(got, " "), "1:idle 2:waiting_input 3:working 4:working")
    assert(agents[1] == listed[1], "Tern's entry was replaced")
    same(agents[2].command, line("claude"))
    same(programstates.covers(line('"/my tools/claude"')), true)
end)

test("a subscription that prints nothing is made again ever later, at last once a minute", function()
    local delays = {}
    for failures = 0, 8 do table.insert(delays, tostring(programstates.retryDelay(failures))) end
    same(table.concat(delays, " "), "1000 1000 2000 4000 8000 16000 32000 60000 60000")
end)

harness.finish()
