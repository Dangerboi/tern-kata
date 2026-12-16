--!strict

-- Tests of the Issue actions menu mount on a fake controller, outside Tern: `luau test/menumount_test.luau`.

local issuemenu = require("../issuemenu")
local menumount = require("../menumount")
local harness = require("./harness")

local test = harness.test

local function eq(got: any, want: any)
    if got ~= want then error("got " .. tostring(got) .. ", want " .. tostring(want), 2) end
end

local function setup()
    local calls: { string } = {}
    local choices: { issuemenu.Choice } = {}
    local controller: any = {
        open = function(_, id: string, model: any): string? table.insert(calls, "open " .. id .. " " .. model.ref); return "mounted" end,
        close = function(_, id: string) table.insert(calls, "close " .. id) end,
    }
    local menu = menumount.new(controller, function(_, choice: issuemenu.Choice) table.insert(choices, choice) end)
    return menu, calls, choices
end

test("it is an on-demand mount in the context menu slot", function()
    local menu = setup()
    eq(menu.def.slot, "context.menu"); eq(menu.def.ui, "menu"); eq(menu.def.on_demand, true)
end)

test("opening mounts the menu headed by the ref", function()
    local menu, calls = setup()
    menu.open("smoke", "a1b2")
    eq(calls[1], "open menu smoke#a1b2")
end)

test("a chosen row unmounts the menu and then acts on the Issue it was opened for", function()
    local menu, calls, choices = setup()
    menu.open("smoke", "a1b2")
    ;(menu.def.event :: any)({ ev = "choose", value = "claim" }, {})
    eq(calls[2], "close menu"); eq(#choices, 1)
    eq(choices[1].act, "claim-issue"); eq(choices[1].value, "smoke/a1b2")
end)

test("a cancel unmounts the menu and acts on nothing", function()
    local menu, calls, choices = setup()
    menu.open("smoke", "a1b2")
    ;(menu.def.event :: any)({ ev = "choose", value = "" }, {})
    eq(calls[2], "close menu"); eq(#choices, 0)
end)

test("a second answer after the menu went does nothing", function()
    local menu, _, choices = setup()
    menu.open("smoke", "a1b2")
    ;(menu.def.event :: any)({ ev = "choose", value = "copy-ref" }, {})
    ;(menu.def.event :: any)({ ev = "choose", value = "copy-ref" }, {})
    eq(#choices, 1)
end)

test("a menu Tern refused leaves nothing to act on", function()
    local choices: { issuemenu.Choice } = {}
    local controller: any = {
        open = function(): string? return nil end,
        close = function() end,
    }
    local menu = menumount.new(controller, function(_, choice: issuemenu.Choice) table.insert(choices, choice) end)
    menu.open("smoke", "a1b2")
    ;(menu.def.event :: any)({ ev = "choose", value = "claim" }, {})
    eq(#choices, 0)
end)

test("Tern removing the menu itself leaves nothing to act on", function()
    local menu, _, choices = setup()
    menu.open("smoke", "a1b2")
    ;(menu.def.closed :: any)("dismissed", nil, {})
    ;(menu.def.event :: any)({ ev = "choose", value = "claim" }, {})
    eq(#choices, 0)
end)

harness.finish()
