-- ui/lua/layout.lua
-- The 3-zone Discord-style shell: left rail, center stream, right inspector.
-- Rendered every frame via harness.on_frame -> Layout.render(dt, w, h).
-- All RPC sends go through Ipc.send so responses auto-populate State.

local State   = require("state")
local Theme   = require("theme")
local Ipc     = require("ipc")
local Palette = require("palette")
local Markdown = require("blocks.markdown")
local Terminal = require("blocks.terminal")
local Diff     = require("blocks.diff")
local Approval = require("blocks.approval")

local BLOCKS = {
  markdown = Markdown,
  terminal = Terminal,
  diff     = Diff,
  approval = Approval,
}

local M = {}

local function channel_by_id(data, id)
  for _, c in ipairs(data.channels) do
    if c.id == id then return c end
  end
  return nil
end

local function bot_by_id(data, id)
  for _, b in ipairs(data.bots) do
    if (b.id or b.name) == id then return b end
  end
  return nil
end

local function status_color(t, state)
  return t.status[state] or t.text.fg_dim
end

local function button(id, label, color, size, fn, bg)
  ui.box({ id = id, dir = "row", padding = { l = 8, r = 8, t = 4, b = 4 }, radius = 4,
           bg = bg or "#00000000" }, function()
    ui.text(label, { color = color, size = size, wrap = "none" })
  end)
  if fn then ui.on_click(id, fn) end
end

local function send_message(text)
  text = (text or ""):gsub("^%s+", ""):gsub("%s+$", "")
  if text == "" then return end
  local data = State.get()
  local cid = data.active_channel_id
  if not cid then return end
  Ipc.send("channel.send_message", { channel_id = cid, text = text })
  data.draft = ""
end

local function open_channel(channel_id)
  local data = State.get()
  data.active_channel_id = channel_id
  Ipc.send("channel.history", { channel_id = channel_id, limit = 100 })
  Ipc.send("trigger.list", { channel_id = channel_id })
end

local function trigger_detail(tr)
  local spec = tr.spec or {}
  if tr.kind == "cron" then
    return "cron " .. (spec.schedule or tr.schedule or "")
  elseif tr.kind == "fsnotify" then
    return "fsnotify " .. (spec.path or tr.path or "")
  elseif tr.kind == "webhook" then
    return "webhook " .. (spec.url or tr.url or "")
  end
  return tr.kind or "?"
end

-- ---------------------------------------------------------------------------
-- Left rail
-- ---------------------------------------------------------------------------

