-- ui/lua/blocks/approval.lua
-- Elevated Trust Gate card with amber accent hairline, tactile action buttons,
-- optional denial note input, and semantic icons.

local Ipc   = require("ipc")
local Style = require("style")
local W     = require("widgets")

local M = {}

local function args_to_string(args)
  if type(args) ~= "table" then return tostring(args or "") end
  local parts = {}
  for k, v in pairs(args) do
    parts[#parts + 1] = tostring(k) .. "=" .. tostring(v)
  end
  if #parts == 0 then return "{}" end
  return "{ " .. table.concat(parts, ", ") .. " }"
end

local function send_approve(pl, decision, note)
  Ipc.send("tool.approve", {
    approval_id = pl.approval_id,
    decision    = decision,
    note        = note or "",
  })
end

function M.render(block, ctx)
  local t = ctx.theme
  local pl = block.payload or {}
  local id = block.id
  local status = pl.status or "pending"
  local is_pending = (status == "pending")

  ui.box({
    id      = id .. "_wrap",
    dir     = "col",
    width   = "grow",
    bg      = W.surface(t, "bg_card"),
    radius  = W.radius(ctx, "md"),
    padding = Style.space(10),
    gap     = Style.space(6),
    sheen   = t.sheen,
    shadow  = { color = "#00000070", size = 12, offset_y = 4 },
    border  = {
      color = is_pending and W.border_color(t, "warn") or W.border_color(t, "subtle"),
      width = W.border_w(ctx, "hairline"),
    },
  }, function()

    ui.box({ id = id .. "_h", dir = "row", width = "grow", gap = Style.space(8), align_y = "center" }, function()
      ui.text(Style.icon("warn", "⚠") .. " TRUST GATE",
              Style.font_opts("section", { color = t.text.fg_warn, wrap = "none" }))
      W.pill(id .. "_tool", "@" .. tostring(pl.bot_id or "?") .. " · " .. tostring(pl.tool or "?"), t.text.fg_primary)
      ui.box({ id = id .. "_hsp", width = "grow" }, function() end)
      W.pill(id .. "_st", status:upper(), is_pending and t.text.fg_warn or t.text.fg_muted)
    end)

    ui.box({
      id      = id .. "_args",
      dir     = "col",
      width   = "grow",
      padding = Style.space(6),
      radius  = W.radius(ctx, "xs"),
      bg      = W.surface(t, "bg_well", "bg_input"),
      border  = { color = W.border_color(t, "subtle"), width = W.border_w(ctx, "hairline") },
      gap     = 2,
    }, function()
      ui.text(args_to_string(pl.args), Style.font_opts("mono", { color = t.text.fg_primary, wrap = "words" }))
      if (pl.reason or "") ~= "" then
        ui.text(pl.reason, Style.font_opts("prose", { color = t.text.fg_muted, wrap = "words" }))
      end
    end)

    if is_pending then
      local note = ui.input(id .. "_note", {
        value       = pl.note or "",
        placeholder = "Optional note or denial reason...",
        width       = "grow",
        padding     = { l = Style.space(8), r = Style.space(8), t = Style.space(4), b = Style.space(4) },
        radius      = W.radius(ctx, "sm"),
        border      = { color = W.border_color(t, "subtle"), width = W.border_w(ctx, "hairline") },
        focus_border = { color = W.border_color(t, "focus"), width = W.border_w(ctx, "focus") },
        bg          = W.surface(t, "bg_input", "bg_well"),
        color       = t.text.fg_primary,
        size        = (ctx.preset.font_size or 15) - 1,
        on_change   = function(s) pl.note = s end,
      })
      pl.note = note or pl.note

      ui.box({ id = id .. "_actions", dir = "row", width = "grow", gap = Style.space(6) }, function()
        W.button(id .. "_once", Style.icon("approve", "✓") .. " Approve Once",
                 { primary = true, color = t.text.fg_success },
                 function() send_approve(pl, "approve_once", pl.note) end)
        W.button(id .. "_session", Style.icon("approve_session", "✓✓") .. " Approve Session",
                 { color = t.text.fg_success, outline = true },
                 function() send_approve(pl, "approve_session", pl.note) end)
        W.button(id .. "_deny", Style.icon("deny", "✗") .. " Deny",
                 { color = t.text.fg_danger, outline = true },
                 function() send_approve(pl, "deny", pl.note) end)
      end)
    end
  end)
end

return M
