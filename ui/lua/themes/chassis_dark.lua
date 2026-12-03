-- ui/lua/themes/chassis_dark.lua
-- Default theme ("Dark Chassis"): precision anodized instrument surfaces,
-- Precision Cobalt accent (#4C9AFF), crisp 1px seams, and recessed wells.

return {
  name = "chassis_dark",
  label = "Dark Chassis",
  sheen = "#FFFFFF10",

  surface = {
    bg_chassis   = "#0B0D11FF",
    bg_rail      = "#101318FF",
    bg_main      = "#14181FFF",
    bg_inspector = "#101318FF",
    bg_well      = "#090B0EFF",
    bg_card      = "#191E27FF",
    bg_input     = "#0B0E12FF",
    bg_hover     = "#202734FF",
    bg_active    = "#1D2A3DFF",
    bg_modal     = "#161B23FF",
    bg_badge     = "#1F2633FF",
  },

  text = {
    fg_primary = "#E6E9EFFF",
    fg_muted   = "#959CA8FF",
    fg_dim     = "#5D6470FF",
    fg_accent  = "#4C9AFFFF",
    btn_text   = "#090C11FF",
    fg_danger  = "#E06C75FF",
    fg_success = "#4EAA76FF",
    fg_warn    = "#E0A546FF",
  },

  status = {
    idle             = "#5D6470FF",
    thinking         = "#E0A546FF",
    tool_running     = "#4EAA76FF",
    waiting_approval = "#D9822BFF",
    error            = "#E06C75FF",
  },

  diff = {
    diff_add_bg  = "#13261BFF",
    diff_add_fg  = "#6BC48EFF",
    diff_del_bg  = "#2B1518FF",
    diff_del_fg  = "#E07A82FF",
    diff_hunk_fg = "#4C9AFFFF",
  },

  border = {
    subtle = "#222834FF",
    strong = "#313B4BFF",
    focus  = "#4C9AFFFF",
    warn   = "#D9822B88",
  },

  radius = {
    sm = 4,
    md = 6,
    lg = 8,
  },
}
