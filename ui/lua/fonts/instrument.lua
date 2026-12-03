-- ui/lua/fonts/instrument.lua
-- Default typography profile: crisp UI prose, developer monospace, and tracked
-- display headers. Missing fonts fall back cleanly in C without crashing.

return {
  name  = "instrument",
  label = "Instrument Stack",

  spec = {
    sans         = "AdwaitaSans-Regular",
    sans_bold    = "LiberationSans-Bold",
    sans_italic  = "AdwaitaSans-Italic",
    mono         = "JetBrainsMonoNerdFontMono-Regular",
    mono_bold    = "JetBrainsMonoNerdFontMono-Bold",
    display      = "AdwaitaSans-Regular",
    display_bold = "LiberationSans-Bold",
  },

  roles = {
    prose   = { font = "sans",    weight = "normal", size_delta = 0,  line_height = 0, letter_spacing = 0 },
    mono    = { font = "mono",    weight = "normal", size_delta = -1, line_height = 0, letter_spacing = 0 },
    display = { font = "display", weight = "bold",   size_delta = 2,  line_height = 0, letter_spacing = 0 },
    section = { font = "display", weight = "bold",   size_delta = -3, line_height = 0, letter_spacing = 1 },
  },
}
