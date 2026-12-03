-- ui/lua/style.lua
-- Unified 5-pillar style engine matching docs/gui.md:
--   1. themes  (Palette & Surfaces) — default: chassis_dark
--   2. shapes  (Shapes & Geometry)  — default: precision
--   3. fonts   (Typography & Fonts) — default: instrument
--   4. icons   (Iconography)        — default: geometric
--   5. motion  (Motion & Timing)    — default: snappy
-- Plus the 3 density presets (`compact`, `comfortable`, `zen`).
-- Discovers built-in and drop-in user packs in `~/.harness/<pillar>/*.lua`,
-- persists choices in State (`_G.__HARNESS_STATE`), and falls back cleanly on
-- any missing or malformed user file.

local Presets = require("presets")
local State   = require("state")

local M = {}

local PILLARS = {
  themes = { state_key = "theme_name",  default = "chassis_dark", builtin = { "chassis_dark", "tactical_hud", "oscilloscope", "discord_dark", "solarized_dark" } },
  shapes = { state_key = "shape_name",  default = "precision",    builtin = { "precision", "sharp", "soft", "brutalist" } },
  fonts  = { state_key = "font_name",   default = "instrument",   builtin = { "instrument", "editorial", "compact_mono" } },
  icons  = { state_key = "icon_name",   default = "geometric",    builtin = { "geometric", "ascii", "nerd" } },
  motion = { state_key = "motion_name", default = "snappy",       builtin = { "snappy", "fluid", "reduced" } },
}

local cache = {
  theme  = nil,
  shape  = nil,
  font   = nil,
  icons  = nil,
  motion = nil,
  preset = nil,
}

local function deep_copy(t)
  if type(t) ~= "table" then return t end
  local r = {}
  for k, v in pairs(t) do r[k] = deep_copy(v) end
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

local function user_dir(pillar)
  if not (host and host.home_dir) then return nil end
  local ok, home = pcall(host.home_dir)
  if not ok or type(home) ~= "string" or home == "" then return nil end
  return home .. "/.harness/" .. pillar
end

local function load_file_table(path)
  local fh = io.open(path, "r")
  if not fh then return nil end
  fh:close()
  local chunk, lerr = loadfile(path)
  if not chunk then return nil, lerr end
  local ok, mod = pcall(chunk)
  if not ok or type(mod) ~= "table" then return nil, mod end
  return mod
end

local function read_builtin(pillar, name)
  local ok, mod = pcall(require, pillar .. "." .. name)
  if ok and type(mod) == "table" then return mod end
  return nil
end

local function load_pillar(pillar, name)
  local meta = PILLARS[pillar]
  local def_mod = read_builtin(pillar, meta.default)
  local out = deep_copy(def_mod or {})

  if name and name ~= meta.default then
    local b = read_builtin(pillar, name)
    if b then
      deep_merge(out, b)
    else
      local dir = user_dir(pillar)
      local u, err = dir and load_file_table(dir .. "/" .. name .. ".lua") or nil
      if type(u) == "table" then
        deep_merge(out, u)
      elseif type(name) == "string" and (name:find("/", 1, true) or name:find("%.lua$")) then
        local direct, derr = load_file_table(name)
        if type(direct) == "table" then
          deep_merge(out, direct)
        else
          return nil, derr or err or ("unknown " .. pillar .. ": " .. tostring(name))
        end
      else
        if err and host and host.log then
          host.log("warn", pillar .. " load failed (" .. tostring(name) .. "): " .. tostring(err))
        end
        return nil, err or ("unknown " .. pillar .. ": " .. tostring(name))
      end
    end
  end

  -- Apply partial user override on top of any built-in pack with the same name.
  if name then
    local dir = user_dir(pillar)
    local ov, err = dir and load_file_table(dir .. "/" .. name .. ".lua") or nil
    if type(ov) == "table" then
      deep_merge(out, ov)
    elseif err and host and host.log then
      host.log("warn", "user override error for " .. pillar .. "/" .. name .. ": " .. tostring(err))
    end
  end

  out.name = name or meta.default
  return out
end

local function ensure_state()
  local d = State.get()
  for _, meta in pairs(PILLARS) do
    if type(d[meta.state_key]) ~= "string" or d[meta.state_key] == "" then
      d[meta.state_key] = meta.default
    end
  end
  if not d.density or not Presets[d.density] then
    d.density = "comfortable"
  end
  return d
