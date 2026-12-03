-- ui/lua/themes/oscilloscope.lua
-- Built-in Phosphor Scope theme: CRT graticule dark green with phosphor #00FF66 accent.

return {
  name = "oscilloscope",
  label = "Phosphor Scope",
  sheen = "#00FF6614",

  surface = {
    bg_chassis   = "#060A07FF",
    bg_rail      = "#080E09FF",
    bg_main      = "#0B120DFF",
    bg_inspector = "#080E09FF",
    bg_well      = "#040705FF",
    bg_card      = "#0F1A12FF",
    bg_input     = "#050906FF",
    bg_hover     = "#15261AFF",
    bg_active    = "#0B331BFF",
    bg_modal     = "#0D1710FF",
    bg_badge     = "#132218FF",
  },

  text = {
    fg_primary = "#D9FBE4FF",
    fg_muted   = "#7DB890FF",
    fg_dim     = "#447353FF",
    fg_accent  = "#00FF66FF",
    btn_text   = "#060A07FF",
    fg_danger  = "#FF5E6CFF",
    fg_success = "#00FF66FF",
    fg_warn    = "#FFB800FF",
  },

  status = {
    idle             = "#447353FF",
    thinking         = "#FFB800FF",
    tool_running     = "#00FF66FF",
    waiting_approval = "#FFB800FF",
    error            = "#FF5E6CFF",
  },

  diff = {
    diff_add_bg  = "#082A14FF",
    diff_add_fg  = "#4DFF94FF",
    diff_del_bg  = "#2B1014FF",
    diff_del_fg  = "#FF7A85FF",
    diff_hunk_fg = "#00FF66FF",
  },

  border = {
    subtle = "#1A3020FF",
    strong = "#274730FF",
    focus  = "#00FF66FF",
    warn   = "#FFB80088",
  },

  radius = {
    sm = 3,
    md = 5,
    lg = 7,
  },
}
