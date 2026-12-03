-- ui/lua/theme.lua
-- Theme engine: loads built-in themes + user overrides from
--   <home>/.harness/themes/<name>.lua
-- safely via pcall, deep-merges them, and resolves the active density preset.
-- The selected theme_name and density live in State (`_G.__HARNESS_STATE`) so
-- they survive <10ms hot-reloads (module-local caches would reset them).

local Presets = require("presets")
local State  = require("state")

local M = {}

local BUILTIN = { "discord_dark", "solarized_dark" }

-- Only resolved, non-persisted caches live here.
local S = {
  theme  = nil,
  preset = nil,
}

local function copy(t)
  if type(t) ~= "table" then return t end
  local r = {}
  for k, v in pairs(t) do r[k] = copy(v) end
  return r
end

local function deep_merge(dst, src)
  for k, v in pairs(src) do
    if type(v) == "table" and type(dst[k]) == "table" then
      deep_merge(dst[k], v)
    else
      dst[k] = v
    end
  end
  return dst
end

local function read_builtin(name)
  local ok, mod = pcall(require, "themes." .. name)
  if ok and type(mod) == "table" then return mod end
  return nil
end

local function read_user(name)
  if not (host and host.home_dir) then return nil end
  local ok, home = pcall(host.home_dir)
  if not ok or type(home) ~= "string" then return nil end
  local path = home .. "/.harness/themes/" .. name .. ".lua"
  local fh = io.open(path, "r")
  if not fh then return nil end
  fh:close()
  local chunk, lerr = loadfile(path)
  if not chunk then return nil, lerr end
  local ok2, mod = pcall(chunk)
  if not ok2 or type(mod) ~= "table" then return nil, mod end
  return mod
end

local function state()
  local d = State.get()
  if not d.theme_name or d.theme_name == "" then d.theme_name = "discord_dark" end
  if not d.density or not Presets[d.density] then d.density = "comfortable" end
  return d
end

-- Load a theme by built-in name, a file path, or a user override name.
function M.load(name)
  name = name or state().theme_name
  local base = read_builtin(name)
  if not base then
    local chunk = loadfile(name)
    if chunk then
      local ok, mod = pcall(chunk)
      if ok and type(mod) == "table" then base = mod end
    end
  end
  if not base then return nil, "unknown theme: " .. tostring(name) end
  local merged = copy(base)
  local user = read_user(name)
  if type(user) == "table" then deep_merge(merged, user) end
  merged.name = name
  return merged
end

function M.reload()
  local d = state()
  local t, err = M.load(d.theme_name)
  if t then S.theme = t end
  S.preset = Presets[d.density] or Presets.comfortable
  return t, err
end

function M.init()
  M.reload()
end

function M.set_density(preset)
  if not Presets[preset] then return false, "unknown preset: " .. tostring(preset) end
  local d = state()
  d.density = preset
  S.preset = Presets[preset]
  if _G.theme and _G.theme.set_density then pcall(_G.theme.set_density, preset) end
  return true
end

function M.set_theme(name)
  local t, err = M.load(name)
  if not t then return false, err end
  local d = state()
  d.theme_name = name
  S.theme = t
  return true
end

function M.density() return state().density end
function M.current()  return S.theme end
function M.preset()   return S.preset end

function M.resolved()
  local d = state()
  return {
    theme   = S.theme,
    preset  = S.preset,
    density = d.density,
    name    = d.theme_name,
  }
end

function M.list()
  local names = {}
  for _, n in ipairs(BUILTIN) do names[#names + 1] = n end
  return names
end

return M