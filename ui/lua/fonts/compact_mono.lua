-- ui/lua/fonts/compact_mono.lua
-- Terminal-first monospace typography across every role.

return {
  name  = "compact_mono",
  label = "Full Monospace",

  spec = {
    sans         = "JetBrainsMonoNerdFontMono-Regular",
    sans_bold    = "JetBrainsMonoNerdFontMono-Bold",
    sans_italic  = "JetBrainsMonoNerdFontMono-Italic",
    mono         = "JetBrainsMonoNerdFontMono-Regular",
    mono_bold    = "JetBrainsMonoNerdFontMono-Bold",
    display      = "JetBrainsMonoNerdFontMono-Bold",
    display_bold = "JetBrainsMonoNerdFontMono-Bold",
  },

  roles = {
    prose   = { font = "mono",    weight = "normal", size_delta = -1, line_height = 0, letter_spacing = 0 },
    mono    = { font = "mono",    weight = "normal", size_delta = -1, line_height = 0, letter_spacing = 0 },
    display = { font = "display", weight = "bold",   size_delta = 1,  line_height = 0, letter_spacing = 0 },
    section = { font = "mono",    weight = "bold",   size_delta = -3, line_height = 0, letter_spacing = 1 },
  },
}
