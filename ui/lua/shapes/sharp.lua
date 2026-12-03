-- ui/lua/shapes/sharp.lua
-- Industrial sharp corners with crisp 1px structural seams.

return {
  name  = "sharp",
  label = "Sharp Industrial",

  radius = {
    xs   = 0,
    sm   = 2,
    md   = 2,
    lg   = 4,
    pill = 2,
  },

  border = {
    hairline = 1,
    focus    = 1,
    accent   = 2,
    divider  = 1,
  },

  spacing_scale = 0.95,
}
