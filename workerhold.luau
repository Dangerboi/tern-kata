--!strict

-- What the worker widget's tooltip and card (workerwidget.luau) and the mounted worker card (workercard.luau) say about a held run
-- in common, as plain data: no Tern call is made here, so the rules are tested by `luau test/workerhold_test.luau`.

local M = {}

-- The words for a hold code, the Lua twin of `HoldWords` in internal/cronjob/words.go; a code from a newer kata stays as it is.
local HOLD_WORDS: { [string]: string } = {
    agent_quota = "Quota reached",
    agent_login = "Login required",
    interrupted = "Interrupted",
    launch_unproven = "Launch not confirmed",
    no_receipt = "No receipt from the agent",
    group_unproven = "Process group not confirmed",
    invalid_prompt = "Invalid prompt",
    execution_error = "Execution error",
    admission_rejected = "Admission rejected",
    create_rejected = "Create rejected",
    execution_not_enabled = "Not allowed to run here",
    cron_permission_denied = "Not allowed to report runs",
    inputs_unavailable = "Inputs unavailable",
    invalid_inputs = "Invalid inputs",
    secret_unavailable = "Secret unavailable",
    occupant_changed = "Terminal changed",
    agent_lost = "Agent lost",
    no_result = "No result from the agent",
    no_activity = "No activity",
    agent_error = "Agent error",
    launch_ambiguous = "Launch ambiguous",
    needs_human = "Needs a person",
    ["needs-human"] = "Needs a person",
    timeout = "Timeout not confirmed",
    failed = "Failed",
    paused_passed_over = "Passed over while paused",
    unsupported_step = "Unsupported step",
    wake_uncertain = "Wake not confirmed",
    not_delivered = "Not delivered",
    agent_not_started = "Agent did not start",
    gate_closed = "Skip exit",
    unsupported = "Unsupported",
    overlap_skipped = "Overlap skipped",
    catchup_missed = "Catch-up missed",
    condition_skipped = "Condition skipped",
}

-- A hold as the worker reports it is its code, or its code and its sentence ("agent_quota: out of tokens"): the code
-- becomes words and the sentence follows it.
function M.words(reason: string): string
    local code, rest = reason:match("^([%w_%.%-]+): (.*)$")
    if code == nil then return HOLD_WORDS[reason] or reason end
    local words = HOLD_WORDS[code]
    if words == nil then return reason end
    return words .. ": " .. (rest :: string)
end

-- How long ago `since` was at `now` (Unix seconds), in the largest whole unit, with no space: "<1m", "12m", "3h", "2d", "1w". The widgets
-- redraw once a minute, so there are no seconds.
function M.age(since: number, now: number): string
    local seconds = math.max(0, now - since)
    if seconds < 60 then return "<1m" end
    if seconds < 3600 then return seconds // 60 .. "m" end
    if seconds < 86400 then return seconds // 3600 .. "h" end
    if seconds < 7 * 86400 then return seconds // 86400 .. "d" end
    return seconds // (7 * 86400) .. "w"
end

return M
