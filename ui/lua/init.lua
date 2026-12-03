-- ui/lua/init.lua
-- Lua UI entrypoint. Implements the `harness` lifecycle table consumed by the
-- C host (ui/src/lua_bridge.c) per ui/include/lua_api.h.

local State   = require("state")
local Style   = require("style")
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

  if is_ctrl(ev.mods) then
    if key == "k" then
      data.palette_open = not data.palette_open
      data.palette_query = ""
      data.palette_index = 1
      data.style_open = false
      data.create_modal = false
      if ui and ui.focus then
        pcall(ui.focus, data.palette_open and "palette_input" or "composer")
      end
      return
    elseif key == "b" then
      data.rail_collapsed = not data.rail_collapsed
      return
    elseif key == "," or key == "comma" then
      data.style_open = not data.style_open
      data.palette_open = false
      data.create_modal = false
      return
    end
  end

  if data.palette_open then
    if key == "escape" then
      data.palette_open = false
      if ui and ui.focus then pcall(ui.focus, "composer") end
      return
    elseif key == "up" then
      Palette.move(data, -1)
      return
    elseif key == "down" then
      Palette.move(data, 1)
      return
    elseif key == "return" or key == "enter" or key == "keypad enter" then
      Palette.activate(data)
      return
    end
  elseif key == "escape" then
    if data.create_modal then
      data.create_modal = false
      if ui and ui.focus then pcall(ui.focus, "composer") end
    elseif data.style_open then
      data.style_open = false
      if ui and ui.focus then pcall(ui.focus, "composer") end
    else
      data.inspector = false
    end
  end
end

function harness.on_init()
  Style.init()
  Ipc.init()
  if ui and ui.focus then pcall(ui.focus, "composer") end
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
  Style.reload()
  if Ipc.is_connected() then
    Ipc.send("channel.list", {})
    Ipc.send("bot.list", {})
  end
  if host then host.log("info", "lua ui reloaded") end
end

return harness