local function render_rail(t, p, data)
  ui.box({ id = "rail", dir = "col", width = 220, height = "grow",
           bg = t.surface.bg_rail, padding = 8, gap = 10 }, function()

    ui.box({ id = "conn", dir = "row", gap = 6, align_y = "center" }, function()
      ui.text("●", { color = data.connected and t.text.fg_success or t.text.fg_danger, size = p.font_size, wrap = "none" })
      ui.text(data.connected and "connected" or "offline", { color = t.text.fg_muted, size = p.font_size - 1, wrap = "none" })
    end)

    ui.box({ id = "ch_hdr", dir = "row", width = "grow", gap = 6, align_y = "center" }, function()
      ui.text("CHANNELS", { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
      ui.box({ id = "ch_hdr_sp", width = "grow" }, function() end)
      button("add_channel", "+ Channel", t.text.fg_accent, p.font_size - 2, function()
        data.create_modal = true
        data.create_kind = "channel"
        data.create_name = ""
        data.create_bots = {}
      end)
    end)

    ui.scroll("rail_channels", { width = "grow", height = 200, vertical = true, gap = 2 }, function()
      for _, c in ipairs(data.channels) do
        local sel = (c.id == data.active_channel_id)
        ui.box({ id = "ch_" .. c.id, dir = "row", width = "grow",
                 padding = { l = 6, r = 6, t = 4, b = 4 },
                 radius = t.radius.sm, bg = sel and t.surface.bg_active or "#00000000" }, function()
          ui.text("# " .. (c.name or c.id), {
            color = sel and t.text.fg_primary or t.text.fg_muted,
            size  = p.font_size, wrap = "none",
          })
        end)
        ui.on_click("ch_" .. c.id, function() open_channel(c.id) end)
      end
    end)

    ui.text("BOTS", { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
    ui.scroll("rail_bots", { width = "grow", height = 180, vertical = true, gap = 2 }, function()
      for _, b in ipairs(data.bots) do
        local bid = b.id or b.name
        local st = (data.bot_status[bid] or {}).state or b.status or "idle"
        ui.box({ id = "bot_" .. bid, dir = "row", width = "grow", gap = 6, align_y = "center",
                 padding = { l = 6, r = 6, t = 4, b = 4 }, radius = t.radius.sm }, function()
          ui.text("●", { color = status_color(t, st), size = p.font_size, wrap = "none" })
          ui.text("@" .. (b.name or bid), { color = t.text.fg_muted, size = p.font_size, wrap = "none" })
        end)
      end
    end)

    ui.box({ id = "rail_spacer", height = "grow" }, function() end)
    ui.text("DENSITY", { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
    ui.box({ id = "density_row", dir = "row", gap = 4 }, function()
      for _, name in ipairs({ "compact", "comfortable", "zen" }) do
        local sel = (name == Theme.density())
        button("dens_" .. name, name,
               sel and t.text.fg_primary or t.text.fg_muted, p.font_size - 1,
               function() Theme.set_density(name) end,
               sel and t.surface.bg_active or "#00000000")
      end
    end)
  end)
end

-- ---------------------------------------------------------------------------
-- Center stream
-- ---------------------------------------------------------------------------

local function render_error_banner(t, p, data)
  if not data.last_error or data.last_error == "" then return end
  ui.box({ id = "error_banner", dir = "row", width = "grow", gap = 8, align_y = "center",
           padding = { l = 16, r = 16, t = 8, b = 8 },
           bg = t.surface.bg_card, border = { color = t.text.fg_danger, width = 1 } }, function()
    ui.text("⚠ " .. data.last_error, { color = t.text.fg_danger, size = p.font_size, wrap = "words" })
    ui.box({ id = "error_sp", width = "grow" }, function() end)
    button("dismiss_error", "Dismiss", t.text.fg_muted, p.font_size - 1, function()
      State.clear_last_error()
    end)
  end)
end

local function render_message(msg, t, p, data)
  local blocks = data.blocks[msg.id] or {}
  local sender = msg.sender_type or "system"
  local label
  if sender == "user" then
    label = "You"
  elseif sender == "bot" then
    label = "@" .. (msg.sender_id or "bot")
  else
    label = "system"
  end

  ui.box({ id = "msg_" .. msg.id, dir = "col", width = "grow",
           gap = p.row_gap, padding = { l = 0, r = 0, t = 0, b = p.msg_padding } }, function()

    if p.single_line_meta then
      ui.text(label .. "  " .. (msg.created_at or ""),
              { color = t.text.fg_muted, size = p.font_size - 1, wrap = "none" })
    else
      ui.box({ id = "meta_" .. msg.id, dir = "row", gap = 6, width = "grow", align_y = "center" }, function()
        ui.text(label, {
          color = (sender == "bot" and t.text.fg_accent) or (sender == "user" and t.text.fg_primary) or t.text.fg_warn,
          size  = p.font_size, wrap = "none",
        })
        ui.text(msg.created_at or "", { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
      end)
    end

    for _, b in ipairs(blocks) do
      local mod = BLOCKS[b.block_type]
      if mod and mod.render then
        mod.render(b, { theme = t, preset = p, data = data, message = msg })
      end
    end

    if msg.chain_paused then
      ui.box({ id = "chain_" .. msg.id, dir = "row", width = "grow", gap = 8, align_y = "center",
               padding = { l = 8, r = 8, t = 6, b = 6 }, radius = t.radius.sm, bg = t.surface.bg_card }, function()
        ui.text("Chain paused at hop " .. (msg.hop_count or 0) .. ". Continue chain?",
                { color = t.text.fg_warn, size = p.font_size, wrap = "words" })
        ui.box({ id = "chain_spacer_" .. msg.id, width = "grow" }, function() end)
        button("chain_btn_" .. msg.id, "Continue chain?", t.text.fg_success, p.font_size - 1, function()
          Ipc.send("channel.continue_chain", {
            channel_id = msg.channel_id or data.active_channel_id,
            message_id = msg.id,
          })
        end)
      end)
    end
  end)
end

local function render_center(t, p, data)
  local ch = channel_by_id(data, data.active_channel_id)
  ui.box({ id = "center", dir = "col", width = "grow", height = "grow",
           bg = t.surface.bg_main, padding = 0, gap = 0 }, function()

    ui.box({ id = "header", dir = "row", width = "grow", height = 48,
             bg = t.surface.bg_rail, padding = { l = 16, r = 16, t = 0, b = 0 },
             gap = 10, align_y = "center" }, function()
      ui.text(ch and ("# " .. (ch.name or ch.id)) or "no channel",
              { color = t.text.fg_primary, size = p.font_size + 2, wrap = "none" })
      if ch and ch.max_hops then
        ui.text("hops " .. ch.max_hops, { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
      end
      ui.box({ id = "hdr_spacer", width = "grow" }, function() end)
      button("toggle_inspector", data.inspector and "Inspector ▾" or "Inspector ▸",
             t.text.fg_muted, p.font_size - 1, function() data.inspector = not data.inspector end)
    end)

    render_error_banner(t, p, data)

    ui.scroll("stream", { width = "grow", height = "grow", vertical = true,
                          auto_bottom = true,
                          padding = { l = 16, r = 16, t = 8, b = 8 }, gap = p.row_gap }, function()
      local msgs = data.messages[data.active_channel_id] or {}
      if #msgs == 0 then
        ui.text("No messages yet. Type below to start.",
                { color = t.text.fg_dim, size = p.font_size, wrap = "words" })
      end
      for _, msg in ipairs(msgs) do
        render_message(msg, t, p, data)
      end
    end)

    ui.box({ id = "composer_wrap", dir = "row", width = "grow",
             padding = { l = 16, r = 16, t = 8, b = 8 }, gap = 8, bg = t.surface.bg_rail }, function()
      local txt = ui.input("composer", {
        value       = data.draft,
        placeholder = "Message " .. (ch and ("#" .. (ch.name or ch.id)) or ""),
        multiline   = true,
        width       = "grow",
        height      = 40,
        bg          = t.surface.bg_input,
        color       = t.text.fg_primary,
        size        = p.font_size,
        on_change   = function(s) data.draft = s end,
        on_submit   = function(s) send_message(s) end,
      })
      data.draft = txt or data.draft
    end)
  end)
end

-- ---------------------------------------------------------------------------
-- Right inspector
-- ---------------------------------------------------------------------------

local function render_inspector(t, p, data)
  ui.box({ id = "inspector", dir = "col", width = 280, height = "grow",
           bg = t.surface.bg_inspector, padding = 12, gap = 12 }, function()

    ui.text("INSPECTOR", { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
    local ch = channel_by_id(data, data.active_channel_id)

    ui.text("Active bots", { color = t.text.fg_muted, size = p.font_size, wrap = "none" })
    local bots = (ch and ch.bots) or {}
    if #bots == 0 then
      ui.text("none", { color = t.text.fg_dim, size = p.font_size - 1, wrap = "none" })
    end
    for _, ref in ipairs(bots) do
      local bid = (type(ref) == "table") and (ref.id or ref.name) or ref
      local b = bot_by_id(data, bid)
      local st = (data.bot_status[bid] or {}).state or (b and b.status) or "idle"
      ui.box({ id = "insp_bot_" .. tostring(bid), dir = "col", gap = 2,
               padding = { l = 6, r = 6, t = 4, b = 4 }, radius = t.radius.sm, bg = t.surface.bg_card }, function()

        ui.box({ id = "insp_bot_h_" .. tostring(bid), dir = "row", gap = 6, align_y = "center" }, function()
          ui.text("●", { color = status_color(t, st), size = p.font_size, wrap = "none" })
          ui.text("@" .. tostring(bid), { color = t.text.fg_primary, size = p.font_size, wrap = "none" })
        end)

        local cur = (data.trust_overrides[ch and ch.id] or {})[bid] or (b and b.trust_mode) or "ask"
        ui.box({ id = "trust_" .. tostring(bid), dir = "row", gap = 4 }, function()
          for _, mode in ipairs({ "ask", "workspace", "autonomous" }) do
            local sel = (cur == mode)
            button("trust_" .. tostring(bid) .. "_" .. mode, mode,
                   sel and t.text.fg_primary or t.text.fg_muted, p.font_size - 2, function()
              if ch then
                Ipc.send("channel.set_trust_override", {
                  channel_id = ch.id, bot_id = bid, trust_mode = mode,
                })
              end
            end, sel and t.surface.bg_active or "#00000000")
          end
        end)

        local stt = data.bot_status[bid] or {}
        ui.text(("tokens: %s in / %s out"):format(
                  tostring(stt.tokens_in or (b and b.tokens_in) or 0),
                  tostring(stt.tokens_out or (b and b.tokens_out) or 0)),
                { color = t.text.fg_dim, size = p.font_size - 2, wrap = "none" })
      end)
    end

    ui.text("Workspace", { color = t.text.fg_muted, size = p.font_size, wrap = "none" })
    local ws = ""
    if bots[1] then
      if type(bots[1]) == "table" then
        ws = bots[1].workspace_root or bots[1].workspace or ""
      else
        local b = bot_by_id(data, bots[1])
        ws = (b and (b.workspace_root or b.workspace)) or ""
      end
    end
    ui.text(ws ~= "" and ws or "(unknown)",
            { color = t.text.fg_dim, size = p.font_size - 1, wrap = "words" })

    -- Triggers
    ui.box({ id = "trg_hdr", dir = "row", width = "grow", gap = 6, align_y = "center" }, function()
      ui.text("Triggers", { color = t.text.fg_muted, size = p.font_size, wrap = "none" })
      ui.box({ id = "trg_hdr_sp", width = "grow" }, function() end)
      button("add_cron", "+ Cron", t.text.fg_accent, p.font_size - 2, function()
        local bid
        if ch and ch.bots and #ch.bots > 0 then
          local r = ch.bots[1]
          bid = (type(r) == "table") and (r.id or r.name) or r
        elseif data.bots[1] then
          bid = data.bots[1].id or data.bots[1].name
        end
        if ch and bid then
          Ipc.send("trigger.create", {
            bot_id = bid, channel_id = ch.id, kind = "cron",
            spec = { schedule = "0 * * * *", prompt = "Scheduled check." },
          })
        end
      end)
    end)

    local trg = data.triggers[data.active_channel_id] or {}
    if #trg == 0 then
      ui.text("none", { color = t.text.fg_dim, size = p.font_size - 1, wrap = "none" })
    end
    for _, tr in ipairs(trg) do
      ui.box({ id = "trg_" .. tostring(tr.id), dir = "row", width = "grow", gap = 6, align_y = "center",
               padding = { l = 6, r = 6, t = 4, b = 4 }, radius = t.radius.sm, bg = t.surface.bg_card }, function()
        ui.text(trigger_detail(tr), { color = t.text.fg_dim, size = p.font_size - 1, wrap = "words" })
        ui.box({ id = "trg_sp_" .. tostring(tr.id), width = "grow" }, function() end)
        button("trg_del_" .. tostring(tr.id), "Delete", t.text.fg_danger, p.font_size - 2, function()
          Ipc.send("trigger.delete", { trigger_id = tr.id, channel_id = data.active_channel_id })
        end)
      end)
    end
  end)
end

-- ---------------------------------------------------------------------------
-- Channel / DM creation modal
-- ---------------------------------------------------------------------------

local function render_create_modal(t, p, data)
  ui.box({ id = "create_overlay", dir = "col", width = "grow", height = "grow",
           bg = "#00000088", align_x = "center", align_y = "top",
           padding = { l = 0, r = 0, t = 120, b = 0 } }, function()
    ui.box({ id = "create_modal", dir = "col", width = 460, bg = t.surface.bg_modal,
             radius = t.radius.lg, border = { color = t.border.subtle, width = 1 },
             padding = 16, gap = 10 }, function()

      ui.text("Create channel or DM", { color = t.text.fg_primary, size = p.font_size + 2, wrap = "none" })

      ui.box({ id = "create_kind_row", dir = "row", gap = 6 }, function()
        for _, k in ipairs({ "channel", "dm" }) do
          local sel = (data.create_kind == k)
          button("create_kind_" .. k, k == "channel" and "# channel" or "@ dm",
                 sel and t.text.fg_primary or t.text.fg_muted, p.font_size - 1,
                 function() data.create_kind = k end,
                 sel and t.surface.bg_active or "#00000000")
        end
      end)

      local name = ui.input("create_name", {
        value       = data.create_name,
        placeholder = data.create_kind == "dm" and "dm name (optional)" or "channel name",
        width       = "grow",
        bg          = t.surface.bg_input,
        color       = t.text.fg_primary,
        size        = p.font_size,
        on_change   = function(s) data.create_name = s end,
      })
      data.create_name = name or data.create_name

      if data.create_kind == "dm" then
        ui.text("bots", { color = t.text.fg_dim, size = p.font_size - 1, wrap = "none" })
        ui.box({ id = "create_bots", dir = "row", gap = 4 }, function()
          for _, b in ipairs(data.bots) do
            local bid = b.id or b.name
            local sel = false
            for _, x in ipairs(data.create_bots) do if x == bid then sel = true end end
            button("create_bot_" .. bid, "@" .. (b.name or bid),
                   sel and t.text.fg_primary or t.text.fg_muted, p.font_size - 1, function()
              local found = -1
              for i, x in ipairs(data.create_bots) do if x == bid then found = i end end
              if found >= 0 then table.remove(data.create_bots, found)
              else data.create_bots[#data.create_bots + 1] = bid end
            end, sel and t.surface.bg_active or "#00000000")
          end
        end)
      end

      ui.box({ id = "create_actions", dir = "row", width = "grow", gap = 8, align_y = "center" }, function()
        ui.box({ id = "create_actions_sp", width = "grow" }, function() end)
        button("create_cancel", "Cancel", t.text.fg_muted, p.font_size, function()
          data.create_modal = false
        end)
        button("create_ok", "Create", t.text.fg_success, p.font_size, function()
          local name = (data.create_name or ""):gsub("^%s+", ""):gsub("%s+$", "")
          local kind = data.create_kind
          if kind == "dm" then
            if #data.create_bots == 0 then return end
            if name == "" then name = "dm-" .. data.create_bots[1] end
          else
            if name == "" then return end
          end
          Ipc.send("channel.create", {
            name = name, kind = kind,
            bot_ids = (#data.create_bots > 0) and data.create_bots or nil,
          })
        end)
      end)
    end)
  end)
end

-- ---------------------------------------------------------------------------

function M.render(dt, win_w, win_h)
  local data = State.get()
  local res = Theme.resolved()
  local t, p = res.theme, res.preset

  ui.box({ id = "root", dir = "row", width = "grow", height = "grow",
           bg = t.surface.bg_main }, function()
    if p.show_rail then render_rail(t, p, data) end
    render_center(t, p, data)
    if p.show_inspector and data.inspector then render_inspector(t, p, data) end
  end)

  if data.create_modal then
    render_create_modal(t, p, data)
  end

  if data.palette_open then
    Palette.render(t, p, data)
  end
end

return M