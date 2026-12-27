--!strict

-- The host half runs in Tern's session daemon, with or without a window. It keeps `tern-kata worker` running: it starts
-- the worker when the Supervision rule holds, and starts it again, backing off, whenever it exits. A worker it did not
-- start is left running: one its earlier load started (a plugin reload or a Tern update's handoff loads this file again
-- while the worker runs on) or one started by hand. The end of a worker its earlier load started comes as a `process_exit`
-- event: the host half then starts one at once and logs how that worker ended. For a worker started by hand or after a daemon
-- restart it starts one within a poll of that worker's end.
-- It starts the worker with `tern.process.spawn`: no time limit, and each stderr line goes to Tern's daemon log as it comes
-- (warn, which the default log keeps). A worker adopted after a reload has no callback any more: Tern keeps reading its
-- stderr, but only the last 64 KiB reach the `process_exit` event, whose last line is logged with its end.
-- While this load's worker runs, or the Supervision rule holds and the poll finds a worker already running, it also asks
-- `tern-kata worker status --json` and keeps a short summary of it (workersummary.luau).
-- It pushes the host's state to windows (statepush.luau, snapshot.luau): whenever the summary changes it opens a state url on
-- the context of each pane that had a host event, and writes the same snapshot to tern.kv. The worker widget a window draws
-- (workercard.luau) reads it, so every window attached to this host shows the session host's worker, a remote one included.
-- The push is held until the snapshot question has answered or failed once (the first look asks it even with no pane folder), so a
-- state goes out with its host id whenever the binary can say it; a host whose id cannot be read (no binary, a failed ask, a binary
-- before ids) sends without one.
-- A Resume or Abandon on its card is not run here: the window sends it to a kata Pane (window.luau), which asks the worker.
-- This load's worker is summarized until it exits, even after worker.manual appears, since nothing asks `worker supervised`
-- while it runs; the summary is dropped when no worker runs or, for a worker this load did not start, when the rule does not
-- hold (worker.manual, no worker.toml), and when a running worker's binary can no longer be found. A failed read keeps the
-- last summary.
-- A look asks the worker question, then the questions of `extras`, one at a time (questions.luau); the last answer arms the next look.
-- The snapshot question (readyquestion.luau) is the first extra. The team drive (teamdrive.luau) has no time limit and runs in a
-- side slot of its own beside the chain: at most one drive and one other question are out at once, and a long drive delays no look.
-- Turning it off: create worker.manual beside worker.toml (see docs/guide/worker.md).
-- This file does not decide the rule, find the config folder or see which worker runs: it asks `tern-kata worker
-- supervised`, whose answer is worker.SupervisionOn and worker.RunningWorker in internal/worker/supervision.go (the one
-- place each is held; the Go tests pin them).

local panecommands = require("./panecommands")
local questions = require("./questions")
local readyquestion = require("./readyquestion")
local reopen = require("./reopen")
local startedagents = require("./startedagents")
local statepush = require("./statepush")
local teamdrive = require("./teamdrive")
local workersummary = require("./workersummary")

local os_name = tern.runtime.os
local windows = os_name == "windows"
local sep = windows and "\\" or "/"
local path_sep = windows and ";" or ":"

local MIN_DELAY = 1000
local MAX_DELAY = 60000
-- A worker that stayed up this long was healthy: its next restart starts the backoff over.
local HEALTHY_MS = 60000
local POLL_MS = 10000
-- The first look at a worker just started: its status is ready within moments, and the widget should not wait a whole poll.
local FIRST_LOOK_MS = 2000
-- The worker starts its own log lines with this; a fatal error or a Go trace comes without it.
local WORKER_PREFIX = "tern-kata worker: "

