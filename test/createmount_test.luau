--!strict

-- Tests of the quick-create modal mount on a fake controller, outside Tern: `luau test/createmount_test.luau`.

local createmount = require("../createmount")
local quickcreate = require("../quickcreate")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

-- The fake Tern: whether a modal is live (false once Tern dismissed it, said or not), and whether it refuses the next opening.
type Tern = { live: boolean, refuse: boolean }

local function setup()
    local calls: { string } = {}
    local models: { quickcreate.Model } = {}
    local sent: { quickcreate.Request } = {}
    local opened = 0
    local made = 0
    local tern: Tern = { live = false, refuse = false }
    local controller: any = {
        open = function(_, id: string, model: quickcreate.Model, fresh: (() -> quickcreate.Model)?): string?
            if not tern.live and fresh ~= nil then model = fresh() end
            table.insert(calls, "open " .. id); table.insert(models, model)
            if tern.refuse then return nil end
            if tern.live then return "updated" end
            tern.live = true
            return "mounted"
        end,
        close = function(_, id: string) table.insert(calls, "close " .. id); tern.live = false end,
    }
    local create = createmount.new(controller,
        function(): string made += 1; return "k" .. made end,
        function(_, request: quickcreate.Request) table.insert(sent, request) end,
        function() opened += 1 end)
    return create, calls, models, sent, function(): number return opened end, tern
end

local function submit(create: createmount.Create, over: { [string]: any }?)
    local form: any = { title = "Water", priority = 3, labels = "a, b", body = "", claim = true }
    if over ~= nil then for key, value in over do form[key] = value end end
    ;(create.def.event :: any)({ ev = "create", value = quickcreate.encode(form) }, {})
end

test("it is an on-demand mount in the modal slot", function()
    local create = setup()
    eq(create.def.slot, "overlay.modal"); eq(create.def.ui, "create"); eq(create.def.on_demand, true)
end)

test("a bound folder opens the form for its Project", function()
    local create, calls, models = setup()
    create.open({ kind = "project", project = "work" })
    eq(calls[1], "open create"); eq(models[1].project, "work")
end)

