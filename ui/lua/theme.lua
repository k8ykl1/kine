-- ui/lua/theme.lua
-- Backwards-compatible wrapper over ui/lua/style.lua so existing callers and
-- docs work unchanged while the 5-pillar engine handles themes, shapes, fonts,
-- icons, motion, and density presets.

local Style = require("style")

local M = {}

function M.load(name)        return Style.load_theme(name) end
function M.reload()          return Style.reload() end
function M.init()            return Style.init() end
function M.set_density(p)    return Style.set_density(p) end
function M.set_theme(name)   return Style.set("themes", name) end
function M.density()         return Style.resolved().density end
function M.current()         return Style.resolved().theme end
function M.preset()          return Style.resolved().preset end
function M.resolved()        return Style.resolved() end
function M.list()            return Style.list("themes") end

return M
