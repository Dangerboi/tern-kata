--!strict

-- A small JSON codec for the tests that stand in for `tern.json`, which only Tern has. Keys are written in sorted order so
-- an encoding is stable; a table with keys 1..n is an array, an empty table is an object.

local M = {}

local function quote(text: string): string
    return '"' .. text:gsub('[%c"\\]', function(c: string): string
        local named: { [string]: string } = { ['"'] = '\\"', ["\\"] = "\\\\", ["\n"] = "\\n", ["\r"] = "\\r", ["\t"] = "\\t" }
        return named[c] or string.format("\\u%04x", string.byte(c))
    end) .. '"'
end

local function encode(value: any): string
    local kind = type(value)
    if kind == "string" then return quote(value) end
    if kind == "number" or kind == "boolean" then return tostring(value) end
    if kind == "nil" then return "null" end
    local keys: { string } = {}
    local array = next(value) ~= nil
    for key in value do
        if type(key) ~= "number" then array = false end
        table.insert(keys, tostring(key))
    end
    if array then
        local parts: { string } = {}
        for _, item in value do table.insert(parts, encode(item)) end
        return "[" .. table.concat(parts, ",") .. "]"
    end
    table.sort(keys)
    local parts: { string } = {}
    for _, key in keys do table.insert(parts, quote(key) .. ":" .. encode(value[key])) end
    return "{" .. table.concat(parts, ",") .. "}"
end

local function decode(text: string): any
    local pos = 1
    local function skip()
        pos = text:find("[^ \n\r\t]", pos) or #text + 1
    end
    local parse: () -> any
    local function str(): string
        local out: { string } = {}
        pos += 1
        while true do
            local c = text:sub(pos, pos)
            if c == "" then error("unterminated string") end
            if c == '"' then
                pos += 1
                return table.concat(out)
            end
            if c == "\\" then
                local e = text:sub(pos + 1, pos + 1)
                local named: { [string]: string } = { n = "\n", r = "\r", t = "\t", ['"'] = '"', ["\\"] = "\\", ["/"] = "/" }
                if e == "u" then
                    table.insert(out, utf8.char(tonumber(text:sub(pos + 2, pos + 5), 16) :: number))
                    pos += 6
                else
                    table.insert(out, named[e] or error("bad escape"))
                    pos += 2
                end
            else
                table.insert(out, c)
                pos += 1
            end
        end
    end
    function parse(): any
        skip()
        local c = text:sub(pos, pos)
        if c == "{" then
            local obj: { [string]: any } = {}
            pos += 1
            skip()
            if text:sub(pos, pos) == "}" then 
                pos += 1
                return obj
            end
            while true do
                skip()
                local key = str()
                skip()
                if text:sub(pos, pos) ~= ":" then error("expected :") end
                pos += 1
                obj[key] = parse()
                skip()
                local d = text:sub(pos, pos)
                pos += 1
                if d == "}" then return obj end
                if d ~= "," then error("expected , or }") end
            end
        elseif c == "[" then
            local arr: { any } = {}
            pos += 1
            skip()
            if text:sub(pos, pos) == "]" then 
                pos += 1
                return arr
            end
            while true do
                table.insert(arr, parse())
                skip()
                local d = text:sub(pos, pos)
                pos += 1
                if d == "]" then return arr end
                if d ~= "," then error("expected , or ]") end
            end
        elseif c == '"' then
            return str()
        elseif text:sub(pos, pos + 3) == "true" then
            pos += 4
            return true
        elseif text:sub(pos, pos + 4) == "false" then
            pos += 5
            return false
        elseif text:sub(pos, pos + 3) == "null" then
            pos += 4
            return nil
        end
        local num = text:match("^-?%d+%.?%d*[eE]?[+-]?%d*", pos)
        if num == nil or num == "" then error("unexpected character at " .. pos) end
        pos += #num
        return tonumber(num)
    end
    local value = parse()
    skip()
    if pos <= #text then error("trailing text") end
    return value
end

M.json = { encode = encode, decode = decode }

return M
