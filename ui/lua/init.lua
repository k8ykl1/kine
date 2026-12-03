-- ui/lua/init.lua
-- Lua UI entrypoint. Implements the `harness` lifecycle table consumed by the
-- C host (ui/src/lua_bridge.c) per ui/include/lua_api.h.

local State   = require("state")
local Theme   = require("theme")
local Ipc     = require("ipc")
local Layout  = require("layout")
local Palette = require("palette")

local harness = {}
_G.harness = harness

-- SDL-style key modifier bits (matches SDL3 KMOD_*).
local MOD_LCTRL, MOD_RCTRL = 0x0040, 0x0080
local MOD_LGUI,  MOD_RGUI  = 0x0400, 0x0800

local function has_mod(mods, bit)
  if type(mods) ~= "number" then return false end
  return math.floor(mods / bit) % 2 == 1
end

local function is_ctrl(mods)
  return has_mod(mods, MOD_LCTRL) or has_mod(mods, MOD_RCTRL)
      or has_mod(mods, MOD_LGUI) or has_mod(mods, MOD_RGUI)
end

local function focused()
  if ui and ui.focused_id then
    local ok, id = pcall(ui.focused_id)
    if ok then return id end
  end
  return nil
end

local function on_key(ev)
  local data = State.get()
  local key = tostring(ev.key or ""):lower()

  if key == "k" and is_ctrl(ev.mods) then
    data.palette_open = true
    data.palette_query = ""
    data.palette_index = 1
    return
  end

  if data.palette_open then
    if key == "escape" then
      data.palette_open = false
      return
    elseif key == "up" then
      Palette.move(data, -1)
      return
    elseif key == "down" then
      Palette.move(data, 1)
      return
    elseif key == "return" or key == "enter" or key == "kp_enter" then
      Palette.activate(data)
      return
    end
  elseif key == "escape" then
    if data.create_modal then
      data.create_modal = false
    else
      data.inspector = false
    end
  end
end

function harness.on_init()
  Theme.init()
  Ipc.init()
  if Ipc.is_connected() then
    Ipc.send("channel.list", {})
    Ipc.send("bot.list", {})
  end
end

function harness.on_frame(dt_ms, win_w, win_h)
  Layout.render(dt_ms, win_w, win_h)
end

function harness.on_event(ev)
  if type(ev) ~= "table" then return end
  local typ = ev.type or ev.event_type
  if typ == "key" then
    on_key(ev)
  elseif typ == "text" then
    local data = State.get()
    if data.palette_open and focused() ~= "palette_input" then
      data.palette_query = (data.palette_query or "") .. (ev.text or "")
      data.palette_index = 1
    end
  end
end

function harness.on_ipc_message(raw_json_line)
  Ipc.handle_line(raw_json_line)
end

function harness.on_reload()
  Theme.reload()
  if Ipc.is_connected() then
    Ipc.send("channel.list", {})
    Ipc.send("bot.list", {})
  end
  if host then host.log("info", "lua ui reloaded") end
end

return harness