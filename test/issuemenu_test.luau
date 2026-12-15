--!strict

-- Tests of the Issue actions menu's rows and what each choice does, on plain data, outside Tern: `luau test/issuemenu_test.luau`.

local issuemenu = require("../issuemenu")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

test("the menu is headed by the Issue's ref and has the six rows in order", function()
    local model = issuemenu.of("smoke", "a1b2")
    eq(model.ref, "smoke#a1b2")
    local labels: { string } = {}
    for _, row in model.rows do table.insert(labels, row.label) end
    eq(table.concat(labels, "|"), "Open in Kata Pane|Comment…|Claim|Close as done…|Copy ref|Copy link")
    for _, row in model.rows do assert(row.disabled ~= true and row.id ~= "") end
end)

test("the Pane rows send their act with the project/id reference", function()
    local want: { [string]: string } = { open = "select-issue", comment = "comment-issue", claim = "claim-issue", close = "close-issue" }
    for id, act in want do
        local choice = issuemenu.choose(id, "smoke", "a1b2")
        assert(choice ~= nil)
        eq(choice.act, act); eq(choice.value, "smoke/a1b2"); eq(choice.copy, nil)
    end
end)

test("the Copy rows copy in the window and send nothing to the Pane", function()
    local ref = issuemenu.choose("copy-ref", "smoke", "a1b2")
    assert(ref ~= nil)
    eq(ref.copy, "smoke#a1b2"); eq(ref.act, nil)
    local link = issuemenu.choose("copy-link", "smoke", "a1b2")
    assert(link ~= nil)
    eq(link.copy, "kata://smoke/a1b2"); eq(link.act, nil)
end)

test("a cancel or an unknown row chooses nothing", function()
    eq(issuemenu.choose("", "smoke", "a1b2"), nil)
    eq(issuemenu.choose("nope", "smoke", "a1b2"), nil)
end)

harness.finish()