local running = false
local chain = questions.newChain(POLL_MS)
-- Failing questions, logged once until the message changes or the question succeeds.
local question_log = questions.newLog()
-- The tern-kata binary the look in progress asks.
local look_binary = ""
-- Questions a look asks after the worker question, in order; a question is added by inserting a table (name, args,
-- timeout_ms, when, on_answer, on_fail; see questions.Question) here. timeout_ms nil is no limit.
local extras: { questions.Question } = {}
-- Teams and agent cleanup move with no Pane open: `tern-kata team drive` runs at the end of every look.
table.insert(extras, teamdrive.question(question_log, function(line: string) tern.log.warn(line) end, os.time()))
-- worker.toml's text when the worker was last started: a different text on disk means the wait no longer applies.
local started_text: string? = nil
local warned_missing = false
local warned_status = false
local last_summary: workersummary.Summary? = nil
-- The host's state, sent to the windows as the host events bring their contexts (the state push). A section of it is set where
-- its source answers.
local push = statepush.new({
    json = tern.json,
    kv_set = tern.kv.set,
    log = function(text: string) tern.log.warn(text) end,
    now = tern.now,
})
-- Held until the first answer or failure of the snapshot question (set_ready, below): an answer tells this host's id, a failure
-- releases the push with none, so a window does not wait on a host that cannot say it.
push:hold()
-- What the last look said of the host's agents, and the ones seen to start since this file loaded (startedagents.luau).
local known_agents: { [string]: string }? = nil
local started: startedagents.Started = {}
local missing_agents: startedagents.Started = {}
local function push_agents()
    push:section("agents", startedagents.with(started, known_agents))
end
-- The Kata sidebar's data: the Binding of each pane folder, the ready Issues of the Projects they name and the kata agents of this
-- host with their Issue refs (readyquestion.luau), set as one change of the push. 
local function set_ready(bindings: any?, ready: any?, agents: any?, host: string?)
    local set: { [string]: any } = {}
    local clear: { string } = {}
    -- The host's id stays once known: it names whose state this is, whether or not a pane has a folder.
    if host ~= nil then set.host = host end
    if bindings ~= nil then set.bindings = bindings else table.insert(clear, "bindings") end
    if ready ~= nil then set.ready = ready else table.insert(clear, "ready") end
    known_agents = agents
    local listed, panes = pcall(tern.pane.list)
    if listed then
        local ids: { number } = {}
        for _, pane in panes do table.insert(ids, pane.pane) end
        missing_agents = startedagents.prune(started, ids, missing_agents)
    end
    local all = startedagents.with(started, agents)
    if all ~= nil then set.agents = all else table.insert(clear, "agents") end
    push:sections(set, clear)
    push:release()
end
-- The folder each pane's last `cwd` event named: Tern's pane list can lag a folder change, so the event wins over the list.
local event_cwd: { [number]: string } = {}
table.insert(extras, 1, readyquestion.question({
    panes = function(): { readyquestion.Pane }
        local ok, panes = pcall(tern.pane.list)
        local folders: { readyquestion.Pane } = {}
        if ok then
            for _, pane in panes do table.insert(folders, { cwd = event_cwd[pane.pane] or pane.cwd }) end
        end
        return folders
    end,
    json = tern.json,
    set = set_ready,
    log = question_log,
    warn = function(line: string) tern.log.warn(line) end,
}))
-- A look has run and told the push what it found, even if that was nothing: the state is known then, with no worker if
-- none was found.
local state_known = false
local ASK_LIMIT_MS = 10000
local STATUS = "status"
local SUPERVISED = "supervised"
-- `worker supervised` exits with HELD, printing one line that names the worker, when the rule holds and a worker this
-- load did not start already runs. The line is logged once per worker: a reload (a file saved in a checkout linked with
-- `tern plugin link`, `tern plugin reload`) runs this file again, so the last line logged is kept in tern.kv, which outlives the load.
local HELD = 4
local KV_HELD = "supervision.held"
local held_line: string? = nil

local restart_delay = MIN_DELAY
-- Tern's clock (ms) before which no start is made.
local next_start = 0

-- The next start comes at once and at the shortest delay, as after a healthy run.
local function reset_backoff()
    restart_delay = MIN_DELAY
    next_start = 0
end

local function schedule_restart(): number
    local waited = restart_delay
    next_start = tern.now() + waited
    restart_delay = math.min(waited * 2, MAX_DELAY)
    return waited
end

local function join(...: string): string
    return table.concat({...}, sep)
end

local function env(name: string): string?
    local value = tern.getenv(name)
    if value == nil or value == "" then return nil end
    return value
end

local function split_path(): { string }
    local dirs = {}
    for dir in (env("PATH") or ""):gmatch("[^" .. path_sep .. "]+") do
        table.insert(dirs, dir)
    end
    return dirs
end

