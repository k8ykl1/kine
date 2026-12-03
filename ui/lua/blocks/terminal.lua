-- ui/lua/blocks/terminal.lua
-- Recessed instrument terminal well for bash/python tool output.
-- Consumes semantic icons, shapes, typography, and motion via Style + Widgets.

local Ansi  = require("ansi")
local Ipc   = require("ipc")
local Style = require("style")
local W     = require("widgets")

local M = {}

function M.render(block, ctx)
  local t = ctx.theme
  local p = ctx.preset
  local pl = block.payload or {}
  local id = block.id

  local collapsed = ctx.data.collapsed[id]
  if collapsed == nil then collapsed = p.auto_collapse_tools end

  local bw = W.border_w(ctx, "hairline")
  local bc = W.border_color(t, "subtle")
  local border_col = pl.running and t.status.tool_running or bc
  local r = W.radius(ctx, "md")
  local hdr_r = collapsed and r or { tl = r, tr = r, br = 0, bl = 0 }

  ui.box({
    id      = id .. "_wrap",
    dir     = "col",
    width   = "grow",
    bg      = W.surface(t, "bg_well", "bg_card"),
    radius  = r,
    border  = { color = border_col, width = bw },
    shadow  = { color = "#00000055", size = 8, offset_y = 3 },
    clip    = true,
    padding = 0,
    gap     = 0,
  }, function()

    ui.box({
      id      = id .. "_hdr",
      dir     = "row",
      width   = "grow",
      gap     = Style.space(6),
      align_y = "center",
      bg      = W.surface(t, "bg_card"),
      radius  = hdr_r,
      sheen   = t.sheen,
      padding = { l = Style.space(10), r = Style.space(10), t = Style.space(6), b = Style.space(6) },
      border  = (not collapsed) and { color = bc, width = { l = 0, r = 0, t = 0, b = bw } } or nil,
    }, function()
      local chev = collapsed and Style.icon("expand", "▶") or Style.icon("collapse", "▼")
      ui.text(chev .. " " .. tostring(pl.tool or "shell"),
              Style.font_opts("mono", { color = t.text.fg_accent, weight = "bold", wrap = "none" }))
      ui.text(pl.command or "", Style.font_opts("mono", { color = t.text.fg_primary, wrap = "none" }))
      ui.box({ id = id .. "_spacer", width = "grow" }, function() end)

      if pl.running then
        W.pill(id .. "_st", Style.icon("status_running", "●") .. " RUNNING", t.status.tool_running)
      elseif pl.exit_code ~= nil then
        local ok = (pl.exit_code == 0)
        W.pill(id .. "_st", "EXIT " .. tostring(pl.exit_code), ok and t.text.fg_success or t.text.fg_danger)
      end

      W.button(id .. "_copy", Style.icon("copy", "▢") .. " Copy", { role = "mono", color = t.text.fg_muted }, function()
        ui.set_clipboard((pl.stdout or "") .. (pl.stderr or ""))
      end)

      if pl.running then
        W.button(id .. "_kill", Style.icon("kill", "■") .. " Kill", { role = "mono", color = t.text.fg_danger }, function()
          Ipc.send("tool.cancel", { call_id = pl.call_id })
        end)
      end

      W.button(id .. "_toggle", collapsed and "Expand" or "Collapse", { role = "mono", color = t.text.fg_dim }, function()
        ctx.data.collapsed[id] = not collapsed
      end)
    end)

    if not collapsed then
      ui.box({
        id      = id .. "_body",
        dir     = "col",
        width   = "grow",
        padding = { l = Style.space(10), r = Style.space(10), t = Style.space(8), b = Style.space(8) },
        gap     = 2,
      }, function()
        if (pl.stdout or "") == "" and (pl.stderr or "") == "" then
          ui.text("(no output)", Style.font_opts("mono", { color = t.text.fg_dim, wrap = "none" }))
        end
        for _, seg in ipairs(Ansi.parse(pl.stdout or "")) do
          ui.text(seg.text, Style.font_opts("mono", { color = seg.fg or t.text.fg_primary, wrap = "none" }))
        end
        for _, seg in ipairs(Ansi.parse(pl.stderr or "")) do
          ui.text(seg.text, Style.font_opts("mono", { color = seg.fg or t.text.fg_danger, wrap = "none" }))
        end
      end)
    end
  end)
end

return M
