--!strict

-- The release check's decisions as plain data: no Tern call is made here, so they are tested by
-- `luau test/releases_test.luau`. window.luau reads the clock, the environment, the store and the network, and acts on
-- what these functions answer.

export type Check = {
    envOff: boolean,
    -- The window half's own folder is not `<tern plugin dir>/tern-kata`: the plugin is linked to a checkout.
    linked: boolean,
    toggleOff: boolean,
    now: number,
    lastCheck: number?,
}

local M = {}

-- CHECK_EVERY is how long after the last check (in seconds) the next one is due: an hour, as releases come often.
M.CHECK_EVERY = 60 * 60

-- The numbers of "0.7.0" or "v0.7.0", surrounding space ignored; nil for anything else, a pre-release included.
function M.parse(text: string): { number }?
    local a, b, c = text:match("^%s*v?(%d+)%.(%d+)%.(%d+)%s*$")
    if not a then return nil end
    return {tonumber(a) :: number, tonumber(b) :: number, tonumber(c) :: number}
end

function M.compare(a: string, b: string): number?
    local left, right = M.parse(a), M.parse(b)
    if not left or not right then return nil end
    for i = 1, 3 do
        if left[i] < right[i] then return -1 end
        if left[i] > right[i] then return 1 end
    end
    return 0
end

-- MinTern of internal/model/version.go, which the window half cannot read.
M.MIN_TERN = "1.0.2"

-- `tern.on` raises at an event this Tern does not know, which would end the file that registers it: false then.
function M.register(on: (string, (...any) -> ...any) -> (), event: string, handler: (...any) -> ...any): boolean
    return (pcall(on, event, handler))
end

-- The title and text of the toast for a window without the `notification_action` event, so a Tern before 0.9.57; 0.9.57 to 1.0.1
-- are below MIN_TERN too but have the event and get no toast. `output` is what `tern --version` printed ("tern 1.0.4 (9f6b5a5)"),
-- nil when it could not be asked. A version of at least MIN_TERN there means Tern was updated on disk under the running window.
function M.oldTern(output: string?): (string, string)
    local installed = if output then output:match("%d+%.%d+%.%d+") else nil
    local order = if installed then M.compare(installed, M.MIN_TERN) else nil
    if installed and order and order >= 0 then
        return "Restart Tern", "Tern " .. installed .. " is installed, but this window still runs an older one: restart Tern."
    end
    return "Update Tern", (if installed then "Tern " .. installed .. " is installed. " else "")
        .. "tern-kata needs Tern " .. M.MIN_TERN .. " or newer: update Tern."
end

function M.pluginVersion(toml: string): string?
    return toml:match('^version%s*=%s*"([^"\n]+)"') or toml:match('\nversion%s*=%s*"([^"\n]+)"')
end

-- Path separators and a trailing one do not tell two spellings of a folder apart.
local function normalize(path: string): string
    local text = path:gsub("\\", "/"):gsub("/+$", "")
    return text
end

-- A copy installed from a release lives in `<tern plugin dir>/tern-kata`; any other folder is a checkout linked with
-- `tern plugin link`. A plugin dir that could not be asked (nil) counts the copy as installed.
function M.isLinked(pluginDir: string, ternPluginDir: string?): boolean
    if ternPluginDir == nil or normalize(ternPluginDir) == "" then return false end
    return normalize(pluginDir) ~= normalize(ternPluginDir) .. "/tern-kata"
end

function M.offBecause(check: Check): "variable" | "linked" | "toggle" | nil
    if check.envOff then return "variable" end
    if check.linked then return "linked" end
    if check.toggleOff then return "toggle" end
    return nil
end

-- Due when never made, an hour or more ago, or made in the future (the clock was set back).
function M.checkDue(now: number, lastCheck: number?): boolean
    return lastCheck == nil or lastCheck > now or now - lastCheck >= M.CHECK_EVERY
end

function M.shouldCheck(check: Check): boolean
    return M.offBecause(check) == nil and M.checkDue(check.now, check.lastCheck)
end

-- TOAST_TIMES is how many checks toast one release. Tern drops an info toast that arrives while an error, warning or button
-- toast is up and cannot say so, so the next check that fetches (an hour or more later) toasts it once more.
M.TOAST_TIMES = 2

