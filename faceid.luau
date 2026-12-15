--!strict

-- The tab-face ids of a Pane, for the stylesheet that marks kata Panes (window.luau `restyleMarks`). This file holds no Tern calls, so
-- `luau test/faceid_test.luau` tests it outside Tern.

local M = {}

-- A tab face's `data-pane` holds the pane's full id (host * 2^56 + the host's own id, whose bits 20-31 are always zero), but Lua
-- gets a remote host's pane ids packed below 2^53 (a double holds no more), bit 52 set. Tern 0.9.57 moved the packing, and Tern
-- documents no layout, so both are decoded and the stylesheet names both ids:
--   Tern 0.9.57 and newer (inferred from the binary; only the sample 2^56 + 4 was observed): the host in bits 46-51, the id's bits 32-55 in bits 20-43 and its bits 0-19 in bits 0-19.
--   Older Tern: the host in bits 44-51, the id's bits 32-47 in bits 24-39 and its bits 0-23 in bits 0-23.
-- An id read with the wrong layout is some other number, which names no face unless a pane really has that id. A local id
-- (below 2^52) is the face's own.
local function decimal(high: number, low: number): string
    -- high * 2^32 + low, high under 2^32 and low under 2^32, so above 2^53 itself and built as decimal text: high doubled 32
    -- times in base-10^7 digits (least significant first), then low added.
    local digits: { number } = {}
    while high > 0 do
        table.insert(digits, high % 1e7)
        high = math.floor(high / 1e7)
    end
    for _ = 1, 32 do
        local carry = 0
        for i, digit in digits do
            local doubled = digit * 2 + carry
            digits[i] = doubled % 1e7
            carry = doubled // 1e7
        end
        if carry > 0 then table.insert(digits, carry) end
    end
    local carry = low
    for i, digit in digits do
        local sum = digit + carry
        digits[i] = sum % 1e7
        carry = sum // 1e7
    end
    while carry > 0 do
        table.insert(digits, carry % 1e7)
        carry = math.floor(carry / 1e7)
    end
    if #digits == 0 then return "0" end
    local text = string.format("%d", digits[#digits])
    for i = #digits - 1, 1, -1 do text ..= string.format("%07d", digits[i]) end
    return text
end

-- The ids a Pane's tab face may carry in `data-pane`: the Tern 0.9.57 reading of the id first, then the older one; a local id is the
-- only one.
function M.of(pane: number): { string }
    if pane < 2 ^ 52 then return { string.format("%d", pane) } end
    local current = decimal(
        (math.floor(pane / 2 ^ 46) % 64) * 2 ^ 24 + math.floor(pane / 2 ^ 20) % 2 ^ 24,
        pane % 2 ^ 20
    )
    local older = decimal(
        (math.floor(pane / 2 ^ 44) % 256) * 2 ^ 24 + math.floor(pane / 2 ^ 24) % 2 ^ 20,
        pane % 2 ^ 24
    )
    return { current, older }
end

return M
