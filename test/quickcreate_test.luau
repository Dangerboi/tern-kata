--!strict

-- Tests of the quick-create modal's rules on plain data, outside Tern: `luau test/quickcreate_test.luau`.

local quickcreate = require("../quickcreate")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function same(got: { string }, want: { string })
    if table.concat(got, "|") ~= table.concat(want, "|") then error("got [" .. table.concat(got, "|") .. "], want [" .. table.concat(want, "|") .. "]", 2) end
end

local function form(over: { [string]: any }?): quickcreate.Form
    local f: any = { title = "Water the plants", priority = 1, labels = "", body = "", claim = false }
    if over ~= nil then for key, value in over do f[key] = value end end
    return f
end

test("a comma-separated word becomes a chip, trimmed, with the empty ones dropped", function()
    same(quickcreate.chips("home, garden ,, ,x"), { "home", "garden", "x" })
    same(quickcreate.chips("  "), {})
    same(quickcreate.chips(""), {})
end)

test("a chip keeps the spaces inside it and a trailing comma starts no empty one", function()
    same(quickcreate.chips("home lab,"), { "home lab" })
end)

test("a blank title is refused with the reason for the foot", function()
    eq(quickcreate.refusal(form({ title = "" })), "Enter a title to create the Issue.")
    eq(quickcreate.refusal(form({ title = " \t " })), "Enter a title to create the Issue.")
    eq(quickcreate.refusal(form()), nil)
end)

test("the request carries the Project, the trimmed fields, the chips, the claim and the key", function()
    local request = quickcreate.request(form({ title = "  Water  ", priority = 3, labels = "a, b", body = "text", claim = true }), "infra", "k-1")
    eq(request.project, "infra"); eq(request.title, "Water"); eq(request.priority, 1)
    same(request.labels, { "a", "b" }); eq(request.body, "text"); eq(request.claim, true); eq(request.key, "k-1")
end)

test("the priority choice is none and P0 to P4: none sends no priority", function()
    eq(quickcreate.request(form({ priority = 1 }), "p", "k").priority, nil)
    eq(quickcreate.request(form({ priority = 2 }), "p", "k").priority, 0)
    eq(quickcreate.request(form({ priority = 6 }), "p", "k").priority, 4)
    eq(#quickcreate.PRIORITIES, 6)
end)

test("the form travels from the bundle as one string and back", function()
    local sent = quickcreate.encode(form({ title = "a\31b", priority = 4, labels = "x,y", body = "l1\nl2", claim = true }))
    local back = quickcreate.decode(sent)
    eq(back ~= nil, true)
    local f = back :: quickcreate.Form
    eq(f.title, "ab"); eq(f.priority, 4); eq(f.labels, "x,y"); eq(f.body, "l1\nl2"); eq(f.claim, true)
    eq(quickcreate.decode("not a form"), nil)
end)

test("the key is made when the modal opens, and stays for an identical resend", function()
    local made = 0
    local function mint(): string made += 1; return "k" .. made end
    local keyer = quickcreate.newKeyer(mint)
    eq(made, 1)
    local request = quickcreate.request(form(), "work", "")
    eq(quickcreate.keyFor(keyer, request, mint), "k1")
    eq(quickcreate.keyFor(keyer, request, mint), "k1")
    eq(made, 1)
end)

test("the key is made again when the payload changes, as the Pane's cards do", function()
    local made = 0
    local function mint(): string made += 1; return "k" .. made end
    local keyer = quickcreate.newKeyer(mint)
    eq(quickcreate.keyFor(keyer, quickcreate.request(form(), "work", ""), mint), "k1")
    eq(quickcreate.keyFor(keyer, quickcreate.request(form({ title = "Other" }), "work", ""), mint), "k2")
    eq(quickcreate.keyFor(keyer, quickcreate.request(form({ title = "Other", claim = true }), "work", ""), mint), "k3")
    eq(quickcreate.keyFor(keyer, quickcreate.request(form({ title = "Other", claim = true }), "work", ""), mint), "k3")
end)

test("a bound folder opens the form for its Project", function()
    local model = quickcreate.of({ kind = "project", project = "work" })
    eq(model.project, "work"); eq(model.message, nil)
end)

test("every folder without a Project says so and offers the kata Pane", function()
    for _, kind in { "unbound", "none", "reading", "error", "unreadable", "outdated", "missing" } do
        local model = quickcreate.of({ kind = kind, err = "boom" })
        eq(model.project, nil); eq(model.message ~= nil and model.message ~= "", true)
    end
    eq(quickcreate.of({ kind = "unbound" }).message, "This folder has no kata Project.")
    eq(quickcreate.of({ kind = "error", err = "boom" }).message, "Cannot read this folder's Binding: boom")
end)

harness.finish()
