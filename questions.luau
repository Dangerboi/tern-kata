--!strict

-- The host half's question chain, as plain data: which questions one look runs, the rule that only one is out at a time and
-- when the next look comes, and the log-once rule for a failing question. host.luau runs the processes; this file holds no
-- Tern calls, so `luau test/questions_test.luau` tests it outside Tern.
--
-- A look runs the worker question first (`worker supervised`, or `worker status --json` while a worker runs), then each
-- question of the host's `extras` list whose `when` holds, in list order. Adding a question is one `table.insert` into that list.
-- A question marked `side` (the team drive, which has no time limit) is not in that order: it has a slot of its own beside the
-- chain, so at most one chain question and one side question are out at once, and a long one never delays the worker's look.

local questions = {}

export type Question = {
    name: string,
    -- The arguments after the tern-kata binary.
    args: { string },
    -- Asked when the question is run (after its `when` held): the arguments of this look, for a question about what changes
    -- between looks. nil: `args`.
    args_now: (() -> { string })?,
    -- The longest the process may run, in ms; nil is no limit.
    timeout_ms: number?,
    -- Whether this look runs the question; nil is always.
    when: ((ctx: any) -> boolean)?,
    -- Handles the answer (a ProcessResult) and returns the delay of the next look when it is not the poll interval.
    on_answer: (result: any) -> number?,
    -- Called with the error text when the process could not start.
    on_fail: ((why: string) -> ())?,
    -- Called with the answer when it is dropped as stale (`arrived` false), for a question whose result is worth keeping apart
    -- from what changed under it.
    on_dropped: ((result: any) -> ())?,
    -- Runs in the side slot: started with the look, beside the chain's question, one at a time, and never dropped as stale.
    side: boolean?,
    -- Environment variables the process gets besides the PATH.
    env: { [string]: string }?,
}

export type Chain = {
    poll_ms: number,
    -- A question of the look is out; it is the only one of the look.
    out: boolean,
    -- The side question is out; no other starts until it answers.
    side_out: boolean,
    -- What the question asked about changed while it was out: its answer and the rest of the look are dropped.
    stale: boolean,
    -- A look was asked for while one ran: the next look comes at once.
    again: boolean,
    -- The questions of this look not yet asked.
    queue: { Question },
    -- The shortest delay an answer of this look asked for.
    delay: number?,
}

export type Step = {
    -- The question to ask now (the chain marks it out), or nil when the look is over.
    next: Question?,
    -- When the look is over: the delay of the next look.
    delay_ms: number,
}

function questions.newChain(poll_ms: number): Chain
    return {poll_ms = poll_ms, out = false, side_out = false, stale = false, again = false, queue = {}, delay = nil}
end

-- The questions this look runs: `first`, then each of `extras` whose `when` holds.
function questions.due(first: Question, extras: { Question }, ctx: any): { Question }
    local list = {first}
    for _, q in extras do
        if q.when == nil or q.when(ctx) then table.insert(list, q) end
    end
    return list
end

local function take(chain: Chain): Question?
    local q = table.remove(chain.queue, 1)
    chain.out = q ~= nil
    return q
end

-- Starts a look. While a question is out nothing starts: the look is remembered (`again`) and nil returned.
function questions.begin(chain: Chain, list: { Question }): Question?
    if chain.out then
        chain.again = true
        return nil
    end
    chain.queue = {}
    for _, q in list do
        if not q.side then table.insert(chain.queue, q) end
    end
    chain.delay = nil
    return take(chain)
end

-- The side question of this look to start now (the chain marks its slot out), or nil when none is due or one is out.
function questions.begin_side(chain: Chain, list: { Question }): Question?
    if chain.side_out then return nil end
    for _, q in list do
        if q.side then
            chain.side_out = true
            return q
        end
    end
    return nil
end

-- The side question answered, or could not start: the slot is free.
function questions.side_done(chain: Chain)
    chain.side_out = false
end