test("Create sends the request with the key made at opening and closes the modal", function()
    local create, calls, _, sent = setup()
    create.open({ kind = "project", project = "work" })
    submit(create)
    eq(#sent, 1); eq(sent[1].project, "work"); eq(sent[1].title, "Water"); eq(sent[1].priority, 1)
    eq(sent[1].claim, true); eq(sent[1].key, "k1"); eq(#sent[1].labels, 2)
    eq(calls[2], "close create")
end)

test("a blank title is refused in the foot and sends nothing", function()
    local create, calls, models, sent = setup()
    create.open({ kind = "project", project = "work" })
    submit(create, { title = "  " })
    eq(#sent, 0); eq(#calls, 2); eq(calls[2], "open create")
    eq(models[2].error, "Enter a title to create the Issue.")
end)

test("a refusal does not spend the key: the corrected form goes out with the key the modal opened with", function()
    local create, _, _, sent = setup()
    create.open({ kind = "project", project = "work" })
    submit(create, { title = "" })
    submit(create)
    eq(sent[1].key, "k1")
end)

test("a second Create after the modal went sends nothing more", function()
    local create, _, _, sent = setup()
    create.open({ kind = "project", project = "work" })
    submit(create)
    submit(create)
    eq(#sent, 1)
end)

test("opening again while open focuses the open one: same Project, no new key, no second Issue", function()
    local create, calls, models, sent = setup()
    create.open({ kind = "project", project = "work" })
    create.open({ kind = "project", project = "other" })
    eq(models[2].project, "work"); eq(models[2].again, 1); eq(calls[2], "open create")
    submit(create)
    eq(#sent, 1); eq(sent[1].project, "work"); eq(sent[1].key, "k1")
end)

test("a folder with no Project shows its message and sends nothing for Create", function()
    local create, _, models, sent = setup()
    create.open({ kind = "unbound" })
    eq(models[1].project, nil); eq(models[1].message, "This folder has no kata Project.")
    submit(create)
    eq(#sent, 0)
end)

test("Open kata Pane closes the modal and opens the Pane", function()
    local create, calls, _, sent, opened = setup()
    create.open({ kind = "unbound" })
    ;(create.def.event :: any)({ ev = "open-pane", value = "" }, {})
    eq(calls[2], "close create"); eq(opened(), 1); eq(#sent, 0)
end)

test("Cancel closes the modal and sends nothing, and the next opening makes its own key", function()
    local create, calls, _, sent = setup()
    create.open({ kind = "project", project = "work" })
    ;(create.def.event :: any)({ ev = "cancel", value = "" }, {})
    eq(calls[2], "close create")
    create.open({ kind = "project", project = "work" })
    submit(create)
    eq(#sent, 1); eq(sent[1].key, "k2")
end)

test("an opening Tern refused leaves no modal open: the next opening is for the folder focused then", function()
    local create, _, models, sent, _, tern = setup()
    tern.refuse = true
    create.open({ kind = "project", project = "work" })
    tern.refuse = false
    create.open({ kind = "project", project = "other" })
    eq(models[#models].project, "other"); eq(models[#models].again, 0)
    submit(create)
    eq(#sent, 1); eq(sent[1].project, "other"); eq(sent[1].key, "k2")
end)

test("an opening after Tern dismissed the modal, before its closed came, is a new one for the folder focused then", function()
    local create, _, models, sent, _, tern = setup()
    create.open({ kind = "project", project = "work" })
    -- Tern dismissed it; the next show mounts a new instance, whose closed the old one's never reaches.
    tern.live = false
    create.open({ kind = "project", project = "other" })
    -- The new instance is mounted with the new opening's form, never the dismissed one's.
    eq(#models, 2); eq(models[2].project, "other"); eq(models[2].again, 0)
    submit(create)
    eq(#sent, 1); eq(sent[1].project, "other"); eq(sent[1].key, "k2")
end)

test("an opening with a text starts the Body with it, and nothing is said", function()
    local create, _, models = setup()
    eq(create.open({ kind = "project", project = "work" }, "quoted"), false)
    eq(models[1].body, "quoted")
end)

test("a form already open keeps its text and says so only when there was new text", function()
    local create, _, models = setup()
    create.open({ kind = "project", project = "work" }, "first")
    eq(create.open({ kind = "project", project = "work" }), false)
    eq(create.open({ kind = "project", project = "work" }, "first"), false)
    eq(create.open({ kind = "project", project = "work" }, "second"), true)
    eq(models[4].body, "first"); eq(#models, 4)
end)

test("an open message modal kept no text, so a new one says nothing of it", function()
    local create = setup()
    create.open({ kind = "unbound" }, "first")
    eq(create.open({ kind = "unbound" }, "second"), false)
end)

test("an opening after Tern dismissed the modal takes the new text", function()
    local create, _, models, _, _, tern = setup()
    create.open({ kind = "project", project = "work" }, "first")
    tern.live = false
    eq(create.open({ kind = "project", project = "work" }, "second"), false)
    eq(models[#models].body, "second")
end)

test("a refused Create updates the open modal without a new Body, and the person's Body is sent", function()
    local create, calls, models, sent = setup()
    create.open({ kind = "project", project = "work" }, "quoted")
    submit(create, { title = "", body = "quoted, edited" })
    eq(calls[2], "open create"); eq(models[2].body, "quoted"); eq(models[2].again, 0)
    submit(create, { body = "quoted, edited" })
    eq(sent[1].body, "quoted, edited")
end)

test("Tern removing the modal itself leaves nothing to send", function()
    local create, _, _, sent = setup()
    create.open({ kind = "project", project = "work" })
    ;(create.def.closed :: any)("dismissed", nil, {})
    submit(create)
    eq(#sent, 0)
end)

harness.finish()
