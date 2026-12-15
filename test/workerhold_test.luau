--!strict

-- Tests of the hold words and the age text the worker widget and card share, outside Tern: `luau test/workerhold_test.luau`.

local workerhold = require("../workerhold")
local harness = require("./harness")

local test = harness.test

local NOW = 1_800_000_000

test("a hold code becomes words, and its sentence follows", function()
    assert(workerhold.words("agent_quota") == "Quota reached")
    assert(workerhold.words("agent_quota: out of tokens") == "Quota reached: out of tokens")
    assert(workerhold.words("something_new") == "something_new")
    assert(workerhold.words("something_new: detail") == "something_new: detail")
end)

test("a held run's age is in its largest whole unit", function()
    assert(workerhold.age(NOW - 59, NOW) == "<1m" and workerhold.age(NOW + 30, NOW) == "<1m")
    assert(workerhold.age(NOW - 60, NOW) == "1m" and workerhold.age(NOW - 3599, NOW) == "59m")
    assert(workerhold.age(NOW - 3600, NOW) == "1h" and workerhold.age(NOW - 86399, NOW) == "23h")
    assert(workerhold.age(NOW - 3 * 86400, NOW) == "3d" and workerhold.age(NOW - 7 * 86400, NOW) == "1w" and workerhold.age(NOW - 20 * 86400, NOW) == "2w")
end)

harness.finish()
