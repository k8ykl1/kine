-- ui/lua/blocks/markdown.lua
-- Renders a `markdown` block: headings, inline `code`, fenced ``` code
-- blocks (mono + bg_card), and a streaming cursor when payload.streaming.
-- Element IDs include line/fence indices so multi-line blocks never collide.

local M = {}

local function split_lines(text)
  text = (text or ""):gsub("\r\n", "\n"):gsub("\r", "\n")
  local lines = {}
  for line in (text .. "\n"):gmatch("(.-)\n") do
    lines[#lines + 1] = line
  end
  return lines
end

local function render_inline(line, block, ctx, line_idx)
  local t = ctx.theme
  local size = ctx.preset.font_size
  local parts = {}
  for seg in (line .. "`"):gmatch("(.-)`") do parts[#parts + 1] = seg end
  if #parts == 0 then
    ui.text(line, { color = t.text.fg_primary, size = size, wrap = "words" })
    return
  end
  ui.box({ id = block.id .. "_ln_" .. line_idx, dir = "row", gap = 4, width = "grow", align_y = "top" }, function()
    for i, seg in ipairs(parts) do
      if i % 2 == 1 then
        if seg ~= "" then
          ui.text(seg, { color = t.text.fg_primary, size = size, font = "sans", wrap = "words" })
        end
      else
        ui.text(seg, { color = t.text.fg_accent, size = size, font = "mono", wrap = "none" })
      end
    end
  end)
end

function M.render(block, ctx)
  local t = ctx.theme
  local size = ctx.preset.font_size
  local pl = block.payload or {}
  local lines = split_lines(pl.text)

  local in_code = false
  local code_buf = {}
  local fence_idx = 0

  local function flush_code()
    if #code_buf > 0 then
      fence_idx = fence_idx + 1
      local idx = fence_idx
      ui.box({ id = block.id .. "_code_" .. idx, dir = "col", width = "grow",
               bg = t.surface.bg_card, radius = t.radius.sm, padding = 6, gap = 2 }, function()
        for _, cl in ipairs(code_buf) do
          ui.text(cl, { color = t.text.fg_primary, size = size, font = "mono", wrap = "none" })
        end
      end)
      code_buf = {}
    end
  end

  local line_idx = 0
  for _, line in ipairs(lines) do
    line_idx = line_idx + 1
    local idx = line_idx
    if line:match("^%s*```") then
      if in_code then flush_code(); in_code = false else in_code = true end
    elseif in_code then
      code_buf[#code_buf + 1] = line
    elseif line:match("^%s*#+%s") then
      ui.text(line, { color = t.text.fg_accent, size = size + 3, font = "sans", wrap = "words" })
    elseif line:match("^%s*$") then
      -- blank line: spacing handled by row gap
    else
      render_inline(line, block, ctx, idx)
    end
  end
  if in_code then flush_code() end

  if pl.streaming then
    ui.text("▋", { color = t.text.fg_accent, size = size, font = "mono", wrap = "none" })
  end
end

return M