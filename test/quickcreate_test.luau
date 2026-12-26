--!strict

-- Tests of the quick-create modal's rules on plain data, outside Tern: `luau test/quickcreate_test.luau`.

local quickcreate = require("../quickcreate")
local focusproject = require("../focusproject")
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

test("a surface's selection starts the Body as a Markdown quote", function()
    eq(quickcreate.selectionBody({ kind = "agent", text = "one\n\ntwo\n", source = {} }), "> one\n> \n> two")
end)

test("a terminal's selection starts the Body as a fenced block, its first line's indentation kept", function()
    eq(quickcreate.selectionBody({ kind = "terminal", text = "\n  \n  error: x\r\nat y  \n\n" }), "```\n  error: x\nat y\n```")
end)

test("the fence is longer than any run of backticks in the text", function()
    eq(quickcreate.selectionBody({ kind = "terminal", text = "a ``` b ```` c" }), "`````\na ``` b ```` c\n`````")
    eq(quickcreate.selectionBody({ kind = "terminal", text = "a `b` c" }), "```\na `b` c\n```")
end)

test("nothing selected, or only blanks, starts no Body", function()
    eq(quickcreate.selectionBody(nil), nil)
    eq(quickcreate.selectionBody({ kind = "terminal", text = "" }), nil)
    eq(quickcreate.selectionBody({ kind = "terminal", text = " \n\t " }), nil)
end)

test("a selection over Tern's limit keeps its text and says it was cut", function()
    eq(quickcreate.selectionBody({ kind = "terminal", text = "abc", chars_clipped = true }), "```\nabc\n```\n\n(The selection was cut here.)")
    eq(quickcreate.selectionBody({ kind = "agent", text = "abc", source = {}, chars_clipped = true }), "> abc\n\n(The selection was cut here.)")
end)

test("only the focused pane is asked for its selection, and a failure there is no selection", function()
    local asked: { number } = {}
    local body = quickcreate.focusedBody(7, function(pane: number): quickcreate.Selection?
        table.insert(asked, pane)
        return nil
    end)
    eq(body, nil); eq(#asked, 1); eq(asked[1], 7)
    eq(quickcreate.focusedBody(nil, function(): quickcreate.Selection? error("asked without a pane") end), nil)
    eq(quickcreate.focusedBody(7, function(): quickcreate.Selection? error("the pane is closing") end), nil)
    eq(quickcreate.focusedBody(7, function(): quickcreate.Selection? return { kind = "agent", text = "x" } end), "```\nx\n```")
end)

test("picked diff lines are path and lines as inline code, and old-side lines are called removed", function()
    eq(quickcreate.linesBody({ path = "a/b.go", side = "new", from = 12, to = 20 }), "`a/b.go:12-20`")
    eq(quickcreate.linesBody({ path = "a/b.go", side = "new", from = 12, to = 12 }), "`a/b.go:12`")
    eq(quickcreate.linesBody({ path = "a/b.go", side = "old", from = 3, to = 5 }), "`a/b.go:3-5` (removed lines)")
    eq(quickcreate.linesBody({ path = "a/b.go", side = "old", from = 3, to = 3 }), "`a/b.go:3` (removed line)")
    eq(quickcreate.linesBody({ path = "a`b", side = "new", from = 1, to = 1 }), "`` a`b:1 ``")
end)

test("a folder with no Project keeps no text", function()
    eq(quickcreate.of({ kind = "unbound" }, "text").body, nil)
    eq(quickcreate.of({ kind = "project", project = "work" }, "text").body, "text")
end)

-- A snapshot that has read `folders`, each with its Project ("" for none).
local function read(folders: { [string]: string }): any
    local bound: { [string]: any } = {}
    local ready: { [string]: any } = {}
    for folder, project in folders do
        bound[folder] = { project = if project ~= "" then project else nil }
        ready[project] = { total = 0, issues = {}, onDaemon = true }
    end
    return { bindings = { status = "ok", folders = bound }, ready = ready }
end

test("diff lines go to the Project of the git block's folder when it lies in the repository, else of the repository", function()
    local state = read({ ["/r"] = "root", ["/r/sub"] = "sub", ["/r2"] = "other" })
    eq(focusproject.ofRepo(state, "/r/sub", "/r").project, "sub")
    eq(focusproject.ofRepo(state, "/r", "/r/").project, "root")
    eq(focusproject.ofRepo(state, "/r2", "/r").project, "root")
    eq(focusproject.ofRepo(state, nil, "/r").project, "root")
    eq(focusproject.ofRepo(state, "/r/unread", "/r").project, "root")
end)

test("Windows separators compare as the same folders", function()
    local state = read({ ["C:\\r\\sub"] = "sub", ["C:\\r"] = "root" })
    eq(focusproject.ofRepo(state, "C:\\r\\sub", "C:/r").project, "sub")
    eq(focusproject.ofRepo(state, "C:\\elsewhere", "C:/r").project, "root")
end)

test("text of a block that is no terminal is quoted, with or without a source", function()
    eq(quickcreate.selectionBody({ kind = "git", text = "one\ntwo" }), "> one\n> two")
end)

test("with neither the folder nor the repository read, the modal says to open a terminal in its top folder", function()
    local focus = focusproject.ofRepo(read({}), "/r/sub", "/r")
    eq(focus.kind, "unopened")
    eq(quickcreate.of(focus).message, "This repository's Project has not been read. Open a terminal in its top folder and try again after about ten seconds.")
    -- A terminal in a subfolder tells the host nothing of the repository's own Binding.
    eq(focusproject.ofRepo(read({ ["/r/sub"] = "sub" }), "/r", "/r").kind, "unopened")
end)

test("a folder whose Binding is read keeps its own Project while that Project's list is still to come", function()
    local state = read({ ["/r"] = "root", ["/r/sub"] = "sub" })
    state.ready["sub"] = nil
    eq(focusproject.ofRepo(state, "/r/sub", "/r").kind, "reading")
end)

test("before the host's first answer, diff lines are still reading as any folder is", function()
    eq(focusproject.ofRepo({} :: any, "/r", "/r").kind, "reading")
end)

harness.finish()
