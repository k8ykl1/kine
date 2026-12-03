-- ui/lua/shapes/precision.lua
-- Default shape profile: subtle machined corners and 1px hairline seams.

return {
  name  = "precision",
  label = "Precision Instrument",

  radius = {
    xs   = 2,
    sm   = 4,
    md   = 6,
    lg   = 8,
    pill = 99,
  },

  border = {
    hairline = 1,
    focus    = 1,
    accent   = 2,
    divider  = 1,
  },

  spacing_scale = 1.0,
}
