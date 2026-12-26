--!strict

-- The tab-face id of a Pane, for the stylesheet that marks kata Panes (window.luau `restyleMarks`). This file holds no Tern calls, so
-- `luau test/faceid_test.luau` tests it outside Tern.

local M = {}

-- A tab face's `data-pane` holds the pane's full id (host * 2^56 + the host's own id, whose bits 20-31 are always zero), but Lua
-- gets a remote host's pane ids packed below 2^53 (a double holds no more): bit 52 set, the host in bits 46-51, the id's bits
-- 32-55 in bits 20-43 and its bits 0-19 in bits 0-19. A local id (below 2^52) is the face's own.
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

-- The id a Pane's tab face carries in `data-pane`.
function M.of(pane: number): string
    if pane < 2 ^ 52 then return string.format("%d", pane) end
    return decimal(
        (math.floor(pane / 2 ^ 46) % 64) * 2 ^ 24 + math.floor(pane / 2 ^ 20) % 2 ^ 24,
        pane % 2 ^ 20
    )
end

return M
