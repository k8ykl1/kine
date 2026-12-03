-- ui/lua/themes/solarized_dark.lua
-- Built-in alternate theme (Solarized Dark palette).
-- Same semantic token schema as discord_dark.lua.

return {
  name = "solarized_dark",

  surface = {
    bg_rail      = "#073642FF",
    bg_main      = "#002B36FF",
    bg_inspector = "#073642FF",
    bg_card      = "#08404CFF",
    bg_input     = "#073642FF",
    bg_hover     = "#0C4A5AFF",
    bg_active    = "#268BD2FF",
    bg_modal     = "#001F27FF",
  },

  text = {
    fg_primary = "#EEE8D5FF",
    fg_muted   = "#93A1A1FF",
    fg_dim     = "#586E75FF",
    fg_accent  = "#268BD2FF",
    fg_danger  = "#DC322FFF",
    fg_success = "#859900FF",
    fg_warn    = "#B58900FF",
  },

  status = {
    idle             = "#586E75FF",
    thinking         = "#B58900FF",
    tool_running     = "#859900FF",
    waiting_approval = "#CB4B16FF",
    error            = "#DC322FFF",
  },

  diff = {
    diff_add_bg   = "#0A3A1AFF",
    diff_add_fg   = "#859900FF",
    diff_del_bg   = "#3A0A0AFF",
    diff_del_fg   = "#DC322FFF",
    diff_hunk_fg  = "#268BD2FF",
  },

  border = {
    subtle = "#0C5A6AFF",
  },

  radius = {
    sm = 4,
    md = 8,
    lg = 12,
  },
}