-- The toast for the release `version.txt` names, the version to store as toasted and how many checks have toasted it with
-- this one; nil when the release is not newer than this plugin, is no version, or was toasted TOAST_TIMES times. toasted is
-- the version stored last and times its count; a version without a count, as plugins before TOAST_TIMES stored it, counts as
-- toasted every time. A newer release than the one toasted starts its own count.
function M.toast(releaseText: string, own: string, toasted: string?, times: number?): (string?, string?, number?)
    local release = M.release(releaseText)
    if not release then return nil, nil, nil end
    if M.compare(release, own) ~= 1 then return nil, nil, nil end
    local count = 1
    if toasted ~= nil then
        local newer = M.compare(release, toasted)
        local done = times or M.TOAST_TIMES
        if newer == 0 and done < M.TOAST_TIMES then
            count = done + 1
        elseif newer ~= 1 then
            return nil, nil, nil
        end
    end
    local ownText = own:match("^%s*v?(.-)%s*$") :: string
    return "tern-kata v" .. release .. " is available (this window has v" .. ownText .. "). Run Update tern-kata.", release, count
end

function M.toggle(check: Check): (boolean, string)
    local off = not check.toggleOff
    local text = off and "tern-kata update checks are off." or "tern-kata update checks are on."
    if check.envOff then
        text ..= " TERN_KATA_NO_UPDATE_CHECK is set, which keeps checks off on this machine."
    elseif check.linked then
        text ..= " A linked plugin never checks."
    end
    return off, text
end

-- The version a `version.txt` names, as "0.7.0"; nil when the text is no version.
function M.release(text: string): string?
    local numbers = M.parse(text)
    if not numbers then return nil end
    return numbers[1] .. "." .. numbers[2] .. "." .. numbers[3]
end

-- The window machine's plugin step. Its pending key is `{version, at}`; a plugin loading finds it and says what to do.
M.PENDING_TTL = 10 * 60

-- "updated": this plugin is the version the step installed (toast, clear the key). "drop": the key is unusable or over
-- 10 minutes old (clear it, silently). "wait": an install may still be running (leave the key).
function M.pendingOutcome(pending: any, own: string, now: number): "updated" | "wait" | "drop"
    if type(pending) ~= "table" or type(pending.version) ~= "string" or type(pending.at) ~= "number" then return "drop" end
    if M.compare(pending.version, own) == 0 then return "updated" end
    if pending.at > now or now - pending.at > M.PENDING_TTL then return "drop" end
    return "wait"
end

local RAW = "https://raw.githubusercontent.com/Dangerboi/tern-kata/v"
local RELEASES = "https://github.com/Dangerboi/tern-kata/releases"

-- Where the release files are: the user's TERN_KATA_BASE_URL when set and not empty, else the download folder of
-- `version`, or of the latest release when `version` is nil.
function M.releaseBase(configured: string?, version: string?): string
    if configured ~= nil and configured ~= "" then return configured end
    return if version then RELEASES .. "/download/v" .. version else RELEASES .. "/latest/download"
end

-- The first line the plugin step prints. A step that outlives its VM ends as a `process_exit` event, which carries no
-- command: the marker in its stdout (the last 64 KiB; the install prints far less) tells it from other children.
M.STEP_MARKER = "tern-kata-plugin-step"

-- The plugin-only install of `version`, run without a terminal: the command, its added environment and the text for its
-- stdin (nil when it needs none). The script comes from the version's tag; the files it installs come from that version's
-- download folder unless the user set their own.
-- On Windows the script is not on the command line (`powershell -Command "irm … | iex"`): starting a PowerShell whose
-- command line downloads and runs a script takes Windows 0.2 s to over 0.5 s to allow on the thread that starts it, which
-- in the window half is the UI thread, and a hook may take 0.5 s at most. Read from stdin it starts in a few ms.
function M.pluginStep(version: string, os: string, configuredBase: string?): ({ string }, { [string]: string }, string?)
    local env = {
        TERN_KATA_PLUGIN_ONLY = "1",
        TERN_KATA_BASE_URL = M.releaseBase(configuredBase, version),
    }
    if os == "windows" then
        return {"powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "-"}, env,
            "Write-Output " .. M.STEP_MARKER .. "\r\nirm " .. RAW .. version .. "/install.ps1 | iex\r\n"
    end
    return {"sh", "-c", "echo " .. M.STEP_MARKER .. "; script=$(curl -fsSL " .. RAW .. version .. "/install.sh) && printf '%s\\n' \"$script\" | sh"}, env, nil
end

return M
