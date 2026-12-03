-- ui/lua/motion.lua
-- Motion helpers driven by host.now_ms() and the active motion profile.

local M = {}

local tracks = {}

local function now_ms()
  if host and host.now_ms then
    local ok, v = pcall(host.now_ms)
    if ok and type(v) == "number" then return v end
  end
  return 0
end

local function clamp(x, lo, hi)
  if x < lo then return lo end
  if x > hi then return hi end
  return x
end

local function ease_out(t)
  local inv = 1 - t
  return 1 - inv * inv
end

-- Returns an eased [0..1] progress value for a named state toggle.
function M.track(key, active, duration_ms, profile)
  if (profile and profile.reduced) or (duration_ms or 0) <= 0 then
    tracks[key] = nil
    return active and 1 or 0
  end
  local now = now_ms()
  local target = active and 1 or 0
  local st = tracks[key]
  if not st then
    st = { cur = target, from = target, to = target, t0 = now }
    tracks[key] = st
    return target
  end
  if st.to ~= target then
    st.from = st.cur
    st.to = target
    st.t0 = now
  end
  if st.cur == st.to then return st.cur end
  local raw = clamp((now - st.t0) / duration_ms, 0, 1)
  local e = ease_out(raw)
  st.cur = st.from + (st.to - st.from) * e
  if raw >= 1 then st.cur = st.to end
  return st.cur
end

local function parse_hex(c)
  if type(c) ~= "string" then return 0, 0, 0, 255 end
  local h = c:sub(1, 1) == "#" and c:sub(2) or c
  if #h == 6 then h = h .. "FF" end
  if #h ~= 8 then return 0, 0, 0, 255 end
  return tonumber(h:sub(1, 2), 16) or 0,
         tonumber(h:sub(3, 4), 16) or 0,
         tonumber(h:sub(5, 6), 16) or 0,
         tonumber(h:sub(7, 8), 16) or 255
end

-- Linearly interpolates two "#RRGGBBAA" colors by t in [0..1].
function M.lerp_color(a, b, t)
  if t <= 0 then return a end
  if t >= 1 then return b end
  local r1, g1, b1, a1 = parse_hex(a)
  local r2, g2, b2, a2 = parse_hex(b)
  local r = math.floor(r1 + (r2 - r1) * t + 0.5)
  local g = math.floor(g1 + (g2 - g1) * t + 0.5)
  local bl = math.floor(b1 + (b2 - b1) * t + 0.5)
  local al = math.floor(a1 + (a2 - a1) * t + 0.5)
  return string.format("#%02X%02X%02X%02X", r, g, bl, al)
end

-- Returns a smooth [0..1] pulse phase for active status indicators.
function M.pulse(profile)
  if not profile or profile.reduced or (profile.pulse_ms or 0) <= 0 then
    return 1.0
  end
  local p = (now_ms() % profile.pulse_ms) / profile.pulse_ms
  return 0.55 + 0.45 * math.sin(p * math.pi * 2)
end

return M
