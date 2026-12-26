--!strict

-- Tests of the tab-face ids of a remote Pane, outside Tern: `luau test/faceid_test.luau`. The expected texts are host * 2^56 + the host's
-- own id, computed with exact integers.

local faceid = require("../faceid")
local harness = require("./harness")

local test = harness.test

local function is(pane: number, want: string)
    local id = faceid.of(pane)
    if id ~= want then error("got " .. id .. ", want " .. want, 2) end
end

test("a local id is the face's own", function()
    is(42, "42")
end)

test("the logged sample 2^56 + 4, host 1 and id 4, packed as 4573968371548164", function()
    is(4573968371548164, "72057594037927940")
end)

test("host 3 with bits 32-55 and 0-19 of the id set", function()
    is(4715956859310644, "221296875666412084")
end)

harness.finish()
