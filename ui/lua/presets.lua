-- ui/lua/presets.lua
-- The 3 fixed density presets. Values map 1:1 to TASKS_KILOCODE.md KC-1.

local M = {}

M.order = { "compact", "comfortable", "zen" }

M.compact = {
  show_rail          = true,
  show_inspector     = false,
  row_gap            = 2,
  msg_padding        = 4,
  font_size          = 13,
  auto_collapse_tools = true,
  single_line_meta   = true,
}

M.comfortable = {
  show_rail          = true,
  show_inspector     = false,
  row_gap            = 8,
  msg_padding        = 10,
  font_size          = 15,
  auto_collapse_tools = false,
  single_line_meta   = false,
}

M.zen = {
  show_rail          = false,
  show_inspector     = false,
  row_gap            = 10,
  msg_padding        = 12,
  font_size          = 15,
  auto_collapse_tools = false,
  single_line_meta   = false,
}

return M