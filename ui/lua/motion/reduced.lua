-- ui/lua/motion/reduced.lua
-- Zero-animation reduced motion profile (instant state changes, no pulse).

return {
  name  = "reduced",
  label = "Reduced Motion",

  hover_ms = 0,
  modal_ms = 0,
  pulse_ms = 0,
  reduced  = true,
}
