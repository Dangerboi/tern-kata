--!strict

-- Tests of the widget text and the widget bar's `widgets` setting, on plain data, outside Tern: `luau test/widgets_test.luau`.

local widgets = require("../widgets")
local harness = require("./harness")

local test = harness.test

test("cut keeps a line that fits and cuts a longer one to the limit with an ellipsis", function()
    local exact = string.rep("a", 45)
    assert(widgets.cut(exact, 45) == exact and widgets.cut("", 45) == "")
    assert(widgets.cut(exact .. "b", 45) == string.rep("a", 44) .. "…")
end)

test("cut counts characters, not bytes", function()
    local fits = string.rep("é", 45)
    assert(widgets.cut(fits, 45) == fits)
    assert(widgets.cut(fits .. "é", 45) == string.rep("é", 44) .. "…")
end)

test("cut puts text with line breaks on one line", function()
    assert(widgets.cut("agent\nwaiting\r\nfor you", 45) == "agent waiting for you")
end)

test("retire drops the widget in every form of entry and leaves the others where they are", function()
    local list: { any } = {{id = "clock", style = "analog"}, "tern-kata/worker", "cpu@ring", {id = "tern-kata/worker", style = "text"}, "tern-kata/worker@ring"}
    local kept, found = widgets.retire(list, "tern-kata/worker")
    assert(found and #kept == 2)
    assert(kept[1].id == "clock" and kept[1].style == "analog" and kept[2] == "cpu@ring")
    assert(#list == 5)
end)

test("retire leaves the dead waiting widget and similar ids alone, and says nothing was found", function()
    local list: { any } = {{id = "tern-kata/waiting"}, "tern-kata/worker2", {id = "other/tern-kata/worker"}}
    local kept, found = widgets.retire(list, "tern-kata/worker")
    assert(not found and #kept == 3 and kept[1].id == "tern-kata/waiting" and kept[2] == "tern-kata/worker2")
end)

test("retire reads an empty list, and entries with no id", function()
    local _, none = widgets.retire({}, "tern-kata/worker")
    assert(not none)
    local kept, found = widgets.retire({{style = "text"}, 7}, "tern-kata/worker")
    assert(not found and #kept == 2)
end)

harness.finish()
