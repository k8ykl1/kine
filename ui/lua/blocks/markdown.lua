-- ui/lua/blocks/markdown.lua
-- Renders a `markdown` block via Style pillars: headings (display role),
-- **bold** segments, inline `code`, > blockquotes (2px left accent bar),
-- bullet lists, fenced ``` code wells, and a streaming cursor.

local Style = require("style")
local W     = require("widgets")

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
  local parts = {}
  for seg in (line .. "`"):gmatch("(.-)`") do parts[#parts + 1] = seg end
  if #parts <= 1 and not line:find("%*%*.-%*%*") then
    ui.text(line, Style.font_opts("prose", { color = t.text.fg_primary, wrap = "words" }))
    return
  end

  ui.box({ id = block.id .. "_ln_" .. line_idx, dir = "row", gap = Style.space(4),
           width = "grow", align_y = "top" }, function()
    for i, seg in ipairs(parts) do
      if i % 2 == 1 then
        if seg ~= "" then
          local pos = 1
          while pos <= #seg do
            local s0, s1, bold = seg:find("%*%*(.-)%*%*", pos)
            if not s0 then
              ui.text(seg:sub(pos), Style.font_opts("prose", { color = t.text.fg_primary, wrap = "words" }))
              break
            end
            if s0 > pos then
              ui.text(seg:sub(pos, s0 - 1), Style.font_opts("prose", { color = t.text.fg_primary, wrap = "words" }))
            end
            if bold ~= "" then
              ui.text(bold, Style.font_opts("prose", { color = t.text.fg_primary, weight = "bold", wrap = "words" }))
            end
            pos = s1 + 1
          end
        end
      else
        ui.box({
          id      = block.id .. "_ic_" .. line_idx .. "_" .. i,
          dir     = "row",
          padding = { l = Style.space(4), r = Style.space(4), t = 1, b = 1 },
          radius  = W.radius(ctx, "xs"),
          bg      = W.surface(t, "bg_well", "bg_card"),
          border  = { color = W.border_color(t, "subtle"), width = W.border_w(ctx, "hairline") },
        }, function()
          ui.text(seg, Style.font_opts("mono", { color = t.text.fg_accent, wrap = "none" }))
        end)
      end
    end
  end)
end

function M.render(block, ctx)
  local t = ctx.theme
  local pl = block.payload or {}
  local lines = split_lines(pl.text)

  local in_code = false
  local code_lang = ""
  local code_buf = {}
  local fence_idx = 0

  local function flush_code()
    if #code_buf == 0 then return end
    fence_idx = fence_idx + 1
    local idx = fence_idx
    local raw_code = table.concat(code_buf, "\n")
    local lang_lbl = (code_lang ~= "") and code_lang:upper() or "CODE"
    local r = W.radius(ctx, "md")
    local bw = W.border_w(ctx, "hairline")
    local bc = W.border_color(t, "subtle")

    ui.box({
      id      = block.id .. "_code_" .. idx,
      dir     = "col",
      width   = "grow",
      bg      = W.surface(t, "bg_well", "bg_card"),
      radius  = r,
      border  = { color = bc, width = bw },
      clip    = true,
      padding = 0,
      gap     = 0,
    }, function()
      ui.box({
        id      = block.id .. "_code_hdr_" .. idx,
        dir     = "row",
        width   = "grow",
        align_y = "center",
        bg      = W.surface(t, "bg_card"),
        radius  = { tl = r, tr = r, br = 0, bl = 0 },
        sheen   = t.sheen,
        padding = { l = Style.space(10), r = Style.space(8), t = Style.space(4), b = Style.space(4) },
        border  = { color = bc, width = { l = 0, r = 0, t = 0, b = bw } },
      }, function()
        ui.text(lang_lbl, Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
        ui.box({ id = block.id .. "_code_sp_" .. idx, width = "grow" }, function() end)
        W.button(block.id .. "_code_copy_" .. idx, Style.icon("copy", "▢") .. " Copy",
                 { role = "mono", color = t.text.fg_muted, size = 11 }, function()
          ui.set_clipboard(raw_code)
        end)
      end)
      ui.box({
        id      = block.id .. "_code_body_" .. idx,
        dir     = "col",
        width   = "grow",
        padding = { l = Style.space(10), r = Style.space(10), t = Style.space(8), b = Style.space(8) },
        gap     = Style.space(2),
      }, function()
        for _, cl in ipairs(code_buf) do
          ui.text(cl, Style.font_opts("mono", { color = t.text.fg_primary, wrap = "none" }))
        end
      end)
    end)
    code_buf = {}
    code_lang = ""
  end

  local line_idx = 0
  for _, line in ipairs(lines) do
    line_idx = line_idx + 1
    local idx = line_idx
    local lang = line:match("^%s*```(.*)$")
    if lang ~= nil then
      if in_code then
        flush_code()
        in_code = false
      else
        in_code = true
        code_lang = (lang or ""):gsub("^%s+", ""):gsub("%s+$", "")
      end
    elseif in_code then
      code_buf[#code_buf + 1] = line
    elseif line:match("^%s*#+%s") then
      local heading = line:gsub("^%s*#+%s+", "")
      ui.text(heading, Style.font_opts("display", { color = t.text.fg_accent, wrap = "words" }))
    elseif line:match("^%s*>%s?") then
      local quote = line:gsub("^%s*>%s?", "")
      ui.box({
        id      = block.id .. "_qt_" .. idx,
        dir     = "row",
        width   = "grow",
        padding = { l = Style.space(10), r = Style.space(6), t = Style.space(2), b = Style.space(2) },
        bg      = W.surface(t, "bg_well", "bg_card"),
        border  = { color = t.text.fg_accent, width = { l = W.border_w(ctx, "accent"), r = 0, t = 0, b = 0 } },
      }, function()
        ui.text(quote, Style.font_opts("prose", { color = t.text.fg_muted, weight = "italic", wrap = "words" }))
      end)
    elseif line:match("^%s*[%-%*]%s+") then
      local item = line:gsub("^%s*[%-%*]%s+", "")
      ui.box({
        id      = block.id .. "_li_" .. idx,
        dir     = "row",
        width   = "grow",
        gap     = Style.space(6),
        padding = { l = Style.space(8), r = 0, t = 0, b = 0 },
      }, function()
        ui.text("•", Style.font_opts("prose", { color = t.text.fg_accent, wrap = "none" }))
        render_inline(item, block, ctx, idx)
      end)
    elseif line:match("^%s*$") then
      -- blank line spacing handled by parent row_gap
    else
      render_inline(line, block, ctx, idx)
    end
  end
  if in_code then flush_code() end

  if pl.streaming then
    ui.text("▋", Style.font_opts("mono", { color = t.text.fg_accent, wrap = "none" }))
  end
end

return M