-- Folders the daemon's own PATH may lack (it takes the PATH of whatever started Tern): where install.sh/install.ps1,
-- Go, Homebrew, Tern's bundled omp and Tern itself (`tern`, which the team drive runs) put programs.
local function known_dirs(): { string }
    local dirs = {}
    local function add(dir: string?)
        if dir then table.insert(dirs, dir) end
    end
    local home = env("HOME")
    add(env("TERN_KATA_INSTALL_DIR"))
    if windows then
        local local_app = env("LOCALAPPDATA")
        add(local_app and join(local_app, "Programs", "tern-kata"))
        local profile = env("USERPROFILE")
        add(profile and join(profile, "go", "bin"))
        add(local_app and join(local_app, "Tern", "omp", "bin"))
        add(local_app and join(local_app, "Tern", "build"))
    else
        add(home and join(home, ".local", "bin"))
        add(home and join(home, ".local", "share", "tern", "omp", "bin"))
        add(home and join(home, "Library", "Application Support", "tern", "omp", "bin"))
        add(home and join(home, ".local", "share", "tern", "build"))
        add(home and join(home, "Library", "Application Support", "tern", "build"))
        add(home and join(home, "go", "bin"))
        add("/opt/homebrew/bin")
        add("/home/linuxbrew/.linuxbrew/bin")
        add("/usr/local/bin")
    end
    return dirs
end

local function find_binary(): string?
    local name = windows and "tern-kata.exe" or "tern-kata"
    for _, list in {split_path(), known_dirs()} do
        for _, dir in list do
            local candidate = join(dir, name)
            if tern.fs.exists(candidate) then return candidate end
        end
    end
    return nil
end

-- The daemon's PATH, then the known folders that exist, so a started program finds omp however Tern was started.
local function tool_path(): string
    local dirs = split_path()
    local seen: { [string]: boolean } = {}
    for _, dir in dirs do seen[dir] = true end
    for _, dir in known_dirs() do
        if not seen[dir] and tern.fs.exists(dir) then
            table.insert(dirs, dir)
            seen[dir] = true
        end
    end
    return table.concat(dirs, path_sep)
end

-- Tern starts a plugin's processes in the plugin's folder, and on Windows a folder some process works in can't be
-- replaced: a worker started there would make every reinstall of the plugin fail ("os error 32") while it runs. The
-- worker and its question start in the home folder instead (Tern's default when there is none).
local function home_dir(): string?
    return env(if windows then "USERPROFILE" else "HOME")
end

local function process_options(timeout_ms: number?, extra_env: { [string]: string }?): ProcessOptions
    local vars = { PATH = tool_path() }
    if extra_env then
        for name, value in extra_env do vars[name] = value end
    end
    return { cwd = home_dir(), env = vars, timeout_ms = timeout_ms }
end

local start

local pending: TimerHandle? = nil

local function arm(ms: number)
    if pending then pending:cancel() end
    pending = tern.timer(ms, function()
        pending = nil
        start()
    end)
end

local function last_line(text: string): string
    local line = ""
    for l in text:gmatch("[^\r\n]+") do line = l end
    return line
end

-- The windows' worker widget shows `last_summary`: it goes to the push (which sends only a changed snapshot), a nil summary too,
-- which takes the widget away.
local function show_worker()
    state_known = true
    push:section("worker", last_summary)
end

local function clear_summary()
    last_summary = nil
    questions.succeeded(question_log, STATUS)
    show_worker()
end

-- Runs `q`, which the chain has marked out. Whatever happens to it, the chain moves on: the next question of the look, or
-- when the look is over the next look (the only place a look is re-armed). An answer that raises is logged; a question
-- that cannot start gets its error text in `on_fail`. A stale answer (drop_answer was called while it was out) is dropped
-- with the rest of the look and the next look comes at once.
local run

local function advance(delay: number?)
    local step = questions.advance(chain, delay)
    if step.next ~= nil then return run(step.next) end
    arm(step.delay_ms)
end

-- Starts `q`'s process and calls `done` with its result; returns the error text when it could not start (the arguments of this
-- look included).
local function spawn_question(q: questions.Question, done: (ProcessResult) -> ()): string?
    local args, args_err = questions.command_args(q)
    if args == nil then return args_err end
    local command = {look_binary}
    for _, arg in args do table.insert(command, arg) end
    local ok, err = pcall(function()
        tern.process.run(command, process_options(q.timeout_ms, q.env), done)
    end)
    if ok then return nil end
    return tostring(err)
