-- ui/lua/palette.lua
-- Cmd/Ctrl+K command palette modal. Fuzzy/substring filter across channels,
-- bots, density presets, themes and actions. All RPC sends go through Ipc.send.

local State = require("state")
local Theme = require("theme")
local Ipc   = require("ipc")

local M = {}

local function items(data)
  local list = {}
  for _, c in ipairs(data.channels) do
    list[#list + 1] = { kind = "channel", id = c.id, label = "#" .. (c.name or c.id) }
  end
  for _, b in ipairs(data.bots) do
    local bid = b.id or b.name
    list[#list + 1] = { kind = "bot", id = bid, label = "@" .. (b.name or bid) }
  end
  for _, name in ipairs({ "compact", "comfortable", "zen" }) do
    list[#list + 1] = { kind = "density", id = name, label = "density: " .. name }
  end
  for _, name in ipairs(Theme.list()) do
    list[#list + 1] = { kind = "theme", id = name, label = "theme: " .. name }
  end
  list[#list + 1] = { kind = "action", id = "new_channel",     label = "New Channel / DM" }
  list[#list + 1] = { kind = "action", id = "reload_lua",      label = "Reload Lua" }
  list[#list + 1] = { kind = "action", id = "reload_bots",     label = "Reload Bots" }
  list[#list + 1] = { kind = "action", id = "toggle_inspector", label = "Toggle Inspector" }
  return list
end

local function filter(list, q)
  q = (q or ""):lower()
  local out = {}
  for _, it in ipairs(list) do
    if q == "" or it.label:lower():find(q, 1, true) then
      out[#out + 1] = it
    end
  end
  return out
end

local function execute(it)
  local data = State.get()
  if not it then return end
  if it.kind == "channel" then
    data.active_channel_id = it.id
    Ipc.send("channel.history", { channel_id = it.id, limit = 100 })
    Ipc.send("trigger.list", { channel_id = it.id })
  elseif it.kind == "density" then
    Theme.set_density(it.id)
  elseif it.kind == "theme" then
    Theme.set_theme(it.id)
  elseif it.kind == "action" then
    if it.id == "new_channel" then
      data.create_modal = true
      data.create_kind = "channel"
      data.create_name = ""
      data.create_bots = {}
    elseif it.id == "reload_lua" then
      if host then host.reload_lua() end
    elseif it.id == "reload_bots" then
      Ipc.send("bot.reload", {})
    elseif it.id == "toggle_inspector" then
      data.inspector = not data.inspector
    end
  end
  data.palette_open = false
  data.palette_query = ""
  data.palette_index = 1
end

function M.move(data, delta)
  data.palette_index = (data.palette_index or 1) + delta
end

function M.activate(data)
  local list = filter(items(data), data.palette_query)
  local it = list[data.palette_index]
  if it then execute(it) end
end

function M.render(t, p, data)
  local list = filter(items(data), data.palette_query)
  if data.palette_index < 1 then data.palette_index = 1 end
  if #list > 0 and data.palette_index > #list then data.palette_index = #list end

  ui.box({ id = "palette_overlay", dir = "col", width = "grow", height = "grow",
           bg = "#00000088", align_x = "center", align_y = "top",
           padding = { l = 0, r = 0, t = 80, b = 0 } }, function()
    ui.box({ id = "palette", dir = "col", width = 520, bg = t.surface.bg_modal,
             radius = t.radius.lg, border = { color = t.border.subtle, width = 1 },
             padding = 12, gap = 8 }, function()

      local q = ui.input("palette_input", {
        value       = data.palette_query,
        placeholder = "Type a command or search...",
        width       = "grow",
        bg          = t.surface.bg_input,
        color       = t.text.fg_primary,
        size        = p.font_size,
        on_change   = function(s) data.palette_query = s; data.palette_index = 1 end,
      })
      data.palette_query = q or data.palette_query

      ui.scroll("palette_list", { width = "grow", height = 360, vertical = true, gap = 2 }, function()
        if #list == 0 then
          ui.text("No matches", { color = t.text.fg_dim, size = p.font_size, wrap = "none" })
        end
        for i, it in ipairs(list) do
          local sel = (i == data.palette_index)
          ui.box({ id = "pal_" .. i, dir = "row", width = "grow",
                   padding = { l = 8, r = 8, t = 6, b = 6 },
                   radius = t.radius.sm, bg = sel and t.surface.bg_active or "#00000000" }, function()
            ui.text(it.label, {
              color = sel and t.text.fg_primary or t.text.fg_muted,
              size  = p.font_size,
              wrap  = "none",
            })
          end)
          ui.on_click("pal_" .. i, function() data.palette_index = i; execute(it) end)
        end
      end)

      ui.text("↑/↓ navigate · Enter select · Esc close",
              { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
    end)
  end)
end

return M