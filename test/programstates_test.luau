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

local claude = line("claude")

-- A watch and a zsh pane 4 of it: `run` and `done` are the shell's events, `look` what a relay then reads of the pane.
local function shell(program: string?)
    local watch = programstates.watch()
    local zsh = program or "/bin/zsh"
    local running: string? = nil
    local last: any = nil
    local function look(): string
        local info = {pane = 4, program = zsh, running = if running then {line = running} else nil, last = last}
        return relayed(watch, {}, {programstates.pane(watch, info)})
    end
    local function run(typed: string)
        running = typed
        programstates.started(watch, 4, typed)
    end
    local function done(status_: number): boolean
        local typed = running :: string
        running, last = nil, {line = typed, status = status_}
        return programstates.finished(watch, 4, zsh, typed, status_)
    end
    return watch, run, done, look
end

test("a typed agent that was suspended keeps its state, and fg brings it back to be ended", function()
    for _, fg in {"fg", "%", "%1", "fg 1", "fg %1", "fg %+", "fg %-", "fg %claude", "fg; true", "clear && fg", "cd x; fg"} do
        local watch, run, done, look = shell()
        run(claude)
        status(watch, 4, "working")
        same(done(148), false)
        same(look(), "4:working")
        run("ls")
        same(look(), "4:working")
        same(done(0), false)
        same(look(), "4:working")
        run(fg)
        same(look(), "4:working")
        same(done(148), false)
        run(fg)
        same(done(0), true)
        same(look(), "4:ended")
    end
end)

test("the agent fg brings back is in the state the daemon last said, which it does not repeat", function()
    local watch, run, done = shell("/bin/bash")
    run(line("claude"))
    status(watch, 4, "working")
    done(148)
    run("claude")
    status(watch, 4, "waiting_input")
    same(watch.states[4], "working")
    done(0)
    run("git log fg-branch")
    same(watch.states[4], "working")
    done(0)
    run("fg")
    same(watch.states[4], "waiting_input")
end)

test("fish does not tell a quit from a suspend, so its agent is not said to be set aside", function()
    for program, aside in {["/usr/bin/fish"] = false, ["/bin/bash"] = true} do
        local watch = programstates.watch()
        programstates.started(watch, 4, line("claude"))
        programstates.finished(watch, 4, program, line("claude"), if aside then 148 else 0)
        local pane = programstates.pane(watch, {pane = 4, program = program})
        same(pane.aside, aside)
        same(pane.ended, false)
    end
end)

test("fish and `&` set a line aside, any other end of it ends the agent", function()
    local cases: { { any } } = {{"/bin/zsh", 0, "4:ended"}, {"/bin/zsh", 137, "4:ended"}, {"/bin/zsh", 145, "4:"},
        {"/bin/zsh", 150, "4:"}, {"/usr/bin/fish", 0, "4:"}, {"/usr/bin/fish", 137, "4:ended"}}
    for _, c in cases do
        local _, run, done, look = shell(c[1])
        run(claude)
        done(c[2])
        same(look(), c[3])
    end
    for _, typed in {claude .. " &", claude .. "&!"} do
        local _, run, done = shell()
        run(typed)
        same(done(0), false)
    end
    -- A tmux or a wrapper script at the prompt says nothing of the agent inside.
    local _, run, done, look = shell()
    run("tmux attach")
    same(done(0), false)
    same(look(), "")
end)

test("an ended agent comes back only when an agent's line starts, whatever the daemon says", function()
    local codex = line("codex")
    local watch, run, done, look = shell()
    run(claude)
    status(watch, 4, "working")
    same(done(137), true)
    run("ls")
    same(look(), "4:ended")
    same(done(0), false)
    status(watch, 4, "idle")
    same(look(), "4:ended")
    -- A script, an alias or a plain `claude` in that shell.
    run("./again.sh")
    status(watch, 4, "working")
    same(look(), "4:ended")
    same(done(0), false)
    -- The next agent's line is unknown until its program reports.
    run(codex)
    same(look(), "4:")
    status(watch, 4, "idle")
    same(look(), "4:")
end)

test("an agent set aside keeps its state while another line runs, and says it is set aside", function()
    local watch, run, done = shell("/bin/bash")
    local function said(): string
        local info = {pane = 4, program = "/bin/bash"}
        local agent = programstates.agents(watch, {}, {programstates.pane(watch, info)})[1]
        return `{agent.state} {agent.aside}`
    end
    run(claude)
    status(watch, 4, "idle", "done")
    done(148)
    same(said(), "idle true")
    run("claude")
    status(watch, 4, "working")
    same(said(), "idle true")
    done(0)
    -- A new subscription prints the pane's last word again, which the other program left.
    table.clear(watch.states)
    run("make")
    status(watch, 4, "working")
    same(said(), " true")
    done(0)
    run("fg")
    status(watch, 4, "waiting_input")
    same(said(), "waiting_input nil")
end)

test("an agent Tern lists says it is set aside too", function()
    local watch = programstates.watch()
    status(watch, 4, "idle", "done")
    local panes = {{pane = 4, line = line("claude"), aside = true}}
    local listed = {{pane = 4, command = line("claude"), state = "idle"}}
    same(programstates.agents(watch, listed, panes)[1].aside, true)
end)

test("a window opened later reads the end from the pane, and a stale last line does not undo a start", function()
    local watch = programstates.watch()
    local ended = {line = claude, status = 137}
    same(programstates.pane(watch, {pane = 4, program = "/bin/zsh", last = ended}).ended, true)
    programstates.started(watch, 4, "fg")
    programstates.started(watch, 4, line("pi"))
    same(programstates.pane(watch, {pane = 4, program = "/bin/zsh", last = ended}).ended, false)
    -- A block's own program that exited is no guess.
    local exited = programstates.pane(watch, {pane = 5, exited = 1, last = ended})
    same(exited.exited, true)
    same(exited.ended, nil)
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
