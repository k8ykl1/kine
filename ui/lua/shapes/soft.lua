-- ui/lua/shapes/soft.lua
-- Softly rounded cards, pills, and modals with generous breathing room.

return {
  name  = "soft",
  label = "Soft Tactile",

  radius = {
    xs   = 4,
    sm   = 8,
    md   = 10,
    lg   = 14,
    pill = 99,
  },

  border = {
    hairline = 1,
    focus    = 2,
    accent   = 3,
    divider  = 1,
  },

  spacing_scale = 1.15,
}
