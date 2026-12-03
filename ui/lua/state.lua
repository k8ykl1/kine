-- ui/lua/state.lua
-- Central UI state store. Preserved across hot-reloads via the
-- `_G.__HARNESS_STATE` guard so live theme/Lua edits never drop UI state.

local M = {}

local function default_state()
  return {
    connected         = false,
    channels          = {},   -- array of channel objects
    bots              = {},   -- array of bot objects
    bot_status        = {},   -- [bot_id] = { state, tokens_in, tokens_out, error, channel_id }
    active_channel_id = nil,
    messages          = {},   -- [channel_id] = { message, ... }
    blocks            = {},   -- [message_id] = { block, ... }
    approvals         = {},   -- [approval_id] = block
    triggers          = {},   -- [channel_id] = { trigger, ... }
    trust_overrides   = {},   -- [channel_id] = { [bot_id] = mode }
    inspector         = false,
    palette_open      = false,
    palette_query     = "",
    palette_index     = 1,
    draft             = "",
    collapsed         = {},   -- [block_id] = true
    density           = "comfortable",
    theme_name        = "chassis_dark",
    shape_name        = "precision",
    font_name         = "instrument",
    icon_name         = "geometric",
    motion_name       = "snappy",
    rail_collapsed    = false,
    style_open        = false,
    last_error        = "",   -- last RPC error string, shown in the banner
    create_modal      = false, -- channel/DM creation prompt open
    create_kind       = "channel",
    create_name       = "",
    create_bots       = {},   -- selected bot ids for a DM
  }
end

if type(_G.__HARNESS_STATE) ~= "table" then
  _G.__HARNESS_STATE = default_state()
end

M.data = _G.__HARNESS_STATE

-- Backfill any fields added since the state was first created.
for k, v in pairs(default_state()) do
  if M.data[k] == nil then M.data[k] = v end
end

function M.get() return M.data end

function M.set_connected(b) M.data.connected = b and true or false end

function M.set_channels(list)
  M.data.channels = type(list) == "table" and list or {}
  if not M.data.active_channel_id and #M.data.channels > 0 then
    M.data.active_channel_id = M.data.channels[1].id
  end
end

function M.set_bots(list)
  M.data.bots = type(list) == "table" and list or {}
end

function M.set_active_channel(id)
  M.data.active_channel_id = id
end

function M.set_triggers(channel_id, list)
  M.data.triggers[channel_id] = type(list) == "table" and list or {}
end

function M.set_messages(channel_id, list)
  M.data.messages[channel_id] = type(list) == "table" and list or {}
  for _, m in ipairs(M.data.messages[channel_id]) do
    if type(m.blocks) == "table" then
      for _, b in ipairs(m.blocks) do M.upsert_block(m.id, b) end
    end
  end
end

function M.set_last_error(msg)
  M.data.last_error = msg and tostring(msg) or ""
end

function M.clear_last_error()
  M.data.last_error = ""
end

function M.upsert_message(msg)
  if type(msg) ~= "table" or not msg.id then return nil end
  local cid = msg.channel_id or M.data.active_channel_id
  msg.channel_id = cid
  local list = M.data.messages[cid]
  if not list then list = {}; M.data.messages[cid] = list end
  for _, m in ipairs(list) do
    if m.id == msg.id then
      if type(msg.blocks) == "table" then
        for _, b in ipairs(msg.blocks) do M.upsert_block(msg.id, b) end
      end
      for k, v in pairs(msg) do
        if k ~= "blocks" then m[k] = v end
      end
      return m
    end
  end
  list[#list + 1] = msg
  if type(msg.blocks) == "table" then
    for _, b in ipairs(msg.blocks) do M.upsert_block(msg.id, b) end
  end
  return msg
end

function M.upsert_block(message_id, block)
  if type(block) ~= "table" or not block.id then return nil end
  if type(block.payload) ~= "table" then block.payload = {} end
  local list = M.data.blocks[message_id]
  if not list then list = {}; M.data.blocks[message_id] = list end
  for _, b in ipairs(list) do
    if b.id == block.id then
      for k, v in pairs(block) do b[k] = v end
      if block.block_type == "approval" and block.payload.approval_id then
        M.data.approvals[block.payload.approval_id] = b
      end
      return b
    end
  end
  list[#list + 1] = block
  if block.block_type == "approval" and block.payload.approval_id then
    M.data.approvals[block.payload.approval_id] = block
  end
  return block
end

function M.find_block(block_id)
  if not block_id then return nil end
  for _, list in pairs(M.data.blocks) do
    for _, b in ipairs(list) do
      if b.id == block_id then return b end
      if type(b.payload) == "table" and b.payload.call_id == block_id then return b end
    end
  end
  return nil
end

function M.append_output(block_id, stream, chunk, seq, done, exit_code)
  local b = M.find_block(block_id)
  if not b then return end
  local pl = b.payload
  chunk = chunk or ""
  if stream == "stderr" then
    pl.stderr = (pl.stderr or "") .. chunk
  else
    pl.stdout = (pl.stdout or "") .. chunk
  end
  if seq ~= nil then pl.seq = seq end
  if done then
    pl.running = false
    if exit_code ~= nil then pl.exit_code = exit_code end
  end
end

function M.upsert_approval_request(p)
  p = p or {}
  local pl = {
    approval_id = p.approval_id,
    bot_id      = p.bot_id,
    tool        = p.tool,
    args        = p.args or {},
    reason      = p.reason or "",
    workspace   = p.workspace,
    status      = "pending",
    note        = "",
  }
  local block = {
    id         = "appr_" .. tostring(p.approval_id),
    block_type = "approval",
    seq        = 1000000000,
    payload    = pl,
  }
  M.upsert_block(p.message_id, block)
  if p.approval_id then M.data.approvals[p.approval_id] = block end
  return block
end

function M.set_bot_status(bot_id, p)
  if not bot_id then return end
  p = p or {}
  local st = M.data.bot_status[bot_id] or {}
  if p.state ~= nil then st.state = p.state end
  if p.tokens_in ~= nil then st.tokens_in = p.tokens_in end
  if p.tokens_out ~= nil then st.tokens_out = p.tokens_out end
  if p.error ~= nil then st.error = p.error end
  st.channel_id = p.channel_id or st.channel_id
  M.data.bot_status[bot_id] = st
  for _, b in ipairs(M.data.bots) do
    if (b.id or b.name) == bot_id then
      if p.state ~= nil then b.status = p.state end
      if p.tokens_in ~= nil then b.tokens_in = p.tokens_in end
      if p.tokens_out ~= nil then b.tokens_out = p.tokens_out end
    end
  end
end

return M