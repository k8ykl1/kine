-- ui/lua/fonts/editorial.lua
-- Serif display/prose mix with crisp Fira Code monospace.

return {
  name  = "editorial",
  label = "Editorial Serif",

  spec = {
    sans         = "LiberationSans-Regular",
    sans_bold    = "LiberationSans-Bold",
    sans_italic  = "LiberationSans-Italic",
    mono         = "FiraCode-Regular",
    mono_bold    = "FiraCode-Bold",
    display      = "LiberationSerif-Regular",
    display_bold = "LiberationSerif-Bold",
  },

  roles = {
    prose   = { font = "sans",    weight = "normal", size_delta = 0,  line_height = 0, letter_spacing = 0 },
    mono    = { font = "mono",    weight = "normal", size_delta = -1, line_height = 0, letter_spacing = 0 },
    display = { font = "display", weight = "bold",   size_delta = 3,  line_height = 0, letter_spacing = 0 },
    section = { font = "sans",    weight = "bold",   size_delta = -3, line_height = 0, letter_spacing = 1 },
  },
}
