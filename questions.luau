--!strict

-- The host half's question chain, as plain data: which questions one look runs, the rule that only one is out at a time and
-- when the next look comes, and the log-once rule for a failing question. host.luau runs the processes; this file holds no
-- Tern calls, so `luau test/questions_test.luau` tests it outside Tern.
--
-- A look runs the worker question first (`worker supervised`, or `worker status --json` while a worker runs), then each
-- question of the host's `extras` list whose `when` holds, in list order. Adding a question is one `table.insert` into that list.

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
}

export type Chain = {
    poll_ms: number,
    -- A question is out; it is the only one.
    out: boolean,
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
    return {poll_ms = poll_ms, out = false, stale = false, again = false, queue = {}, delay = nil}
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
    chain.queue = table.clone(list)
    chain.delay = nil
    return take(chain)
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

return questions
