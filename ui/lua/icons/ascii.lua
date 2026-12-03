-- ui/lua/icons/ascii.lua
-- Pure 7-bit ASCII icon pack for maximum portability across any font.

return {
  name  = "ascii",
  label = "Pure ASCII",

  glyphs = {
    channel          = "#",
    dm               = "@",
    bot              = "[B]",
    rail_open        = "[>]",
    rail_close       = "[<]",
    palette          = "[K]",
    inspector        = "[i]",
    style            = "[*]",
    send             = "->",
    approve          = "[+]",
    approve_session  = "[++]",
    deny             = "[x]",
    kill             = "[!]",
    copy             = "[c]",
    expand           = ">",
    collapse         = "v",
    plus             = "+",
    delete           = "x",
    warn             = "!",
    cron             = "[T]",
    fsnotify         = "[F]",
    webhook          = "[W]",
    status_idle      = ".",
    status_thinking  = "~",
    status_running   = "*",
    status_approval  = "?",
    status_error     = "!",
  },
}
