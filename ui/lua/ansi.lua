-- ui/lua/ansi.lua
-- Minimal ANSI SGR (CSI ... m) parser. Converts a string into a list of
-- styled segments: { text, fg, bg, bold }. fg/bg are "#RRGGBBAA" strings.
-- Non-SGR escape sequences are stripped.

local M = {}

local ESC = "\27"

local BASE = {
  [30] = "#000000FF", [31] = "#CD3131FF", [32] = "#0DBC79FF", [33] = "#E5E510FF",
  [34] = "#2472C8FF", [35] = "#BC3FBCFF", [36] = "#11A8CDFF", [37] = "#E5E5E5FF",
  [90] = "#666666FF", [91] = "#F14C4CFF", [92] = "#23D18BFF", [93] = "#F5F543FF",
  [94] = "#3B8EEAFF", [95] = "#D670D6FF", [96] = "#29B8DBFF", [97] = "#FFFFFFFF",
}

local CUBE = { 0x00, 0x5F, 0x87, 0xAF, 0xD7, 0xFF }

local function ansi256(n)
  if n < 0 then return nil end
  if n < 16 then
    local codes = { 30, 31, 32, 33, 34, 35, 36, 37, 90, 91, 92, 93, 94, 95, 96, 97 }
    return BASE[codes[n + 1]]
  elseif n < 232 then
    local m = n - 16
    local r = CUBE[math.floor(m / 36) + 1]
    local g = CUBE[math.floor(m / 6) % 6 + 1]
    local b = CUBE[m % 6 + 1]
    return string.format("#%02X%02X%02XFF", r, g, b)
  elseif n < 256 then
    local v = 8 + (n - 232) * 10
    return string.format("#%02X%02X%02XFF", v, v, v)
  end
  return nil
end

function M.strip(s)
  if type(s) ~= "string" then return "" end
  s = s:gsub(ESC .. "%[[%d;]*m", "")
  s = s:gsub(ESC .. "%[[%d;]*[A-Za-z]", "")
  return s
end

function M.parse(s)
  local segs = {}
  if type(s) ~= "string" or s == "" then return segs end

  local fg, bg, bold = nil, nil, false
  local buf = {}
  local i, len = 1, #s

  local function flush()
    if #buf > 0 then
      segs[#segs + 1] = { text = table.concat(buf), fg = fg, bg = bg, bold = bold }
      buf = {}
    end
  end

  local function apply_sgr(paramstr)
    local params = {}
    for p in (paramstr .. ";"):gmatch("(.-);") do
      params[#params + 1] = tonumber(p) or 0
    end
    local idx = 1
    while idx <= #params do
      local n = params[idx]
      if n == 0 then
        fg, bg, bold = nil, nil, false
      elseif n == 1 then
        bold = true
      elseif n == 22 then
        bold = false
      elseif n == 39 then
        fg = nil
      elseif n == 49 then
        bg = nil
      elseif (n >= 30 and n <= 37) or (n >= 90 and n <= 97) then
        fg = BASE[n]
      elseif (n >= 40 and n <= 47) or (n >= 100 and n <= 107) then
        bg = BASE[n - 10]
      elseif n == 38 or n == 48 then
        if params[idx + 1] == 5 then
          local hex = ansi256(params[idx + 2])
          if n == 38 then fg = hex else bg = hex end
          idx = idx + 2
        elseif params[idx + 1] == 2 then
          local r, g, b = params[idx + 2] or 0, params[idx + 3] or 0, params[idx + 4] or 0
          local hex = string.format("#%02X%02X%02XFF", r, g, b)
          if n == 38 then fg = hex else bg = hex end
          idx = idx + 4
        end
      end
      idx = idx + 1
    end
  end

  while i <= len do
    local c = s:sub(i, i)
    if c == ESC and s:sub(i + 1, i + 1) == "[" then
      local k = i + 2
      while k <= len do
        local ch = s:sub(k, k)
        if ch == "m" then break end
        if not ch:match("[%d;]") then break end
        k = k + 1
      end
      if s:sub(k, k) == "m" then
        flush()
        apply_sgr(s:sub(i + 2, k - 1))
        i = k + 1
      else
        buf[#buf + 1] = c
        i = i + 1
      end
    else
      buf[#buf + 1] = c
      i = i + 1
    end
  end
  flush()
  return segs
end

return M