end

local function report_failure(q: questions.Question, why: string)
    local err = questions.report_failure(q, why)
    if err ~= nil then tern.log.warn("tern-kata: could not report that `tern-kata " .. table.concat(q.args, " ") .. "` failed (" .. why .. "): " .. err) end
end

function run(q: questions.Question)
    local err = spawn_question(q, function(result: ProcessResult)
        if not questions.arrived(chain) then
            if q.on_dropped ~= nil then pcall(q.on_dropped, result) end
            return arm(1)
        end
        local answered_ok, delay = pcall(q.on_answer, result)
        if not answered_ok then
            tern.log.warn("tern-kata: could not handle the answer of `tern-kata " .. table.concat(q.args, " ") .. "`: " .. tostring(delay))
            delay = nil
        end
        advance(delay)
    end)
    if err == nil then return end
    report_failure(q, err)
    advance(nil)
end

-- Runs the side question (the team drive) in its slot beside the chain: its answer is never stale, and it moves no look.
local function run_side(q: questions.Question)
    local err = spawn_question(q, function(result: ProcessResult)
        questions.side_done(chain)
        local answered_ok, failure = pcall(q.on_answer, result)
        if not answered_ok then
            tern.log.warn("tern-kata: could not handle the answer of `tern-kata " .. table.concat(q.args, " ") .. "`: " .. tostring(failure))
        end
    end)
    if err == nil then return end
    questions.side_done(chain)
    report_failure(q, err)
end

local function drop_answer()
    questions.drop(chain)
end

local function status_question(): questions.Question
    local function failed(why: string)
        if questions.failed(question_log, STATUS, why) then
            tern.log.warn("tern-kata: could not read the worker's status for the worker widget (" .. why .. "); keeping the last summary")
        end
    end
    local function store(summary: workersummary.Summary)
        last_summary = summary
        show_worker()
    end
    local function failed_read(why: string)
        failed(why)
        if last_summary ~= nil then store(last_summary) end
    end
    return {
        name = STATUS,
        args = {"worker", "status", "--json"},
        timeout_ms = ASK_LIMIT_MS,
        on_fail = failed_read,
        on_answer = function(result: ProcessResult): number?
            if result.status ~= 0 or result.timed_out then
                failed_read(if result.timed_out then "timed out" else "status " .. result.status .. ": " .. last_line(result.stderr))
                return nil
            end
            local decoded, status = pcall(tern.json.decode, result.stdout)
            local summary = decoded and workersummary.of(status) or nil
            if summary == nil then
                failed_read("unexpected output")
                return nil
            end
            questions.succeeded(question_log, STATUS)
            store(summary)
            return nil
        end,
    }
end

