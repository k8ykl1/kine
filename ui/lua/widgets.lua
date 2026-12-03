-- ui/lua/widgets.lua
-- Shared semantic UI primitives consuming Style (5 pillars) + Motion.
-- Keeps layout.lua and blocks/* completely free of hardcoded visual styling.

local Style  = require("style")
local Motion = require("motion")

local M = {}

function M.surface(t, key, fallback_key)
  local s = (t and t.surface) or {}
  return s[key] or (fallback_key and s[fallback_key]) or s.bg_card or "#1D2128FF"
end

function M.border_color(t, key)
  local b = (t and t.border) or {}
  return b[key] or b.subtle or "#2A2E35FF"
end

function M.radius(res, tier)
  local sh = res and res.shape
  if sh and sh.radius and sh.radius[tier] ~= nil then
    return sh.radius[tier]
  end
  local tr = res and res.theme and res.theme.radius
  if tr and tr[tier] ~= nil then return tr[tier] end
  if tier == "pill" then return 99 end
  if tier == "lg" then return 8 end
  if tier == "md" then return 6 end
  if tier == "xs" then return 2 end
  return 4
end

function M.border_w(res, kind)
  local sh = res and res.shape
  if sh and sh.border and sh.border[kind] ~= nil then
    return sh.border[kind]
  end
  return 1
end

function M.button(id, label, opts, fn)
  opts = opts or {}
  local res = Style.resolved()
  local t, p, mo = res.theme, res.preset, res.motion
  local hovered = ui and ui.is_hovered and ui.is_hovered(id) or false
  local ht = Motion.track("btn_" .. id, hovered, mo.hover_ms, mo)

  local bg, fg, border, sheen
  if opts.primary then
    local base_bg = opts.bg or opts.color or t.text.fg_accent
    local hover_bg = opts.hover_bg or Motion.lerp_color(base_bg, "#FFFFFFFF", 0.16)
    bg = Motion.lerp_color(base_bg, hover_bg, ht)
    fg = opts.active_fg or t.text.btn_text or "#090C11FF"
    border = opts.border or { color = base_bg, width = M.border_w(res, "hairline") }
    sheen = "#FFFFFF28"
  else
    local base_bg = opts.bg or "#00000000"
    local hover_bg = opts.hover_bg or M.surface(t, "bg_hover", "bg_card")
    bg = opts.active and (opts.active_bg or M.surface(t, "bg_active", "bg_card"))
         or Motion.lerp_color(base_bg, hover_bg, ht)
    fg = opts.color or (opts.active and t.text.fg_primary or t.text.fg_muted)
    border = opts.border
    if not border and (opts.outline or hovered or opts.active) then
      local bcol = opts.active and M.border_color(t, "focus")
                   or Motion.lerp_color(M.border_color(t, "subtle"), M.border_color(t, "focus"), ht * 0.65)
      border = {
        color = bcol,
        width = M.border_w(res, opts.active and "focus" or "hairline"),
      }
    end
    sheen = (opts.active or opts.outline) and t.sheen or nil
  end

  local pad = opts.padding or {
    l = Style.space(8), r = Style.space(8),
    t = Style.space(4), b = Style.space(4),
  }
  local text_opts = Style.font_opts(opts.role or "prose", {
    color  = fg,
    weight = opts.primary and "bold" or opts.weight,
    size   = opts.size or math.max(11, (p.font_size or 15) - 1),
    wrap   = "none",
  })

  ui.box({
    id      = id,
    dir     = "row",
    padding = pad,
    gap     = Style.space(4),
    align_y = "center",
    radius  = opts.radius or M.radius(res, "sm"),
    bg      = bg,
    border  = border,
    sheen   = sheen,
  }, function()
    ui.text(label, text_opts)
  end)
  if fn then ui.on_click(id, fn) end
end

function M.tele_cell(id, label, value, accent_col, res)
  res = res or Style.resolved()
  local t, p = res.theme, res.preset
  ui.box({
    id      = id,
    dir     = "col",
    width   = "grow",
    padding = { l = Style.space(10), r = Style.space(10), t = Style.space(7), b = Style.space(7) },
    gap     = Style.space(2),
    radius  = M.radius(res, "sm"),
    bg      = M.surface(t, "bg_well", "bg_card"),
    border  = { color = M.border_color(t, "subtle"), width = M.border_w(res, "hairline") },
    sheen   = t.sheen,
  }, function()
    ui.text(label, Style.font_opts("section", {
      color = t.text.fg_dim, size = 10, letter_spacing = 1, wrap = "none",
    }))
    ui.text(tostring(value), Style.font_opts("mono", {
      color  = accent_col or t.text.fg_primary,
      weight = "bold",
      size   = math.max(12, (p.font_size or 15) - 2),
      wrap   = "none",
    }))
  end)
end

function M.pill(id, text, fg, bg, border_col)
  local res = Style.resolved()
  local t, p = res.theme, res.preset
  ui.box({
    id      = id,
    dir     = "row",
    padding = { l = Style.space(6), r = Style.space(6), t = Style.space(2), b = Style.space(2) },
    radius  = M.radius(res, "pill"),
    bg      = bg or M.surface(t, "bg_badge", "bg_card"),
    border  = { color = border_col or M.border_color(t, "subtle"), width = M.border_w(res, "hairline") },
    align_y = "center",
  }, function()
    ui.text(text, Style.font_opts("mono", {
      color = fg or t.text.fg_muted,
      size  = math.max(10, (p.font_size or 15) - 3),
      wrap  = "none",
    }))
  end)
end

function M.status_signal(state, t, mo)
  local map = {
    idle             = "status_idle",
    thinking         = "status_thinking",
    tool_running     = "status_running",
    waiting_approval = "status_approval",
    error            = "status_error",
  }
  local glyph = Style.icon(map[state] or "status_idle", "○")
  local col = (t and t.status and t.status[state]) or (t and t.text and t.text.fg_dim) or "#5D6470FF"
  if state == "thinking" or state == "tool_running" then
    local pulse = Motion.pulse(mo)
    col = Motion.lerp_color(t.text.fg_dim, col, pulse)
  end
  return glyph, col
end

function M.bot_avatar(id, name, is_bot, res)
  local t = res.theme
  local initial = tostring(name or "?"):sub(1, 1):upper()
  local sz = Style.space(22)
  ui.box({
    id      = id,
    dir     = "row",
    width   = sz,
    height  = sz,
    align_x = "center",
    align_y = "center",
    radius  = M.radius(res, "sm"),
    bg      = is_bot and M.surface(t, "bg_active", "bg_card") or M.surface(t, "bg_badge", "bg_card"),
    border  = {
      color = is_bot and M.border_color(t, "focus") or M.border_color(t, "subtle"),
      width = M.border_w(res, "hairline"),
    },
  }, function()
    ui.text(initial, Style.font_opts("display", {
      color = is_bot and t.text.fg_accent or t.text.fg_primary,
      size  = 11,
      wrap  = "none",
    }))
  end)
end

return M
