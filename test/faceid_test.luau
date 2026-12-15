--!strict

-- Tests of the tab-face ids of a remote Pane, outside Tern: `luau test/faceid_test.luau`. The expected texts are host * 2^56 + the host's
-- own id, computed with exact integers.

local faceid = require("../faceid")
local harness = require("./harness")

local test = harness.test

local function has(ids: { string }, want: string)
    for _, id in ids do
        if id == want then return end
    end
    error("got " .. table.concat(ids, ", ") .. ", want " .. want, 2)
end

test("a local id is the face's own", function()
    local ids = faceid.of(42)
    if #ids ~= 1 or ids[1] ~= "42" then error("got " .. table.concat(ids, ", ")) end
end)

test("Tern before 0.9.57: host 1's id 0x0000167f00000003 packed as 0x001010167f000003", function()
    has(faceid.of(0x001010167f000003), "72082328754585603")
end)

test("Tern before 0.9.57: host 2 with bits 32-47 and 0-23 of the id set", function()
    has(faceid.of(4538935492201967), "144153967346830831")
end)

test("Tern 0.9.57: the logged sample 2^56 + 4, host 1 and id 4, packed as 4573968371548164", function()
    has(faceid.of(4573968371548164), "72057594037927940")
end)

-- Not observed: the layout of host 3 and the id's bits 32-55 is inferred from the 0.9.57 binary; only the sample above was logged.
test("Tern 0.9.57, layout inferred from the binary: host 3 with bits 32-55 and 0-19 of the id set", function()
    has(faceid.of(4715956859310644), "221296875666412084")
end)

harness.finish()
