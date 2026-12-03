-- ui/lua/shapes/brutalist.lua
-- Zero-radius brutalist geometry with bold 2px borders.

return {
  name  = "brutalist",
  label = "Brutalist Grid",

  radius = {
    xs   = 0,
    sm   = 0,
    md   = 0,
    lg   = 0,
    pill = 0,
  },

  border = {
    hairline = 2,
    focus    = 2,
    accent   = 3,
    divider  = 2,
  },

  spacing_scale = 0.9,
}
