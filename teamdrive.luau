--!strict

-- The host half's team drive question: `tern-kata team drive` once per look, after the worker question, so teams and agent
-- cleanup move forward with no kata Pane open. It runs with no time limit (a child's start with a worktree can take minutes),
-- and being a question of the chain it is never out beside another. This file holds no Tern calls, so
-- `luau test/teamdrive_test.luau` tests it outside Tern.

local questions = require("./questions")

local teamdrive = {}

teamdrive.NAME = "team drive"

-- A binary older than this plugin reads `drive` as an Issue ref and exits 1 with this beginning.
local OLD_BINARY = "no team on drive"

local function last_line(text: string): string
    local line = ""
    for l in text:gmatch("[^\r\n]+") do line = l end
    return line
end

-- Why the drive failed, "" when it did not. A drive that fails says why in one stderr line, its last.
function teamdrive.failure(result: any): string
    if result.timed_out then return "timed out" end
    if result.status == 0 then return "" end
    local line = last_line(result.stderr or "")
    if line:sub(1, #OLD_BINARY) == OLD_BINARY then
        return line .. " (the tern-kata binary is older than this plugin: run `tern-kata update`)"
    end
    return "status " .. result.status .. ": " .. line
end

-- The question for `log`, the failing-question memory of the host (questions.newLog); `warn` writes a line to Tern's daemon log.
-- A failure is logged once until its text changes or a drive succeeds, and the next poll asks again.
function teamdrive.question(log: questions.Log, warn: (string) -> ()): questions.Question
    local function failed(why: string)
        if questions.failed(log, teamdrive.NAME, why) then
            warn("tern-kata: the team drive failed (" .. why .. "); trying again next poll")
        end
    end
    local function handle(result: any)
        local why = teamdrive.failure(result)
        if why == "" then
            questions.succeeded(log, teamdrive.NAME)
        else
            failed(why)
        end
    end
    return {
        name = teamdrive.NAME,
        args = {"team", "drive"},
        timeout_ms = nil,
        on_fail = failed,
        on_answer = function(result: any): number?
            handle(result)
            return nil
        end,
        -- The worker ended while the drive was out, which drops its answer; the drive's own failure is not the worker's to hide.
        on_dropped = handle,
    }
end

return teamdrive