-- Starts the worker if the backoff allows; returns the delay of the next look. config is worker.toml's text, which `worker
-- supervised` printed.
local function launch(binary: string, config: string): number
    local wait = next_start - tern.now()
    if wait > 0 then return math.min(wait, POLL_MS) end
    started_text = config
    local started = tern.now()
    local function exited(status: number, last: string, timed_out: boolean)
        running = false
        clear_summary()
        drop_answer()
        local ran = tern.now() - started
        if ran >= HEALTHY_MS or timed_out then restart_delay = MIN_DELAY end
        local waited = schedule_restart()
        tern.log.warn("tern-kata: the worker exited with status " .. status .. " after " .. ran // 1000 .. " s (" .. last .. "); restarting in " .. waited // 1000 .. " s")
        arm(math.min(next_start - tern.now(), POLL_MS))
    end
    -- Spawning raises on iOS and in Carly's VM, and this half lives in the session daemon: a raise here is a start failure.
    local worker_env = { TERN_KATA_SUPERVISOR = "tern" }
    local ok, err = pcall(function()
        local options = process_options(nil, worker_env)
        local last = ""
        tern.process.spawn({binary, "worker"}, {
            cwd = options.cwd,
            env = options.env,
            stderr = function(line: string)
                if line == "" then return end
                if line:sub(1, #WORKER_PREFIX) ~= WORKER_PREFIX then line = WORKER_PREFIX .. line end
                last = line
                tern.log.warn(line)
            end,
            exit = function(result: SpawnExit)
                exited(result.status, last, false)
            end,
        })
    end)
    if ok then
        running = true
        tern.log.warn("tern-kata: worker started (" .. binary .. ")")
        return FIRST_LOOK_MS
    end
    tern.log.warn("tern-kata: could not start the worker: " .. tostring(err))
    schedule_restart()
    return math.min(next_start - tern.now(), POLL_MS)
end

-- The worker named last has gone (or the rule no longer holds): a worker named next is logged again.
local function forget_held()
    if held_line == nil then return end
    held_line = nil
    pcall(tern.kv.set, KV_HELD, nil)
end

-- The answer of `tern-kata worker supervised`: status 0 and worker.toml's text when the supervision rule holds and no
-- worker runs, HELD and a line naming the worker when one does, status 1 when the rule does not hold. Any other status (a
-- timeout, a binary that cannot run) says nothing about the rule, so the state stays; a status that is neither a timeout
-- nor -1 (killed by a signal) is logged once per daemon: an older tern-kata binary exits 2 on `worker supervised`, and
-- then the worker never starts until the binary is updated. A question still out when the plugin reloads never reaches
-- this function: it ends as a `process_exit` event, which worker_ended does not take for the worker's end. Returns the delay
-- of the next look when it is not POLL_MS (`ask`).
local function answered(binary: string, result: ProcessResult): number?
    if result.status == HELD and not result.timed_out then
        -- worker.lock would refuse a second worker: start none, and look again next poll.
        local line = last_line(result.stdout)
        if line ~= held_line then
            held_line = line
            local ok, logged = pcall(tern.kv.get, KV_HELD)
            if not ok or logged ~= line then
                pcall(tern.kv.set, KV_HELD, line)
                tern.log.warn("tern-kata: " .. line)
            end
        end
        reset_backoff()
        questions.insert_next(chain, status_question())
        return nil
    end
    if result.status ~= 0 then
        if result.status == 1 and not result.timed_out then
            reset_backoff()
            started_text = nil
            forget_held()
            clear_summary()
        elseif not result.timed_out and result.status ~= -1 and not warned_status then
            warned_status = true
            tern.log.warn("tern-kata: `worker supervised` exited with status " .. result.status .. " (" .. last_line(result.stderr) .. "), so the worker is not started; the tern-kata binary is probably older than this plugin: run `tern-kata update`")
        end
        return nil
    end
    forget_held()
    clear_summary()
    local config = result.stdout
    if started_text ~= nil and config ~= started_text then
        reset_backoff()
        started_text = nil
    end
    return launch(binary, config)
end

function start()
    if chain.out then
        chain.again = true
        return
    end
    -- The state is known from the first look on, even when no worker answers it: tern.kv keeps the last copy, which a worker
    -- that ended since would otherwise leave showing in windows.
    if not state_known then show_worker() end
    local binary = find_binary()
    if binary == nil then
        clear_summary()
        readyquestion.missing(set_ready)
        if not running and not warned_missing then
            warned_missing = true
            tern.log.warn("tern-kata: not installed on the daemon's PATH or in a known folder, so a configured worker cannot be started; looking again every " .. POLL_MS // 1000 .. " s")
        end
        return arm(POLL_MS)
    end
    local first: questions.Question
    if running then
        first = status_question()
    else
        warned_missing = false
        first = {
            name = SUPERVISED,
            args = {"worker", "supervised"},
            timeout_ms = ASK_LIMIT_MS,
            on_fail = function(why: string)
                if questions.failed(question_log, SUPERVISED, why) then
                    tern.log.warn("tern-kata: could not ask whether the worker is supervised: " .. why)
                end
            end,
            on_answer = questions.answering(question_log, SUPERVISED, function(result: ProcessResult): number?
                return answered(binary, result)
            end),
        }
    end
    look_binary = binary
    local list = questions.due(first, extras, {running = running})
    local q = questions.begin(chain, list)
    local side = questions.begin_side(chain, list)
    if side ~= nil then run_side(side) end
    if q ~= nil then run(q) end
end

-- Tern reports a `tern.process.run` or `tern.process.spawn` child that ends after the VM that started
-- it is gone as a `process_exit` event in the new VM: the worker a reload or a Tern update in place left running, or a
-- `worker supervised` question that was out. The event always asks for a new look now. It is the worker's end only when
-- its pid is the one in the last held line (`worker <pid> ...`), which the poll logged in this load or an earlier one
-- (tern.kv keeps it): then its status and last stderr line are logged as `exited` would have, and the held line is
-- forgotten. Any other pid logs nothing, and start() asks nothing while a question is out or this load's own worker runs.
local function worker_ended(ev: any)
    local line = held_line
    if line == nil then
        local ok, logged = pcall(tern.kv.get, KV_HELD)
        if ok and type(logged) == "string" then line = logged end
    end
    local pid = line ~= nil and tonumber(line:match("^worker (%d+) ")) or nil
    if pid ~= nil and pid == ev.pid then
        local how = ev.timed_out and "timed out at the run limit" or "exited with status " .. ev.status
        tern.log.warn("tern-kata: worker " .. pid .. " " .. how .. " (" .. last_line(ev.stderr) .. "); starting a new one")
        -- The line may come from tern.kv alone (the reloaded VM's first poll has not answered), so forget_held sees it.
        held_line = line
        forget_held()
        drop_answer()
    end
    start()
end

-- The first look waits a moment so loading stays well inside the 2 s budget. A daemon restart or a plugin reload loads this
-- file again: it starts the worker, or leaves the one still running and starts one when that ends.
arm(500)

tern.on("process_exit", worker_ended)

-- Windows: Tern runs a Pane's command as `pwsh -c <command>`, which loads the user's PowerShell profile first. The Pane
-- commands this plugin starts (panecommands.luau) get `-NoProfile`; every other Pane, the user's shells included, starts as
-- it was. An agent started is noted by its block (startedagents.luau). A synchronous filter under a 50 ms budget: pure table work, and any error leaves the spawn as it is.
if windows then
    tern.on("spawn", function(spec: any): any?
        -- Pushed after the filter: sending the state is not the pane's 50 ms to wait for.
        if startedagents.spawned(started, spec) then tern.timer(1, push_agents) end
        return panecommands.withoutProfile(spec)
    end)
end

-- A chat Tern opens again (after a restart, or in a fork) runs the command that ran it. For an agent the Pane started that is
-- the whole wrapper line, prompt file included, so the rule (reopen.luau) hands back the line without its prompt word and
-- Tern adds the resume flag and the session. A synchronous filter under a 50 ms budget: string work only.
tern.on("reopen", function(ev: any): string?
    return reopen.command(ev)
end)

-- The context of each pane's newest host event is what the state push reaches windows by: a pane's folder, the end of a command,
-- and its title, which is all an agent chat pane sets. An agent's spinner sets the title many times a second, so a `title` handler
-- stores the context and resends an unchanged state at most once per pane every few seconds (statepush.luau `glance`).
-- The push only calls `open` on the context, so it is given a table with that one method. The closure keeps Tern's extern context
-- `cx` itself, until the pane's next event replaces it or the pane exits (`pane_exited` drops it).
local function pushCx(cx: EffectCx): statepush.Cx
    return { open = function(_self: statepush.Cx, url: string) cx:open(url) end }
end
tern.on("cwd", function(ev: CwdEvent, cx: EffectCx)
    event_cwd[ev.pane] = ev.path
    push:keep(ev.pane, pushCx(cx))
end)
tern.on("command_finished", function(ev: CommandFinishedEvent, cx: EffectCx)
    push:keep(ev.pane, pushCx(cx))
end)
tern.on("title", function(ev: TitleEvent, cx: EffectCx)
    push:glance(ev.pane, pushCx(cx))
end)
tern.on("pane_exited", function(ev: PaneExitedEvent)
    event_cwd[ev.pane] = nil
    push:drop(ev.pane)
    if startedagents.exited(started, ev.pane) then push_agents() end
end)
-- A window asks for the state when a Pane of this host takes focus there (statepull.luau). The answer goes back to the call, not
-- as a push: a `cx:open` from this hook reaches the window with no Pane of this host. An ask made while the push is held is
-- answered at its release (`ev:reply`); the window stops waiting after its time limit, and a reload of this half drops the ask.
-- A Tern before 0.9.61 has no `message` hook and `tern.on` raises for it.
pcall(tern.on :: any, "message", function(ev: any): any
    local data = ev.data
    if type(data) ~= "table" or data.op ~= "state" then return {} end
    push:ask(function(url: string?) ev:reply({ url = url }) end)
    return nil
end)
