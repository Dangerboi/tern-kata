--!strict

-- Tests of the rule that reads an Issue reference (a kata link, or what is typed), outside Tern: `luau test/issueref_test.luau`.

local issueref = require("../issueref")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function typed(text: string, bound: string?): string
    local project, id, why = issueref.typed(text, bound)
    if project == nil then return "refused: " .. tostring(why) end
    return project .. "/" .. tostring(id)
end

test("a kata link names its Project and Issue", function()
    local project, id = issueref.link("kata://smoke/ab12")
    eq(project, "smoke")
    eq(id, "ab12")
    project, id = issueref.link("https://kata.invalid/smoke/ab12")
    eq(project, "smoke")
    eq(id, "ab12")
end)

test("any other URL, and encoded or ambiguous segments, are declined", function()
    eq(issueref.link("https://example.com/smoke/ab12"), nil)
    eq(issueref.link("kata://smoke/ab%2F12"), nil)
    eq(issueref.link("kata://sm%6Fke/ab12"), nil)
    eq(issueref.link("kata://smoke/ab12/extra"), nil)
    eq(issueref.link("kata://a\\b/ab12"), nil)
end)

test("typed project#id, link forms and a bare id", function()
    eq(typed("smoke#ab12", nil), "smoke/ab12")
    eq(typed("smoke#ab12", "other"), "smoke/ab12")
    eq(typed("  kata://smoke/ab12 ", nil), "smoke/ab12")
    eq(typed("https://kata.invalid/smoke/ab12", "other"), "smoke/ab12")
    eq(typed("ab12", "smoke"), "smoke/ab12")
end)

test("a bare id with no focused Project is refused with a reason", function()
    eq(typed("ab12", nil), "refused: A bare id needs a folder bound to a Project: type project#id instead.")
end)

test("what the link rule refuses stays refused when typed", function()
    for _, text in { "", "   ", "smoke#", "#ab12", "a#b#c", "smoke/ab12", "smoke#ab%2F", "https://example.com/a/b", "kata://smoke", "two words", "smoke#a b" } do
        local project = issueref.typed(text, "smoke")
        eq(project, nil)
    end
end)

test("the picker lists the focused Project's ready Issues, then a row to type a reference", function()
    local focus = { kind = "project", project = "smoke", issues = { { id = "ab12", title = "One" }, { id = "cd34", title = "Two" } } }
    local items = issueref.items(focus :: any)
    eq(#items, 3)
    eq(items[1].label, "ab12  One")
    eq(items[1].project, "smoke")
    eq(items[1].id, "ab12")
    eq(items[2].id, "cd34")
    eq(items[3].typed, true)
end)

test("a folder with no Project data offers only the typed row", function()
    for _, kind in { "none", "reading", "unbound", "error", "unreadable", "outdated", "missing" } do
        local items = issueref.items({ kind = kind, project = nil, issues = {} } :: any)
        eq(#items, 1)
        eq(items[1].typed, true)
    end
end)

test("a bare id with no Project says why: still reading, unreadable, an older binary, no binary; and only a folder with none says it needs one", function()
    local function why(kind: string?): string
        local project, _, reason = issueref.typed("ab12", nil, kind)
        eq(project, nil)
        return reason :: string
    end
    assert(why("reading"):find("still reading", 1, true), why("reading"))
    assert(why("unreadable"):find("cannot be read", 1, true), why("unreadable"))
    assert(why("outdated"):find("older than the plugin", 1, true), why("outdated"))
    assert(why("missing"):find("not installed", 1, true), why("missing"))
    for _, kind in { "unbound", "none", "error" } do
        eq(why(kind), "A bare id needs a folder bound to a Project: type project#id instead.")
    end
    eq(why(nil), "A bare id needs a folder bound to a Project: type project#id instead.")
    local project, id = issueref.typed("smoke#ab12", nil, "reading")
    eq(project, "smoke"); eq(id, "ab12")
end)

harness.finish()
