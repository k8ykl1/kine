-- ui/lua/ipc.lua
-- Wire layer: pure-Lua JSON encoder/decoder (no external deps) plus a thin
-- wrapper around the host `ipc.send` / `ipc.on` API. Routes RPC responses by
-- `id` and pushed notifications to state reducers.

local State = require("state")

local M = {}

M.handlers = M.handlers or {}
M.pending  = M.pending  or {}

-- ---------------------------------------------------------------------------
-- JSON encoding
-- ---------------------------------------------------------------------------

local function encode_string(s)
  s = s:gsub("\\", "\\\\")
  s = s:gsub('"', '\\"')
  s = s:gsub("\n", "\\n")
  s = s:gsub("\r", "\\r")
  s = s:gsub("\t", "\\t")
  s = s:gsub("[%z\1-\31]", function(c)
    return string.format("\\u%04x", string.byte(c))
  end)
  return '"' .. s .. '"'
end

local function is_array(t)
  local n = 0
  for k in pairs(t) do
    if type(k) ~= "number" then return false end
    n = n + 1
  end
  return n > 0 and n == #t
end

local encode_value

local function encode_table(t)
  if is_array(t) then
    local parts = {}
    for i = 1, #t do parts[i] = encode_value(t[i]) end
    return "[" .. table.concat(parts, ",") .. "]"
  end
  local parts = {}
  for k, v in pairs(t) do
    parts[#parts + 1] = encode_string(tostring(k)) .. ":" .. encode_value(v)
  end
  return "{" .. table.concat(parts, ",") .. "}"
end

encode_value = function(v)
  local t = type(v)
  if v == nil then
    return "null"
  elseif t == "boolean" then
    return v and "true" or "false"
  elseif t == "number" then
    if v ~= v or v == math.huge or v == -math.huge then
      return "null"
    elseif v == math.floor(v) and v < 1e15 and v > -1e15 then
      return string.format("%d", v)
    end
    return string.format("%.14g", v)
  elseif t == "string" then
    return encode_string(v)
  elseif t == "table" then
    return encode_table(v)
  end
  return "null"
end

function M.encode(v) return encode_value(v) end

-- ---------------------------------------------------------------------------
-- JSON decoding (recursive descent)
-- ---------------------------------------------------------------------------

local function utf8enc(n)
  if n < 0x80 then
    return string.char(n)
  elseif n < 0x800 then
    return string.char(0xC0 + math.floor(n / 0x40), 0x80 + (n % 0x40))
  elseif n < 0x10000 then
    return string.char(0xE0 + math.floor(n / 0x1000),
                       0x80 + (math.floor(n / 0x40) % 0x40),
                       0x80 + (n % 0x40))
  end
  return string.char(0xF0 + math.floor(n / 0x40000),
                     0x80 + (math.floor(n / 0x1000) % 0x40),
                     0x80 + (math.floor(n / 0x40) % 0x40),
                     0x80 + (n % 0x40))
end

local function decode(str)
  local pos, len = 1, #str
  local parse_value

  local function skip_ws()
    while pos <= len do
      local c = str:sub(pos, pos)
      if c == " " or c == "\t" or c == "\n" or c == "\r" then
        pos = pos + 1
      else
        break
      end
    end
  end

  local function parse_string()
    pos = pos + 1 -- opening quote
    local buf = {}
    while pos <= len do
      local c = str:sub(pos, pos)
      if c == '"' then
        pos = pos + 1
        return table.concat(buf)
      elseif c == "\\" then
        pos = pos + 1
        local e = str:sub(pos, pos)
        if e == "n" then buf[#buf + 1] = "\n"
        elseif e == "t" then buf[#buf + 1] = "\t"
        elseif e == "r" then buf[#buf + 1] = "\r"
        elseif e == "b" then buf[#buf + 1] = "\b"
        elseif e == "f" then buf[#buf + 1] = "\f"
        elseif e == "/" then buf[#buf + 1] = "/"
        elseif e == "\\" then buf[#buf + 1] = "\\"
        elseif e == '"' then buf[#buf + 1] = '"'
        elseif e == "u" then
          local hex = str:sub(pos + 1, pos + 4)
          local n = tonumber(hex, 16) or 0
          pos = pos + 4
          if n >= 0xD800 and n <= 0xDBFF and str:sub(pos + 1, pos + 2) == "\\u" then
            local hex2 = str:sub(pos + 3, pos + 6)
            local n2 = tonumber(hex2, 16) or 0
            pos = pos + 6
            n = 0x10000 + (n - 0xD800) * 0x400 + (n2 - 0xDC00)
          end
          buf[#buf + 1] = utf8enc(n)
        else
          buf[#buf + 1] = e
        end
        pos = pos + 1
      else
        buf[#buf + 1] = c
        pos = pos + 1
      end
    end
    error("unterminated string")
  end

  local function parse_number()
    local start = pos
    while pos <= len do
      local c = str:sub(pos, pos)
      if c:match("[%d%+%-.eE]") then pos = pos + 1 else break end
    end
    return tonumber(str:sub(start, pos - 1))
  end

  local function parse_array()
    pos = pos + 1 -- [
    local arr = {}
    skip_ws()
    if str:sub(pos, pos) == "]" then pos = pos + 1; return arr end
    while true do
      arr[#arr + 1] = parse_value()
      skip_ws()
      local c = str:sub(pos, pos)
      if c == "," then pos = pos + 1
      elseif c == "]" then pos = pos + 1; break
      else error("expected , or ] at " .. pos) end
      skip_ws()
    end
    return arr
  end

  local function parse_object()
    pos = pos + 1 -- {
    local obj = {}
    skip_ws()
    if str:sub(pos, pos) == "}" then pos = pos + 1; return obj end
    while true do
      skip_ws()
      local key = parse_string()
      skip_ws()
      if str:sub(pos, pos) ~= ":" then error("expected : at " .. pos) end
      pos = pos + 1
      obj[key] = parse_value()
      skip_ws()
      local c = str:sub(pos, pos)
      if c == "," then pos = pos + 1
      elseif c == "}" then pos = pos + 1; break
      else error("expected , or } at " .. pos) end
    end
    return obj
  end

  parse_value = function()
    skip_ws()
    local c = str:sub(pos, pos)
    if c == "{" then return parse_object()
    elseif c == "[" then return parse_array()
    elseif c == '"' then return parse_string()
    elseif c == "t" then pos = pos + 4; return true
    elseif c == "f" then pos = pos + 5; return false
    elseif c == "n" then pos = pos + 4; return nil
    elseif c:match("[%-%d]") then return parse_number()
    end
    error("unexpected char '" .. tostring(c) .. "' at " .. pos)
  end

  local v = parse_value()
  return v
end

function M.decode(s) return decode(s) end

-- ---------------------------------------------------------------------------
-- Host ipc wrapper
-- ---------------------------------------------------------------------------

M.pending        = M.pending        or {}  -- id -> on_result callback
M.pending_method = M.pending_method or {}  -- id -> originating method name
M.pending_ctx    = M.pending_ctx    or {}  -- id -> params context (channel_id, ...)

-- All RPC sends MUST go through here so responses can be auto-routed by method.
function M.send(method, params, on_result)
  if not (ipc and ipc.send) then return nil, "ipc unavailable" end
  params = params or {}
  local id = ipc.send(method, params)
  if id ~= nil then
    M.pending_method[id] = method
    M.pending_ctx[id] = params
    if on_result then M.pending[id] = on_result end
  end
  return id
end

-- Register a handler for a pushed notification (method) or internal event.
-- Method events arrive via harness.on_ipc_message -> handle_line; internal
-- events ("connected"/"disconnected") arrive only via host ipc.on, so we
-- register a decoding wrapper for those (avoids double dispatch).
function M.on(event, fn)
  M.handlers[event] = fn
  if (event == "connected" or event == "disconnected") and ipc and ipc.on then
    ipc.on(event, function(raw)
      local ok, msg = pcall(M.decode, raw)
      if ok and type(msg) == "table" then
        pcall(fn, msg.params or {})
      else
        pcall(fn, {})
      end
    end)
  end
end

function M.is_connected()
  return (ipc and ipc.is_connected and ipc.is_connected()) and true or false
end

-- ---------------------------------------------------------------------------
-- Message normalisation + routing
-- ---------------------------------------------------------------------------

local function normalize_block(b)
  if type(b) ~= "table" then return b end
  if type(b.payload) ~= "table" and type(b.payload_json) == "string" then
    local ok, pl = pcall(M.decode, b.payload_json)
    if ok and type(pl) == "table" then b.payload = pl end
  end
  if type(b.payload) ~= "table" then b.payload = {} end
  return b
end

local function normalize_message(m, channel_id)
  if type(m) ~= "table" then return m end
  m.channel_id = m.channel_id or channel_id
  if type(m.blocks) == "table" then
    for i, b in ipairs(m.blocks) do m.blocks[i] = normalize_block(b) end
  end
  return m
end

-- ---------------------------------------------------------------------------
-- RPC result routing (keyed by the originating method)
-- ---------------------------------------------------------------------------

local function route_result(method, res, ctx)
  res = type(res) == "table" and res or {}
  local data = State.get()

  if method == "channel.list" then
    State.set_channels(res.channels or {})
    if not data.active_channel_id and #data.channels > 0 then
      data.active_channel_id = data.channels[1].id
    end
    local cid = data.active_channel_id
    if cid then
      M.send("channel.history", { channel_id = cid, limit = 100 })
      M.send("trigger.list", { channel_id = cid })
    end

  elseif method == "channel.create" then
    local ch = res.channel
    if type(ch) == "table" and ch.id then
      local found = false
      for _, c in ipairs(data.channels) do
        if c.id == ch.id then found = true end
      end
      if not found then data.channels[#data.channels + 1] = ch end
      data.active_channel_id = ch.id
      data.create_modal = false
      data.create_name = ""
      data.create_bots = {}
      M.send("channel.history", { channel_id = ch.id, limit = 100 })
      M.send("trigger.list", { channel_id = ch.id })
    end

  elseif method == "bot.list" or method == "bot.reload" then
    State.set_bots(res.bots or {})

  elseif method == "channel.history" then
    local cid = ctx.channel_id or res.channel_id or data.active_channel_id
    local msgs = res.messages or {}
    for _, m in ipairs(msgs) do normalize_message(m, cid) end
    State.set_messages(cid, msgs)

  elseif method == "trigger.list" then
    local cid = ctx.channel_id or res.channel_id or data.active_channel_id
    State.set_triggers(cid, res.triggers or {})

  elseif method == "channel.set_trust_override" then
    local cid, bid, mode = ctx.channel_id, ctx.bot_id, ctx.trust_mode
    if cid and bid and mode then
      data.trust_overrides[cid] = data.trust_overrides[cid] or {}
      data.trust_overrides[cid][bid] = mode
    end

  elseif method == "trigger.create" or method == "trigger.delete" then
    local cid = ctx.channel_id or data.active_channel_id
    if cid then M.send("trigger.list", { channel_id = cid }) end

  elseif method == "tool.approve" then
    local b = data.approvals[ctx.approval_id]
    if b and type(b.payload) == "table" then
      b.payload.status = ctx.decision
      b.payload.note = ctx.note or ""
    end
  end
end

function M.handle_line(line)
  if type(line) ~= "string" then return end
  local ok, msg = pcall(M.decode, line)
  if not ok or type(msg) ~= "table" then
    if host then host.log("warn", "ipc decode error: " .. tostring(msg)) end
    return
  end
  if msg.id ~= nil and (msg.result ~= nil or msg.error ~= nil) then
    local method = M.pending_method[msg.id]
    local ctx = M.pending_ctx[msg.id] or {}
    if msg.error ~= nil then
      local emsg = msg.error
      if type(emsg) == "table" then emsg = emsg.message or M.encode(emsg) end
      State.set_last_error(tostring(emsg))
    elseif method then
      local rok, rerr = pcall(route_result, method, msg.result, ctx)
      if not rok and host then host.log("warn", "route_result error: " .. tostring(rerr)) end
    end
    local cb = M.pending[msg.id]
    if cb then pcall(cb, msg.result, msg.error) end
    M.pending[msg.id] = nil
    M.pending_method[msg.id] = nil
    M.pending_ctx[msg.id] = nil
    return
  end
  if msg.method then
    local h = M.handlers[msg.method]
    if h then pcall(h, msg.params or {}) end
  end
end

function M.init()
  M.on("channel:message", function(p)
    local m = normalize_message(p.message or p, p.channel_id)
    if type(m) == "table" then State.upsert_message(m) end
  end)

  M.on("bot:status", function(p)
    State.set_bot_status(p.bot_id, p)
  end)

  M.on("tool:output", function(p)
    State.append_output(p.block_id, p.stream, p.chunk, p.seq, p.done, p.exit_code)
  end)

  M.on("approval:requested", function(p)
    State.upsert_approval_request(p)
  end)

  M.on("connected", function()
    State.set_connected(true)
    M.send("channel.list", {})
    M.send("bot.list", {})
  end)

  M.on("disconnected", function()
    State.set_connected(false)
  end)
end

return M