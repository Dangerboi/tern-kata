--!strict

-- The host half's team drive question: `tern-kata team drive` once per look, after the worker question, so teams and agent
-- cleanup move forward with no kata Pane open. It runs with no time limit (a child's start with a worktree can take minutes),
-- and it has the side slot of the host's questions (questions.luau), so one load of the host half never has two drives out. A plugin
-- reload can leave the earlier load's drive running beside the new one (Tern lets a started process run on); the drive's guarded
-- writes keep both safe. This file holds no Tern calls, so
-- `luau test/teamdrive_test.luau` tests it outside Tern.

local questions = require("./questions")

local teamdrive = {}

teamdrive.NAME = "team drive"

-- A binary older than this plugin reads `drive` as an Issue ref and exits 1 with this beginning.
local OLD_BINARY = "no team on drive"

-- Why the drive failed, "" when it did not. A drive that fails says why in one stderr line, its last.
function teamdrive.failure(result: any): string
    if result.timed_out then return "timed out" end
    if result.status == 0 then return "" end
    local line = questions.last_line(result.stderr or "")
    if line:sub(1, #OLD_BINARY) == OLD_BINARY then
        return line .. " (the tern-kata binary is older than this plugin: run `tern-kata update`)"
    end
    return questions.failure(result.status, result.stderr or "")
end

-- What a drive that succeeded has to say besides the agents it started, "" for nothing: a child that started but could not be
-- kept awake, for instance. `team drive` prints one "Started an agent on ... for its team." line for each start, then its note.
function teamdrive.note(result: any): string
    local lines: { string } = {}
    for line in (result.stdout or ""):gmatch("[^\r\n]+") do
        if line:match("^Started an agent on .+ for its team%.$") == nil then table.insert(lines, line) end
    end
    return table.concat(lines, " ")
end

local NOTE = "team drive note"

-- The environment variable through which every drive learns when this load of the host half began (Unix seconds): a drive retires
-- no agent in the minute after it, for Tern lists only some blocks while it restores them.
teamdrive.LOADED_ENV = "TERN_KATA_HOST_LOADED_AT"

-- The question for `log`, the failing-question memory of the host (questions.newLog); `warn` and `debug` write a line to Tern's
-- daemon log at that level; `loaded_at` is the Unix time of this load. A failure is logged once until its text changes or a
-- drive succeeds, and the next poll asks again; a succeeding drive's note is logged the same way. Every drive that succeeds writes a debug line, which Tern's default log filter
-- drops, so a log that keeps it shows when drives ran.
function teamdrive.question(log: questions.Log, warn: (string) -> (), debug: (string) -> (), loaded_at: number): questions.Question
    local function failed(why: string)
        if questions.failed(log, teamdrive.NAME, why) then
            warn("tern-kata: the team drive failed (" .. why .. "); trying again next poll")
        end
    end
    local function handle(result: any)
        local why = teamdrive.failure(result)
        if why == "" then
            questions.succeeded(log, teamdrive.NAME)
            local note = teamdrive.note(result)
            if note == "" then
                questions.succeeded(log, NOTE)
            elseif questions.failed(log, NOTE, note) then
                warn("tern-kata: " .. note)
            end
            debug("tern-kata: the team drive ran")
        else
            failed(why)
        end
    end
    return {
        name = teamdrive.NAME,
        args = {"team", "drive"},
        timeout_ms = nil,
        side = true,
        env = {[teamdrive.LOADED_ENV] = tostring(math.floor(loaded_at))},
        on_fail = failed,
        on_answer = function(result: any): number?
            handle(result)
            return nil
        end,
    }
end

return teamdrive
