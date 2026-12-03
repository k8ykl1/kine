-- ui/lua/blocks/diff.lua
-- Recessed unified diff viewer using semantic diff_add_bg / diff_del_bg row
-- tints, hairline framing, and modular Style tokens.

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
  local r = W.radius(ctx, "md")
  local hdr_r = collapsed and r or { tl = r, tr = r, br = 0, bl = 0 }

  ui.box({
    id      = id .. "_wrap",
    dir     = "col",
    width   = "grow",
    bg      = W.surface(t, "bg_well", "bg_card"),
    radius  = r,
    border  = { color = bc, width = bw },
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
      ui.text(chev .. " DIFF", Style.font_opts("section", { color = t.diff.diff_hunk_fg, wrap = "none" }))
      ui.text(pl.file_path or "file", Style.font_opts("mono", { color = t.text.fg_primary, wrap = "none" }))
      ui.box({ id = id .. "_spacer", width = "grow" }, function() end)
      W.button(id .. "_toggle", collapsed and "Expand" or "Collapse", { role = "mono", color = t.text.fg_muted }, function()
        ctx.data.collapsed[id] = not collapsed
      end)
    end)

    if not collapsed then
      ui.box({
        id      = id .. "_body",
        dir     = "col",
        width   = "grow",
        padding = { l = Style.space(8), r = Style.space(8), t = Style.space(6), b = Style.space(6) },
        gap     = 2,
      }, function()
        for hi, h in ipairs(pl.hunks or {}) do
          ui.text(("@@ -%d,%d +%d,%d @@"):format(
                    h.old_start or 0, h.old_count or 0, h.new_start or 0, h.new_count or 0),
                  Style.font_opts("mono", { color = t.diff.diff_hunk_fg, wrap = "none" }))
          for li, line in ipairs(h.lines or {}) do
            local fg = t.text.fg_primary
            local row_bg = "#00000000"
            local first = line:sub(1, 1)
            if first == "+" then
              fg = t.diff.diff_add_fg
              row_bg = t.diff.diff_add_bg or row_bg
            elseif first == "-" then
              fg = t.diff.diff_del_fg
              row_bg = t.diff.diff_del_bg or row_bg
            end
            ui.box({
              id      = id .. "_dl_" .. hi .. "_" .. li,
              dir     = "row",
              width   = "grow",
              bg      = row_bg,
              padding = { l = Style.space(4), r = Style.space(4), t = 1, b = 1 },
            }, function()
              ui.text(line, Style.font_opts("mono", { color = fg, wrap = "none" }))
            end)
          end
        end
      end)
    end
  end)
end

return M
