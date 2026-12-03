-- ui/lua/themes/discord_dark.lua
-- Built-in default theme (Discord-inspired dark palette).
-- Semantic token schema consumed by ui/lua/theme.lua and the block renderers.
-- Colors are "#RRGGBBAA" strings as required by the C-to-Lua ui.* API.

return {
  name = "discord_dark",

  surface = {
    bg_rail      = "#2F3136FF",
    bg_main      = "#36393FFF",
    bg_inspector = "#2F3136FF",
    bg_card      = "#40444BFF",
    bg_input     = "#40444BFF",
    bg_hover     = "#3A3D44FF",
    bg_active    = "#4752C4FF",
    bg_modal     = "#202225FF",
  },

  text = {
    fg_primary = "#DCDDDEFF",
    fg_muted   = "#A3A6ADFF",
    fg_dim     = "#72767DFF",
    fg_accent  = "#7289DAFF",
    fg_danger  = "#ED4245FF",
    fg_success = "#43B581FF",
    fg_warn    = "#FAA81AFF",
  },

  status = {
    idle             = "#747F8DFF",
    thinking         = "#FAA81AFF",
    tool_running     = "#3BA55DFF",
    waiting_approval = "#E67E22FF",
    error            = "#ED4245FF",
  },

  diff = {
    diff_add_bg   = "#1A3A2AFF",
    diff_add_fg   = "#7CE38BFF",
    diff_del_bg   = "#3A1A1EFF",
    diff_del_fg   = "#FF7B72FF",
    diff_hunk_fg  = "#79C0FFFF",
  },

  border = {
    subtle = "#4A4E57FF",
  },

  radius = {
    sm = 4,
    md = 8,
    lg = 12,
  },
}