-- A question's answer arrived. False when it is stale: the rest of the look is dropped and the next look comes at once.
function questions.arrived(chain: Chain): boolean
    chain.out = false
    if chain.stale then
        chain.stale = false
        chain.again = false
        chain.queue = {}
        return false
    end
    return true
end

-- Puts a follow-up question ahead of the rest of the look.
function questions.insert_next(chain: Chain, q: Question)
    table.insert(chain.queue, 1, q)
end

-- After an answer was handled (or its question could not start): `delay` is what the answer asked for. Returns the next
-- question, or when the look is over the delay of the next look: at once when a look was asked for meanwhile.
function questions.advance(chain: Chain, delay: number?): Step
    chain.out = false
    if delay ~= nil and (chain.delay == nil or delay < chain.delay) then chain.delay = delay end
    local q = take(chain)
    if q ~= nil then return {next = q, delay_ms = 0} end
    local asked = chain.again
    chain.again = false
    return {next = nil, delay_ms = if asked then 1 else chain.delay or chain.poll_ms}
end

-- What changed under the question that is out: its answer is dropped.
function questions.drop(chain: Chain)
    if chain.out then chain.stale = true end
end

-- The arguments after the binary for this look: `args_now` when the question has one, else `args`. A question whose `args_now`
-- raises gets nil and the error text, as a process that could not start does.
function questions.command_args(q: Question): ({ string }?, string?)
    if q.args_now == nil then return q.args, nil end
    local ok, args = pcall(q.args_now :: () -> { string })
    if not ok then return nil, tostring(args) end
    return args, nil
end

-- Tells `q` it could not start, with `why`; an error raised by its `on_fail` comes back as text, for the host to log, instead of
-- leaving the chain waiting for an answer that never comes.
function questions.report_failure(q: Question, why: string): string?
    if q.on_fail == nil then return nil end
    local ok, err = (pcall :: any)(q.on_fail, why)
    if ok then return nil end
    return tostring(err)
end

export type Log = { [string]: string }

function questions.newLog(): Log
    return {}
end

-- Whether to log this failure: the first of a question, or one whose message differs from the last logged.
function questions.failed(log: Log, name: string, message: string): boolean
    if log[name] == message then return false end
    log[name] = message
    return true
end

-- The question succeeded (or its subject is gone): its next failure is logged again.
function questions.succeeded(log: Log, name: string)
    log[name] = nil
end

-- The last line of a process's output that is more than whitespace, "" when there is none.
function questions.last_line(text: string): string
    local line = ""
    for l in text:gmatch("[^\r\n]+") do
        if l:match("%S") then line = l end
    end
    return line
end

-- What Tern's status -1 stands for (its time limit's kill included). Said as Tern's meaning, since a stderr line beside it may
-- be an earlier warning and not the cause.
local KILLED = "Tern's status for a process a signal ended"

-- For a log line that already names `status`: what the process printed last on stderr, or that it printed nothing; for -1
-- also what that status stands for.
function questions.printed(status: number, stderr: string): string
    local line = questions.last_line(stderr)
    local said = if line ~= "" then line else "it printed no reason"
    return if status == -1 then KILLED .. "; " .. said else said
end

-- Why a process failed: its status (for -1 with what it stands for) and its last stderr line, or that it printed none.
function questions.failure(status: number, stderr: string): string
    local named = "status " .. status .. if status == -1 then " (" .. KILLED .. ")" else ""
    local line = questions.last_line(stderr)
    return if line ~= "" then named .. ": " .. line else named .. ", and it printed no reason"
end

-- `on_answer` for the question `name` of `log`: the process started and answered, so a start failure logged earlier is over and its next
-- occurrence is logged again; the answer itself is handled by `handle`.
function questions.answering(log: Log, name: string, handle: (result: any) -> number?): (result: any) -> number?
    return function(result: any): number?
        questions.succeeded(log, name)
        return handle(result)
    end
end

return questions
