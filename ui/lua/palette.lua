-- ui/lua/palette.lua
-- Floating Cmd/Ctrl+K command palette modal. Fuzzy/substring filter across
-- channels, bots, density presets, all 5 modular style pillars, and actions.

local State  = require("state")
local Style  = require("style")
local Ipc    = require("ipc")
local Motion = require("motion")
local W      = require("widgets")

local M = {}

local function items(data)
  local list = {}
  for _, c in ipairs(data.channels) do
    local prefix = (c.kind == "dm") and Style.icon("dm", "@") or Style.icon("channel", "#")
    list[#list + 1] = { kind = "channel", id = c.id, label = prefix .. " " .. (c.name or c.id) }
  end
  for _, b in ipairs(data.bots) do
    local bid = b.id or b.name
    list[#list + 1] = { kind = "bot", id = bid, label = Style.icon("bot", "◆") .. " @" .. (b.name or bid) }
  end
  for _, name in ipairs({ "compact", "comfortable", "zen" }) do
    list[#list + 1] = { kind = "density", id = name, label = "density: " .. name }
  end
  local pillar_labels = {
    { "themes", "theme" },
    { "shapes", "shape" },
    { "fonts",  "font" },
    { "icons",  "icons" },
    { "motion", "motion" },
  }
  for _, pair in ipairs(pillar_labels) do
    local pkey, tag = pair[1], pair[2]
    for _, name in ipairs(Style.list(pkey)) do
      list[#list + 1] = { kind = pkey, id = name, label = tag .. ": " .. name }
    end
  end
  list[#list + 1] = { kind = "action", id = "customize_style",   label = Style.icon("style", "❖") .. " Customize Appearance" }
  list[#list + 1] = { kind = "action", id = "new_channel",       label = Style.icon("plus", "+") .. " New Channel / DM" }
  list[#list + 1] = { kind = "action", id = "toggle_rail",       label = "Toggle Left Rail (Ctrl+B)" }
  list[#list + 1] = { kind = "action", id = "toggle_inspector",  label = "Toggle Inspector" }
  list[#list + 1] = { kind = "action", id = "reload_bots",       label = "Reload Bots" }
  list[#list + 1] = { kind = "action", id = "reload_lua",        label = "Reload Lua UI" }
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
    Style.set_density(it.id)
  elseif it.kind == "themes" or it.kind == "shapes" or it.kind == "fonts"
      or it.kind == "icons" or it.kind == "motion" then
    Style.set(it.kind, it.id)
  elseif it.kind == "action" then
    if it.id == "customize_style" then
      data.style_open = true
    elseif it.id == "new_channel" then
      data.create_modal = true
      data.create_kind = "channel"
      data.create_name = ""
      data.create_bots = {}
    elseif it.id == "toggle_rail" then
      data.rail_collapsed = not data.rail_collapsed
    elseif it.id == "toggle_inspector" then
      data.inspector = not data.inspector
    elseif it.id == "reload_bots" then
      Ipc.send("bot.reload", {})
    elseif it.id == "reload_lua" then
      if host then host.reload_lua() end
    end
  end
  data.palette_open = false
  data.palette_query = ""
  data.palette_index = 1
  if ui and ui.focus then
    local target = data.create_modal and "create_name" or "composer"
    pcall(ui.focus, target)
  end
end

function M.move(data, delta)
  data.palette_index = (data.palette_index or 1) + delta
end

function M.activate(data)
  local list = filter(items(data), data.palette_query)
  local it = list[data.palette_index]
  if it then execute(it) end
end

function M.render(res, data)
  local t, p, mo = res.theme, res.preset, res.motion
  local list = filter(items(data), data.palette_query)
  if data.palette_index < 1 then data.palette_index = 1 end
  if #list > 0 and data.palette_index > #list then data.palette_index = #list end

  ui.box({
    id       = "palette_overlay",
    dir      = "col",
    width    = "grow",
    height   = "grow",
    floating = true,
    z_index  = 100,
    bg       = "#07080AAA",
    align_x  = "center",
    align_y  = "top",
    padding  = { l = 0, r = 0, t = Style.space(72), b = 0 },
  }, function()
    ui.box({
      id      = "palette",
      dir     = "col",
      width   = 560,
      bg      = W.surface(t, "bg_modal", "bg_card"),
      radius  = W.radius(res, "lg"),
      border  = { color = W.border_color(t, "strong"), width = W.border_w(res, "hairline") },
      sheen   = t.sheen,
      shadow  = { color = "#000000B8", size = 24, offset_y = 10 },
      padding = Style.space(12),
      gap     = Style.space(8),
    }, function()

      ui.box({ id = "pal_hdr", dir = "row", width = "grow", align_y = "center", gap = Style.space(6) }, function()
        ui.text(Style.icon("palette", "⌘") .. " COMMAND PALETTE",
                Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
        ui.box({ id = "pal_hdr_sp", width = "grow" }, function() end)
        W.button("pal_close", Style.icon("deny", "✗"), { role = "mono", color = t.text.fg_muted }, function()
          data.palette_open = false
          if ui and ui.focus then pcall(ui.focus, "composer") end
        end)
      end)

      local q = ui.input("palette_input", {
        value        = data.palette_query,
        placeholder  = "Jump to #channel, @bot, theme:, shape:, font:, icons:, motion:...",
        width        = "grow",
        padding      = { l = Style.space(10), r = Style.space(10), t = Style.space(6), b = Style.space(6) },
        radius       = W.radius(res, "sm"),
        border       = { color = W.border_color(t, "subtle"), width = W.border_w(res, "hairline") },
        focus_border = { color = W.border_color(t, "focus"), width = W.border_w(res, "focus") },
        bg           = W.surface(t, "bg_input", "bg_well"),
        color        = t.text.fg_primary,
        size         = p.font_size,
        on_change    = function(s) data.palette_query = s; data.palette_index = 1 end,
      })
      data.palette_query = q or data.palette_query

      ui.scroll("palette_list", {
        width   = "grow",
        height  = 340,
        vertical = true,
        gap     = 2,
      }, function()
        if #list == 0 then
          ui.text("No matching commands or items", Style.font_opts("prose", { color = t.text.fg_dim, wrap = "none" }))
        end
        for i, it in ipairs(list) do
          local pid = "pal_" .. i
          local sel = (i == data.palette_index)
          local hov = ui and ui.is_hovered and ui.is_hovered(pid) or false
          local ht = Motion.track(pid, hov, mo.hover_ms, mo)
          local row_bg = sel and W.surface(t, "bg_active", "bg_card")
                         or Motion.lerp_color("#00000000", W.surface(t, "bg_hover", "bg_card"), ht)
          ui.box({
            id      = pid,
            dir     = "row",
            width   = "grow",
            padding = { l = Style.space(10), r = Style.space(10), t = Style.space(6), b = Style.space(6) },
            radius  = W.radius(res, "sm"),
            bg      = row_bg,
            border  = sel and { color = W.border_color(t, "focus"), width = { l = W.border_w(res, "accent"), r = 0, t = 0, b = 0 } } or nil,
          }, function()
            ui.text(it.label, Style.font_opts("prose", {
              color = sel and t.text.fg_primary or t.text.fg_muted,
              wrap  = "none",
            }))
          end)
          ui.on_click(pid, function() data.palette_index = i; execute(it) end)
        end
      end)

      ui.text("↑/↓ navigate · Enter select · Esc close",
              Style.font_opts("mono", { color = t.text.fg_dim, size = math.max(10, p.font_size - 3), wrap = "none" }))
    end)
  end)
end

return M