end

local function apply_fonts(font_pack)
  if host and host.set_fonts and type(font_pack) == "table" and type(font_pack.spec) == "table" then
    pcall(host.set_fonts, font_pack.spec)
  end
end

function M.reload()
  local d = ensure_state()

  local t = load_pillar("themes", d.theme_name)
  if not t then
    d.theme_name = PILLARS.themes.default
    t = load_pillar("themes", d.theme_name)
  end
  cache.theme = t

  local s = load_pillar("shapes", d.shape_name)
  if not s then
    d.shape_name = PILLARS.shapes.default
    s = load_pillar("shapes", d.shape_name)
  end
  cache.shape = s

  local f = load_pillar("fonts", d.font_name)
  if not f then
    d.font_name = PILLARS.fonts.default
    f = load_pillar("fonts", d.font_name)
  end
  cache.font = f
  apply_fonts(f)

  local ic = load_pillar("icons", d.icon_name)
  if not ic then
    d.icon_name = PILLARS.icons.default
    ic = load_pillar("icons", d.icon_name)
  end
  cache.icons = ic

  local mo = load_pillar("motion", d.motion_name)
  if not mo then
    d.motion_name = PILLARS.motion.default
    mo = load_pillar("motion", d.motion_name)
  end
  cache.motion = mo

  cache.preset = Presets[d.density] or Presets.comfortable
  return M.resolved()
end

function M.init()
  return M.reload()
end

function M.set(pillar, name)
  local meta = PILLARS[pillar]
  if not meta then return false, "unknown pillar: " .. tostring(pillar) end
  local pack, err = load_pillar(pillar, name)
  if not pack then return false, err end
  local d = ensure_state()
  d[meta.state_key] = name
  M.reload()
  return true
end

function M.set_density(preset)
  if not Presets[preset] then return false, "unknown preset: " .. tostring(preset) end
  local d = ensure_state()
  d.density = preset
  cache.preset = Presets[preset]
  if _G.theme and _G.theme.set_density then pcall(_G.theme.set_density, preset) end
  return true
end

function M.list(pillar)
  local meta = PILLARS[pillar]
  if not meta then return {} end
  local out, seen = {}, {}
  for _, n in ipairs(meta.builtin) do
    out[#out + 1] = n
    seen[n] = true
  end
  if host and host.list_dir then
    local dir = user_dir(pillar)
    if dir then
      local ok, files = pcall(host.list_dir, dir)
      if ok and type(files) == "table" then
        for _, fname in ipairs(files) do
          local stem = fname:match("^(.+)%.lua$")
          if stem and not seen[stem] then
            out[#out + 1] = stem
            seen[stem] = true
          end
        end
      end
    end
  end
  return out
end

function M.load_theme(name)
  return load_pillar("themes", name)
end

function M.icon(role, fallback)
  local ic = cache.icons
  if ic and type(ic.glyphs) == "table" and ic.glyphs[role] ~= nil then
    return ic.glyphs[role]
  end
  return fallback or role or ""
end

function M.font_opts(role_name, extra)
  local f = cache.font
  local r = (f and f.roles and f.roles[role_name]) or { font = "sans", weight = "normal", size_delta = 0 }
  local p = cache.preset or Presets.comfortable
  local out = {
    font           = r.font,
    weight         = r.weight,
    size           = math.max(10, (p.font_size or 15) + (r.size_delta or 0)),
    line_height    = r.line_height or 0,
    letter_spacing = r.letter_spacing or 0,
  }
  if type(extra) == "table" then
    for k, v in pairs(extra) do out[k] = v end
  end
  return out
end

function M.space(px)
  local scale = (cache.shape and cache.shape.spacing_scale) or 1.0
  return math.max(0, math.floor(px * scale + 0.5))
end

function M.resolved()
  local d = ensure_state()
  if not cache.theme then M.reload() end
  return {
    theme       = cache.theme,
    shape       = cache.shape,
    font        = cache.font,
    icons       = cache.icons,
    motion      = cache.motion,
    preset      = cache.preset,
    density     = d.density,
    name        = d.theme_name,
    theme_name  = d.theme_name,
    shape_name  = d.shape_name,
    font_name   = d.font_name,
    icon_name   = d.icon_name,
    motion_name = d.motion_name,
  }
end

return M
