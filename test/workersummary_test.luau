--!strict

-- Tests of the worker summary the host half keeps for the worker widget, on plain data, outside Tern: `luau test/workersummary_test.luau`.
-- The sample is what `tern-kata worker status --json` prints: Go field names, a zero EndedAt for a run that has not ended and a real one for a held run, as the worker's outcome stamps it.

local workersummary = require("../workersummary")
local harness = require("./harness")

local test = harness.test

local ZERO = "0001-01-01T00:00:00Z"

local function run(job: string, issue: string, state: string, held: boolean, hold: string?, ended: string?): { [string]: any }
    return { Job = job, Issue = issue, State = state, Held = held, Hold = hold or "", EndedAt = ended or ZERO }
end

local sample = {
    Executor = "build-box",
    PID = 4242,
    Projects = {
        { Name = "a", Capacity = 3, InUse = 1, Admitting = true },
        { Name = "b", Capacity = 2, InUse = 2, Admitting = true },
    },
    Runs = {
        run("review", "kata-a#12", "held: agent_login", true, "agent_login", "2026-11-12T09:30:00Z"),
        run("build", "kata-a#13", "running", false),
        run("sweep", "kata-b#4", "resuming", false),
        run("old", "kata-a#9", "succeeded", false, nil, "2026-11-12T08:00:00Z"),
        run("triage", "kata-b#7", "held: interrupted", true, "interrupted", "2026-11-12T09:31:00Z"),
    },
}

test("a status becomes the executor, the pid and the slot sums", function()
    local got = workersummary.of(sample)
    assert(got ~= nil)
    assert(got.executor == "build-box" and got.pid == 4242, got.executor)
    assert(got.capacity == 5 and got.inUse == 3, got.capacity .. "/" .. got.inUse)
end)

test("runs that ended and held runs are not running", function()
    local got = workersummary.of(sample)
    assert(got ~= nil and got.running == 2, tostring(got and got.running))
end)

test("held runs keep the worker's order with their Issue and reason", function()
    local got = workersummary.of(sample)
    assert(got ~= nil and #got.held == 2)
    assert(got.held[1].ref == "kata-a#12" and got.held[1].reason == "agent_login")
    assert(got.held[2].ref == "kata-b#7" and got.held[2].reason == "interrupted")
end)

test("a worker with no Projects and no runs has zeros and no held runs", function()
    local got = workersummary.of({ Executor = "m", PID = 1 })
    assert(got ~= nil and got.running == 0 and got.capacity == 0 and got.inUse == 0 and #got.held == 0)
end)

test("something that names no worker has no summary", function()
    assert(workersummary.of(nil) == nil)
    assert(workersummary.of("text") == nil)
    assert(workersummary.of({ Executor = "m" }) == nil)
end)

test("a held reason is the worker's HoldLine, or the hold code from a binary that has none", function()
    local runs: { any } = {
        { Issue = "k#1", Job = "j", Held = true, Hold = "secret_unavailable", HoldLine = "secret_unavailable: no token", EndedAt = ZERO },
        { Issue = "k#2", Job = "j", Held = true, Hold = "interrupted", EndedAt = ZERO },
    }
    local got = workersummary.of({ PID = 1, Runs = runs })
    assert(got ~= nil and #got.held == 2)
    assert(got.held[1].reason == "secret_unavailable: no token", got.held[1].reason)
    assert(got.held[2].reason == "interrupted", got.held[2].reason)
end)

test("a Projects entry that is not a table is skipped", function()
    local got = workersummary.of({ PID = 1, Projects = ({ "text", 7, { Capacity = 2, InUse = 1 } } :: { any }) })
    assert(got ~= nil and got.capacity == 2 and got.inUse == 1)
end)

test("a held run carries its uid, job, held time and the verbs the worker would take; a binary without them gives none", function()
    local runs: { any } = {
        { UID = "01RUNA", Job = "review", Issue = "k#1", IssueTitle = "Review PRs", Held = true, Hold = "interrupted", Resumable = true, Abandonable = true, EndedAt = "2026-11-18T09:00:00.123456789+01:00" },
        { UID = "01RUNB", Issue = "k#2", Held = true, Hold = "agent_login", Resumable = false, Abandonable = true, EndedAt = ZERO },
        { Issue = "k#3", Held = true, Hold = "interrupted" },
    }
    local got = workersummary.of({ PID = 1, Runs = runs })
    assert(got ~= nil and #got.held == 3)
    local a, b, c = got.held[1], got.held[2], got.held[3]
    assert(a.uid == "01RUNA" and a.job == "review" and a.title == "Review PRs" and a.resumable and a.abandonable and a.heldAt == workersummary.epoch("2026-11-18T08:00:00Z"))
    assert(b.title == "")
    assert(b.uid == "01RUNB" and b.job == "" and not b.resumable and b.abandonable and b.heldAt == nil)
    assert(c.uid == "" and not c.resumable and not c.abandonable and c.heldAt == nil)
end)

test("epoch reads the RFC 3339 stamps Go writes, in any zone, and nothing else", function()
    assert(workersummary.epoch("1970-01-01T00:00:00Z") == 0)
    assert(workersummary.epoch("2000-03-01T00:00:00Z") == 951868800)
    assert(workersummary.epoch("2026-11-18T08:00:00Z") == 1794988800)
    assert(workersummary.epoch("2026-11-18T09:00:00+01:00") == 1794988800)
    assert(workersummary.epoch("2026-11-17T22:30:00.5-09:30") == 1794988800)
    assert(workersummary.epoch("2024-02-29T12:00:00Z") == 1709208000)
    for _, bad in {"", ZERO, "2026-11-18", "2026-11-18T08:00:00", "2026-11-18T08:00:00+0100", "yesterday"} do
        assert(workersummary.epoch(bad) == nil, bad)
    end
end)

test("the jobs with a spend limit are listed in the worker's order with each window; a job of two Projects is marked", function()
    local day = { Condition = "spend_per_day", Per = "day", Limit = 2.5, Spent = 1.2, Since = "2026-11-18T00:00:00Z", Unreported = 0 }
    local week = { Condition = "spend_per_week", Per = "week", Limit = 10, Spent = 10.5, Since = "2026-11-16T00:00:00Z", Unreported = 2 }
    local projects: { any } = {
        { Name = "a", Spent = { { UID = "01J1", Name = "sweep", Windows = { day, week } }, { UID = "01J2", Name = "build", Windows = { day } } } },
        { Name = "b", Spent = { { UID = "01J3", Name = "sweep", Windows = { week } } } },
    }
    local got = workersummary.of({ PID = 1, Projects = projects })
    assert(got ~= nil and #got.spend == 3, "three jobs")
    local a, b, c = got.spend[1], got.spend[2], got.spend[3]
    assert(a.uid == "01J1" and a.job == "sweep" and a.project == "a" and a.shared and #a.windows == 2)
    assert(a.windows[1].per == "day" and a.windows[1].limit == 2.5 and a.windows[1].spent == 1.2 and a.windows[1].unreported == 0)
    assert(a.windows[2].per == "week" and a.windows[2].unreported == 2)
    assert(b.job == "build" and not b.shared)
    assert(c.project == "b" and c.shared)
end)

test("no job with a spend limit, a null list and a binary without spend all give no spend", function()
    for _, projects in { { { Name = "a" } }, { { Name = "a", Spent = {} } }, { { Name = "a", Spent = "null" } }, { { Name = "a", Spent = { { Name = "j" } } } } } :: { any } do
        local got = workersummary.of({ PID = 1, Projects = projects })
        assert(got ~= nil and #got.spend == 0)
    end
end)

harness.finish()
