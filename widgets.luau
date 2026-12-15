--!strict

-- What the plugin's widget text and the widget bar's `widgets` setting need, as plain data: no Tern call is made here, so the rules
-- are tested by `luau test/widgets_test.luau`.

local M = {}

-- The text on one line (a pane title may hold line breaks) when it has at most `limit` characters, else its first characters
-- and an ellipsis, `limit` in all.
function M.cut(text: string, limit: number): string
    local line = text:gsub("[\r\n]+", " ")
    -- A line that is not valid UTF-8 is measured in bytes.
    local valid = utf8.len(line) ~= nil
    if (if valid then utf8.len(line) else #line) <= limit then return line end
    return line:sub(1, (if valid then utf8.offset(line, limit) else limit) - 1) .. "…"
end

-- The bar's `widgets` list without any entry for widget `id` (a full widget id, `<plugin>/<id>`), and whether it held one. An entry
-- is a table with an `id` or a plain string, either of which may carry an `@style` suffix; every other entry stays where it is,
-- as it is, and `list` itself is not changed.
function M.retire(list: { any }, id: string): ({ any }, boolean)
    local kept: { any } = {}
    local found = false
    for _, entry in list do
        local entryId = if type(entry) == "table" then entry.id elseif type(entry) == "string" then entry else nil
        if type(entryId) == "string" and (entryId:match("^[^@]*") :: string) == id then
            found = true
        else
            table.insert(kept, entry)
        end
    end
    return kept, found
end

return M
