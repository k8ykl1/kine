-- ui/lua/blocks/terminal.lua
-- Collapsible terminal block for bash/python tool output. Parses ANSI SGR,
-- shows a live stdout/stderr stream, exit-code badge, Copy + Kill buttons.
-- Honours `auto_collapse_tools` from the active density preset.

local Ansi = require("ansi")
local Ipc  = require("ipc")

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
      ui.text((collapsed and "▸ " or "▾ ") .. (pl.tool or "?") .. "  " .. (pl.command or ""),
              { color = t.text.fg_primary, size = size, font = "mono", wrap = "none" })
      ui.box({ id = id .. "_spacer", width = "grow" }, function() end)
      if pl.running then
        ui.text("running", { color = t.status.tool_running, size = size - 1, wrap = "none" })
      elseif pl.exit_code ~= nil then
        ui.text("exit " .. tostring(pl.exit_code),
                { color = (pl.exit_code == 0) and t.text.fg_success or t.text.fg_danger,
                  size = size - 1, wrap = "none" })
      end
      button(id .. "_copy", "Copy", t.text.fg_accent, size - 1, function()
        ui.set_clipboard((pl.stdout or "") .. (pl.stderr or ""))
      end)
      if pl.running then
        button(id .. "_kill", "Kill", t.text.fg_danger, size - 1, function()
          Ipc.send("tool.cancel", { call_id = pl.call_id })
        end)
      end
      button(id .. "_toggle", collapsed and "▸" or "▾", t.text.fg_muted, size,
             function() ctx.data.collapsed[id] = not collapsed end)
    end)

    if not collapsed then
      for _, seg in ipairs(Ansi.parse(pl.stdout or "")) do
        ui.text(seg.text, { color = seg.fg or t.text.fg_primary, size = size, font = "mono", wrap = "none" })
      end
      for _, seg in ipairs(Ansi.parse(pl.stderr or "")) do
        ui.text(seg.text, { color = seg.fg or t.text.fg_danger, size = size, font = "mono", wrap = "none" })
      end
    end
  end)
end

return M