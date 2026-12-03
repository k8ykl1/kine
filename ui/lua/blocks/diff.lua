-- ui/lua/blocks/diff.lua
-- Collapsible unified diff viewer. Colors `+` lines (diff_add_*), `-` lines
-- (diff_del_*) and `@@` hunk headers (diff_hunk_fg) in a mono font.

local M = {}

local function button(id, label, color, size, fn)
  ui.box({ id = id, dir = "row", padding = { l = 8, r = 8, t = 4, b = 4 }, radius = 4, bg = "#00000000" }, function()
    ui.text(label, { color = color, size = size, wrap = "none" })
  end)
  if fn then ui.on_click(id, fn) end
end

function M.render(block, ctx)
  local t = ctx.theme
  local p = ctx.preset
  local size = p.font_size
  local pl = block.payload or {}
  local id = block.id

  local collapsed = ctx.data.collapsed[id]
  if collapsed == nil then collapsed = p.auto_collapse_tools end

  ui.box({ id = id .. "_wrap", dir = "col", width = "grow",
           bg = t.surface.bg_card, radius = t.radius.sm, padding = 6, gap = 4 }, function()

    ui.box({ id = id .. "_hdr", dir = "row", width = "grow", gap = 6, align_y = "center" }, function()
      ui.text((collapsed and "▸ " or "▾ ") .. (pl.file_path or "diff"),
              { color = t.text.fg_primary, size = size, font = "mono", wrap = "none" })
      ui.box({ id = id .. "_spacer", width = "grow" }, function() end)
      button(id .. "_toggle", collapsed and "expand" or "collapse", t.text.fg_muted, size - 1,
             function() ctx.data.collapsed[id] = not collapsed end)
    end)

    if not collapsed then
      for _, h in ipairs(pl.hunks or {}) do
        ui.text(("@@ -%d,%d +%d,%d @@"):format(
                  h.old_start or 0, h.old_count or 0, h.new_start or 0, h.new_count or 0),
                { color = t.diff.diff_hunk_fg, size = size, font = "mono", wrap = "none" })
        for _, line in ipairs(h.lines or {}) do
          local c = t.text.fg_primary
          local first = line:sub(1, 1)
          if first == "+" then
            c = t.diff.diff_add_fg
          elseif first == "-" then
            c = t.diff.diff_del_fg
          end
          ui.text(line, { color = c, size = size, font = "mono", wrap = "none" })
        end
      end
    end
  end)
end

return M