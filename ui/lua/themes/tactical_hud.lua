-- ui/lua/themes/tactical_hud.lua
-- Built-in Tactical HUD theme: obsidian avionics glass with amber telemetry accent.

return {
  name = "tactical_hud",
  label = "Tactical HUD",
  sheen = "#FFB00014",

  surface = {
    bg_chassis   = "#060A0DFF",
    bg_rail      = "#080D11FF",
    bg_main      = "#0C1318FF",
    bg_inspector = "#080D11FF",
    bg_well      = "#05080BFF",
    bg_card      = "#101A21FF",
    bg_input     = "#060A0DFF",
    bg_hover     = "#16232CFF",
    bg_active    = "#2A210AFF",
    bg_modal     = "#0E161CFF",
    bg_badge     = "#152129FF",
  },

  text = {
    fg_primary = "#E6EDF3FF",
    fg_muted   = "#8FA1B3FF",
    fg_dim     = "#526373FF",
    fg_accent  = "#FFB000FF",
    btn_text   = "#060A0DFF",
    fg_danger  = "#F87171FF",
    fg_success = "#34D399FF",
    fg_warn    = "#FBBF24FF",
  },

  status = {
    idle             = "#526373FF",
    thinking         = "#FBBF24FF",
    tool_running     = "#34D399FF",
    waiting_approval = "#FFB000FF",
    error            = "#F87171FF",
  },

  diff = {
    diff_add_bg  = "#0C291FFF",
    diff_add_fg  = "#34D399FF",
    diff_del_bg  = "#2D1215FF",
    diff_del_fg  = "#F87171FF",
    diff_hunk_fg = "#FFB000FF",
  },

  border = {
    subtle = "#1C2A35FF",
    strong = "#293C4BFF",
    focus  = "#FFB000FF",
    warn   = "#FFB00088",
  },

  radius = {
    sm = 2,
    md = 4,
    lg = 6,
  },
}
