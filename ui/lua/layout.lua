-- ui/lua/layout.lua
-- "Dark Mode Chassis" 3-zone desktop shell:
--   - Left Chassis Rail (channels, bots, density, Style customizer trigger)
--   - Center Elevated Workspace (header, sticky stream, 4 message blocks, composer well)
--   - Right Telemetry Inspector (active bots, trust overrides, workspace, triggers)
--   - Floating Modals (Command Palette, Style Customizer, Channel/DM Creator)

local State    = require("state")
local Style    = require("style")
local Ipc      = require("ipc")
local Motion   = require("motion")
local W        = require("widgets")
local Palette  = require("palette")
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
    if (b.id or b.name) == id or b.name == id then return b end
  end
  return nil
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
  local icon = Style.icon(tr.kind or "cron", "↻")
  if tr.kind == "cron" then
    return icon .. " cron " .. (spec.schedule or tr.schedule or "")
  elseif tr.kind == "fsnotify" then
    return icon .. " fsnotify " .. (spec.path or tr.path or "")
  elseif tr.kind == "webhook" then
    return icon .. " webhook " .. (spec.url or tr.url or "")
  end
  return icon .. " " .. tostring(tr.kind or "?")
end

-- ---------------------------------------------------------------------------
-- Left Chassis Rail
-- ---------------------------------------------------------------------------

local function render_rail(res, data)
  local t, p, mo = res.theme, res.preset, res.motion
  local bw = W.border_w(res, "hairline")
  local bc = W.border_color(t, "subtle")

  ui.box({
    id      = "rail",
    dir     = "col",
    width   = 232,
    height  = "grow",
    bg      = W.surface(t, "bg_rail", "bg_chassis"),
    border  = { color = bc, width = { l = 0, r = bw, t = 0, b = 0 } },
    padding = Style.space(10),
    gap     = Style.space(10),
  }, function()

    -- Top chassis identity + daemon link state
    ui.box({
      id      = "conn",
      dir     = "row",
      width   = "grow",
      padding = { l = Style.space(4), r = Style.space(4), t = Style.space(2), b = Style.space(6) },
      border  = { color = bc, width = { l = 0, r = 0, t = 0, b = W.border_w(res, "divider") } },
      gap     = Style.space(6),
      align_y = "center",
    }, function()
      ui.text("HARNESS", Style.font_opts("display", { color = t.text.fg_primary, size = 13, letter_spacing = 1, wrap = "none" }))
      ui.box({ id = "conn_sp", width = "grow" }, function() end)
      local dot = data.connected and Style.icon("status_running", "●") or Style.icon("status_error", "✗")
      ui.text(dot, Style.font_opts("mono", { color = data.connected and t.text.fg_success or t.text.fg_danger, size = 11, wrap = "none" }))
      ui.text(data.connected and "ONLINE" or "OFFLINE",
              Style.font_opts("mono", { color = data.connected and t.text.fg_muted or t.text.fg_danger, size = 10, wrap = "none" }))
    end)

    -- Channels
    ui.box({ id = "ch_hdr", dir = "row", width = "grow", gap = Style.space(6), align_y = "center" }, function()
      ui.text("CHANNELS", Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
      ui.box({ id = "ch_hdr_sp", width = "grow" }, function() end)
      W.button("add_channel", Style.icon("plus", "+") .. " New", { role = "mono", color = t.text.fg_accent }, function()
        data.create_modal = true
        data.create_kind = "channel"
        data.create_name = ""
        data.create_bots = {}
        if ui and ui.focus then pcall(ui.focus, "create_name") end
      end)
    end)

    ui.scroll("rail_channels", { width = "grow", height = 210, vertical = true, gap = 2 }, function()
      for _, c in ipairs(data.channels) do
        local cid = "ch_" .. c.id
        local sel = (c.id == data.active_channel_id)
        local hov = ui and ui.is_hovered and ui.is_hovered(cid) or false
        local ht = Motion.track(cid, hov, mo.hover_ms, mo)
        local bg = sel and W.surface(t, "bg_active", "bg_card")
                   or Motion.lerp_color("#00000000", W.surface(t, "bg_hover", "bg_card"), ht)
        local prefix = (c.kind == "dm") and Style.icon("dm", "@") or Style.icon("channel", "#")

        ui.box({
          id      = cid,
          dir     = "row",
          width   = "grow",
          gap     = Style.space(6),
          align_y = "center",
          padding = { l = Style.space(8), r = Style.space(8), t = Style.space(5), b = Style.space(5) },
          radius  = W.radius(res, "sm"),
          bg      = bg,
          border  = sel and { color = W.border_color(t, "focus"), width = { l = W.border_w(res, "accent"), r = 0, t = 0, b = 0 } } or nil,
        }, function()
          ui.text(prefix, Style.font_opts("mono", {
            color = sel and t.text.fg_accent or t.text.fg_dim, wrap = "none",
          }))
          ui.text(c.name or c.id, Style.font_opts("prose", {
            color = sel and t.text.fg_primary or t.text.fg_muted,
            weight = sel and "bold" or "normal",
            wrap = "none",
          }))
        end)
        ui.on_click(cid, function() open_channel(c.id) end)
      end
    end)

    -- Bots
    ui.text("BOTS", Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
    ui.scroll("rail_bots", { width = "grow", height = 180, vertical = true, gap = 3 }, function()
      if #data.bots == 0 then
        ui.text("No bots loaded", Style.font_opts("prose", { color = t.text.fg_dim, size = math.max(11, p.font_size - 2), wrap = "none" }))
      end
      for _, b in ipairs(data.bots) do
        local bid = b.id or b.name
        local st = (data.bot_status[bid] or {}).state or b.status or "idle"
        local glyph, scol = W.status_signal(st, t, mo)
        ui.box({
          id      = "bot_" .. bid,
          dir     = "row",
          width   = "grow",
          gap     = Style.space(6),
          align_y = "center",
          padding = { l = Style.space(6), r = Style.space(6), t = Style.space(4), b = Style.space(4) },
          radius  = W.radius(res, "sm"),
        }, function()
          ui.text(glyph, Style.font_opts("mono", { color = scol, size = 11, wrap = "none" }))
          ui.text("@" .. (b.name or bid), Style.font_opts("prose", { color = t.text.fg_muted, wrap = "none" }))
        end)
      end
    end)

    ui.box({ id = "rail_spacer", height = "grow" }, function() end)

    -- Appearance + Density footer
    ui.box({
      id      = "rail_footer",
      dir     = "col",
      width   = "grow",
      padding = { l = 0, r = 0, t = Style.space(8), b = 0 },
      border  = { color = bc, width = { l = 0, r = 0, t = W.border_w(res, "divider"), b = 0 } },
      gap     = Style.space(6),
    }, function()
      ui.box({ id = "style_row", dir = "row", width = "grow", align_y = "center" }, function()
        ui.text("DENSITY", Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
        ui.box({ id = "style_sp", width = "grow" }, function() end)
        W.button("open_style", Style.icon("style", "❖") .. " Style", {
          role = "mono", color = t.text.fg_accent, active = data.style_open, outline = true,
        }, function()
          data.style_open = not data.style_open
          data.palette_open = false
          data.create_modal = false
        end)
      end)

      ui.box({ id = "density_row", dir = "row", width = "grow", gap = Style.space(4) }, function()
        for _, name in ipairs({ "compact", "comfortable", "zen" }) do
          local sel = (name == res.density)
          W.button("dens_" .. name, name, {
            role = "mono", size = math.max(10, p.font_size - 3), active = sel,
            padding = { l = Style.space(6), r = Style.space(6), t = Style.space(3), b = Style.space(3) },
          }, function() Style.set_density(name) end)
        end
      end)
    end)
  end)
end

-- ---------------------------------------------------------------------------
-- Center Workspace
-- ---------------------------------------------------------------------------

local function render_error_banner(res, data)
  if not data.last_error or data.last_error == "" then return end
  local t = res.theme
  ui.box({
    id      = "error_banner",
    dir     = "row",
    width   = "grow",
    gap     = Style.space(8),
    align_y = "center",
    padding = { l = Style.space(16), r = Style.space(16), t = Style.space(8), b = Style.space(8) },
    bg      = W.surface(t, "bg_card"),
    border  = { color = t.text.fg_danger, width = { l = 0, r = 0, t = 0, b = W.border_w(res, "hairline") } },
  }, function()
    ui.text(Style.icon("warn", "⚠") .. " " .. data.last_error,
            Style.font_opts("prose", { color = t.text.fg_danger, wrap = "words" }))
    ui.box({ id = "error_sp", width = "grow" }, function() end)
    W.button("dismiss_error", "Dismiss", { role = "mono", color = t.text.fg_muted, outline = true }, function()
      State.clear_last_error()
    end)
  end)
end

local function render_message(msg, res, data)
  local t, p = res.theme, res.preset
  local blocks = data.blocks[msg.id] or {}
  local sender = msg.sender_type or "system"
  local is_bot = (sender == "bot")
  local label = (sender == "user" and "You") or (is_bot and ("@" .. (msg.sender_id or "bot"))) or "system"

  local card_bg = "#00000000"
  local card_border = nil
  local card_pad = { l = 0, r = 0, t = Style.space(2), b = Style.space(p.msg_padding) }
  local card_radius = 0
  local card_sheen = nil
  local card_shadow = nil
  if not p.single_line_meta then
    card_radius = W.radius(res, "md")
    if is_bot then
      card_bg = W.surface(t, "bg_card")
      card_border = { color = W.border_color(t, "subtle"), width = W.border_w(res, "hairline") }
      card_pad = { l = Style.space(12), r = Style.space(12), t = Style.space(10), b = Style.space(10) }
      card_sheen = t.sheen
      card_shadow = { color = "#00000055", size = 8, offset_y = 3 }
    elseif sender == "user" then
      card_bg = W.surface(t, "bg_rail", "bg_well")
      card_border = { color = W.border_color(t, "subtle"), width = { l = W.border_w(res, "accent"), r = 0, t = 0, b = 0 } }
      card_pad = { l = Style.space(12), r = Style.space(12), t = Style.space(8), b = Style.space(8) }
    end
  end

  ui.box({
    id      = "msg_" .. msg.id,
    dir     = "col",
    width   = "grow",
    gap     = Style.space(p.row_gap),
    padding = card_pad,
    radius  = card_radius,
    bg      = card_bg,
    border  = card_border,
    sheen   = card_sheen,
    shadow  = card_shadow,
  }, function()

    if p.single_line_meta then
      ui.box({ id = "meta_" .. msg.id, dir = "row", gap = Style.space(6), width = "grow", align_y = "center" }, function()
        ui.text(label, Style.font_opts("mono", {
          color = (is_bot and t.text.fg_accent) or (sender == "user" and t.text.fg_primary) or t.text.fg_warn,
          weight = "bold",
          wrap = "none",
        }))
        ui.text(msg.created_at or "", Style.font_opts("mono", { color = t.text.fg_dim, size = math.max(10, p.font_size - 3), wrap = "none" }))
      end)
    else
      ui.box({ id = "meta_" .. msg.id, dir = "row", gap = Style.space(8), width = "grow", align_y = "center" }, function()
        W.bot_avatar("av_" .. msg.id, is_bot and msg.sender_id or label, is_bot, res)
        ui.text(label, Style.font_opts("prose", {
          color = (is_bot and t.text.fg_accent) or (sender == "user" and t.text.fg_primary) or t.text.fg_warn,
          weight = "bold",
          wrap = "none",
        }))
        if is_bot then
          W.pill("tag_" .. msg.id, "BOT", t.text.fg_accent)
        end
        if (msg.hop_count or 0) > 0 then
          W.pill("hop_" .. msg.id, "HOP " .. tostring(msg.hop_count), t.text.fg_dim)
        end
        ui.box({ id = "meta_sp_" .. msg.id, width = "grow" }, function() end)
        ui.text(msg.created_at or "", Style.font_opts("mono", { color = t.text.fg_dim, size = math.max(10, p.font_size - 3), wrap = "none" }))
      end)
    end

    for _, b in ipairs(blocks) do
      local mod = BLOCKS[b.block_type]
      if mod and mod.render then
        mod.render(b, {
          theme  = t,
          shape  = res.shape,
          font   = res.font,
          icons  = res.icons,
          motion = res.motion,
          preset = p,
          data   = data,
          message = msg,
        })
      end
    end

    if msg.chain_paused then
      ui.box({
        id      = "chain_" .. msg.id,
        dir     = "row",
        width   = "grow",
        gap     = Style.space(8),
        align_y = "center",
        padding = { l = Style.space(10), r = Style.space(10), t = Style.space(6), b = Style.space(6) },
        radius  = W.radius(res, "sm"),
        bg      = W.surface(t, "bg_card"),
        border  = { color = W.border_color(t, "warn"), width = W.border_w(res, "hairline") },
      }, function()
        ui.text(Style.icon("warn", "⚠") .. " Chain paused at hop " .. tostring(msg.hop_count or 0) .. ". Continue chain?",
                Style.font_opts("prose", { color = t.text.fg_warn, wrap = "words" }))
        ui.box({ id = "chain_spacer_" .. msg.id, width = "grow" }, function() end)
        W.button("chain_btn_" .. msg.id, "Continue chain?", { color = t.text.fg_success, outline = true }, function()
          Ipc.send("channel.continue_chain", {
            channel_id = msg.channel_id or data.active_channel_id,
            message_id = msg.id,
          })
        end)
      end)
    end
  end)
end

local function render_center(res, data)
  local t, p = res.theme, res.preset
  local bw = W.border_w(res, "hairline")
  local bc = W.border_color(t, "subtle")
  local ch = channel_by_id(data, data.active_channel_id)

  ui.box({
    id      = "center",
    dir     = "col",
    width   = "grow",
    height  = "grow",
    bg      = W.surface(t, "bg_main"),
    padding = 0,
    gap     = 0,
  }, function()

    -- Top workspace header bar
    ui.box({
      id      = "header",
      dir     = "row",
      width   = "grow",
      height  = 48,
      bg      = W.surface(t, "bg_rail", "bg_chassis"),
      border  = { color = bc, width = { l = 0, r = 0, t = 0, b = bw } },
      padding = { l = Style.space(14), r = Style.space(14), t = 0, b = 0 },
      gap     = Style.space(10),
      align_y = "center",
    }, function()
      if p.show_rail then
        local r_icon = data.rail_collapsed and Style.icon("rail_open", "▶") or Style.icon("rail_close", "◀")
        W.button("toggle_rail", r_icon, { role = "mono", color = t.text.fg_muted }, function()
          data.rail_collapsed = not data.rail_collapsed
        end)
      end

      local ch_prefix = (ch and ch.kind == "dm") and Style.icon("dm", "@") or Style.icon("channel", "#")
      ui.text(ch and (ch_prefix .. " " .. (ch.name or ch.id)) or "No active channel",
              Style.font_opts("display", { color = t.text.fg_primary, wrap = "none" }))

      if ch and ch.max_hops then
        W.pill("hdr_hops", "MAX HOPS " .. tostring(ch.max_hops), t.text.fg_dim)
      end

      ui.box({ id = "hdr_spacer", width = "grow" }, function() end)

      W.button("hdr_palette", Style.icon("palette", "⌘") .. " K", { role = "mono", outline = true }, function()
        data.palette_open = true
        data.palette_query = ""
        data.palette_index = 1
        data.style_open = false
        data.create_modal = false
        if ui and ui.focus then pcall(ui.focus, "palette_input") end
      end)

      W.button("toggle_inspector", Style.icon("inspector", "◇") .. " Inspector", {
        role = "mono", active = data.inspector, outline = true,
      }, function()
        data.inspector = not data.inspector
      end)
    end)

    render_error_banner(res, data)

    -- Chronological message stream
    ui.scroll("stream", {
      width       = "grow",
      height      = "grow",
      vertical    = true,
      auto_bottom = true,
      scrollbar   = { thumb = bc, width = 4 },
      padding     = { l = Style.space(18), r = Style.space(18), t = Style.space(12), b = Style.space(12) },
      gap         = Style.space(p.row_gap),
    }, function()
      local msgs = data.messages[data.active_channel_id] or {}
      if #msgs == 0 then
        ui.box({
          id      = "empty_well",
          dir     = "col",
          width   = "grow",
          padding = Style.space(16),
          radius  = W.radius(res, "lg"),
          bg      = W.surface(t, "bg_card"),
          border  = { color = W.border_color(t, "strong"), width = bw },
          sheen   = t.sheen,
          shadow  = { color = "#00000075", size = 14, offset_y = 5 },
          gap     = Style.space(10),
        }, function()
          ui.text("DARK CHASSIS READY", Style.font_opts("section", { color = t.text.fg_accent, size = 11, letter_spacing = 1, wrap = "none" }))
          ui.text("Mention @botname in a shared channel, open a @dm, or press Ctrl/Cmd+K for commands.",
                  Style.font_opts("prose", { color = t.text.fg_muted, wrap = "words" }))
          local n_bots = (ch and ch.bots) and #ch.bots or 0
          local hops = tostring((ch and ch.max_hops) or 4)
          ui.box({ id = "empty_tele_1", dir = "row", width = "grow", gap = Style.space(8) }, function()
            W.tele_cell("empty_link", "DAEMON LINK", data.connected and "ONLINE" or "OFFLINE",
                        data.connected and t.text.fg_success or t.text.fg_danger, res)
            W.tele_cell("empty_theme", "ACTIVE THEME", res.theme_name, t.text.fg_accent, res)
          end)
          ui.box({ id = "empty_tele_2", dir = "row", width = "grow", gap = Style.space(8) }, function()
            W.tele_cell("empty_bots", "JOINED BOTS", tostring(n_bots), t.text.fg_primary, res)
            W.tele_cell("empty_hops", "PIPELINE DEPTH", "MAX " .. hops .. " HOPS", t.text.fg_primary, res)
          end)
        end)
      end
      for _, msg in ipairs(msgs) do
        render_message(msg, res, data)
      end
    end)

    -- Recessed composer well
    ui.box({
      id      = "composer_bar",
      dir     = "col",
      width   = "grow",
      bg      = W.surface(t, "bg_rail", "bg_chassis"),
      border  = { color = bc, width = { l = 0, r = 0, t = bw, b = 0 } },
      padding = { l = Style.space(16), r = Style.space(16), t = Style.space(10), b = Style.space(8) },
      gap     = Style.space(4),
    }, function()
      ui.box({ id = "composer_row", dir = "row", width = "grow", gap = Style.space(8), align_y = "center" }, function()
        local txt = ui.input("composer", {
          value        = data.draft,
          placeholder  = "Message " .. (ch and ("#" .. (ch.name or ch.id)) or "channel") .. "  (@bot to mention)",
          multiline    = true,
          width        = "grow",
          height       = 40,
          padding      = { l = Style.space(10), r = Style.space(10), t = Style.space(8), b = Style.space(8) },
          radius       = W.radius(res, "sm"),
          border       = { color = bc, width = bw },
          focus_border = { color = W.border_color(t, "focus"), width = W.border_w(res, "focus") },
          bg           = W.surface(t, "bg_input", "bg_well"),
          color        = t.text.fg_primary,
          size         = p.font_size,
          on_change    = function(s) data.draft = s end,
          on_submit    = function(s) send_message(s) end,
        })
        data.draft = txt or data.draft

        W.button("send_btn", Style.icon("send", "↵") .. " Send", {
          role = "mono", primary = true,
          padding = { l = Style.space(14), r = Style.space(14), t = Style.space(9), b = Style.space(9) },
        }, function()
          send_message(data.draft)
        end)
      end)

      ui.text("Enter send · Shift+Enter newline · Ctrl+V paste · Ctrl+K palette · Ctrl+B rail · Ctrl+, style",
              Style.font_opts("mono", { color = t.text.fg_dim, size = math.max(10, p.font_size - 4), wrap = "none" }))
    end)
  end)
end

-- ---------------------------------------------------------------------------
-- Right Telemetry Inspector
-- ---------------------------------------------------------------------------

local function render_inspector(res, data)
  local t, p, mo = res.theme, res.preset, res.motion
  local bw = W.border_w(res, "hairline")
  local bc = W.border_color(t, "subtle")

  ui.box({
    id      = "inspector",
    dir     = "col",
    width   = 292,
    height  = "grow",
    bg      = W.surface(t, "bg_inspector", "bg_rail"),
    border  = { color = bc, width = { l = bw, r = 0, t = 0, b = 0 } },
    padding = Style.space(12),
    gap     = Style.space(10),
  }, function()

    ui.text("INSPECTOR", Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
    local ch = channel_by_id(data, data.active_channel_id)

    ui.text("ACTIVE BOTS", Style.font_opts("section", { color = t.text.fg_muted, wrap = "none" }))
    local bots = (ch and ch.bots) or {}
    if #bots == 0 then
      ui.text("No bots joined to channel", Style.font_opts("prose", { color = t.text.fg_dim, size = math.max(11, p.font_size - 1), wrap = "none" }))
    end
    for _, ref in ipairs(bots) do
      local bid = (type(ref) == "table") and (ref.id or ref.name) or ref
      local b = bot_by_id(data, bid)
      local bname = (type(ref) == "table" and ref.name) or (b and b.name) or tostring(bid)
      local st = (data.bot_status[bid] or {}).state or (b and b.status) or "idle"
      local glyph, scol = W.status_signal(st, t, mo)

      ui.box({
        id      = "insp_bot_" .. tostring(bid),
        dir     = "col",
        width   = "grow",
        gap     = Style.space(6),
        padding = Style.space(8),
        radius  = W.radius(res, "sm"),
        bg      = W.surface(t, "bg_card"),
        border  = { color = bc, width = bw },
        sheen   = t.sheen,
      }, function()
        ui.box({ id = "insp_bot_h_" .. tostring(bid), dir = "row", gap = Style.space(6), align_y = "center" }, function()
          ui.text(glyph, Style.font_opts("mono", { color = scol, size = 11, wrap = "none" }))
          ui.text("@" .. bname, Style.font_opts("prose", { color = t.text.fg_primary, weight = "bold", wrap = "none" }))
        end)

        local cur = (data.trust_overrides[ch and ch.id] or {})[bid] or (b and b.trust_mode) or "ask"
        ui.box({ id = "trust_" .. tostring(bid), dir = "row", gap = Style.space(4) }, function()
          for _, mode in ipairs({ "ask", "workspace", "autonomous" }) do
            local sel = (cur == mode)
            W.button("trust_" .. tostring(bid) .. "_" .. mode, mode, {
              role = "mono", size = math.max(10, p.font_size - 3), active = sel,
              padding = { l = Style.space(5), r = Style.space(5), t = Style.space(2), b = Style.space(2) },
            }, function()
              if ch then
                Ipc.send("channel.set_trust_override", {
                  channel_id = ch.id, bot_id = bid, trust_mode = mode,
                })
              end
            end)
          end
        end)

        local stt = data.bot_status[bid] or {}
        local tok_in = stt.tokens_in or (b and b.tokens_in) or 0
        local tok_out = stt.tokens_out or (b and b.tokens_out) or 0
        ui.box({ id = "tok_grid_" .. tostring(bid), dir = "row", width = "grow", gap = Style.space(6) }, function()
          W.tele_cell("tok_in_" .. tostring(bid), "TOKENS IN", tok_in, t.text.fg_primary, res)
          W.tele_cell("tok_out_" .. tostring(bid), "TOKENS OUT", tok_out, t.text.fg_accent, res)
        end)
      end)
    end

    ui.text("WORKSPACE", Style.font_opts("section", { color = t.text.fg_muted, wrap = "none" }))
    local ws = ""
    if bots[1] then
      if type(bots[1]) == "table" then
        ws = bots[1].workspace_root or bots[1].workspace or ""
      else
        local b = bot_by_id(data, bots[1])
        ws = (b and (b.workspace_root or b.workspace)) or ""
      end
    end
    ui.box({
      id      = "insp_ws",
      dir     = "row",
      width   = "grow",
      padding = Style.space(6),
      radius  = W.radius(res, "xs"),
      bg      = W.surface(t, "bg_well", "bg_input"),
      border  = { color = bc, width = bw },
    }, function()
      ui.text(ws ~= "" and ws or "(none)", Style.font_opts("mono", { color = t.text.fg_dim, size = math.max(10, p.font_size - 2), wrap = "words" }))
    end)

    -- Triggers
    ui.box({ id = "trg_hdr", dir = "row", width = "grow", gap = Style.space(6), align_y = "center" }, function()
      ui.text("TRIGGERS", Style.font_opts("section", { color = t.text.fg_muted, wrap = "none" }))
      ui.box({ id = "trg_hdr_sp", width = "grow" }, function() end)
      W.button("add_cron", Style.icon("plus", "+") .. " Cron", { role = "mono", color = t.text.fg_accent }, function()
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
      ui.text("none", Style.font_opts("prose", { color = t.text.fg_dim, size = math.max(11, p.font_size - 1), wrap = "none" }))
    end
    for _, tr in ipairs(trg) do
      ui.box({
        id      = "trg_" .. tostring(tr.id),
        dir     = "row",
        width   = "grow",
        gap     = Style.space(6),
        align_y = "center",
        padding = Style.space(6),
        radius  = W.radius(res, "sm"),
        bg      = W.surface(t, "bg_card"),
        border  = { color = bc, width = bw },
      }, function()
        ui.text(trigger_detail(tr), Style.font_opts("mono", { color = t.text.fg_dim, size = math.max(10, p.font_size - 2), wrap = "words" }))
        ui.box({ id = "trg_sp_" .. tostring(tr.id), width = "grow" }, function() end)
        W.button("trg_del_" .. tostring(tr.id), Style.icon("delete", "✗"), { role = "mono", color = t.text.fg_danger }, function()
          Ipc.send("trigger.delete", { trigger_id = tr.id, channel_id = data.active_channel_id })
        end)
      end)
    end
  end)
end

-- ---------------------------------------------------------------------------
-- Floating Modals: Style Customizer & Channel/DM Creator
-- ---------------------------------------------------------------------------

local function render_pillar_row(res, label, pkey, current_name)
  local t = res.theme
  ui.box({ id = "st_row_" .. pkey, dir = "col", width = "grow", gap = Style.space(4) }, function()
    ui.text(label, Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
    ui.box({ id = "st_opts_" .. pkey, dir = "row", width = "grow", gap = Style.space(4) }, function()
      for _, name in ipairs(Style.list(pkey)) do
        local sel = (name == current_name)
        W.button("st_" .. pkey .. "_" .. name, name, {
          role = "mono", active = sel, outline = true,
        }, function()
          Style.set(pkey, name)
        end)
      end
    end)
  end)
end

local function render_style_modal(res, data)
  local t = res.theme
  ui.box({
    id       = "style_overlay",
    dir      = "col",
    width    = "grow",
    height   = "grow",
    floating = true,
    z_index  = 100,
    bg       = "#07080AAA",
    align_x  = "center",
    align_y  = "top",
    padding  = { l = 0, r = 0, t = Style.space(64), b = 0 },
  }, function()
    ui.box({
      id      = "style_modal",
      dir     = "col",
      width   = 600,
      bg      = W.surface(t, "bg_modal", "bg_card"),
      radius  = W.radius(res, "lg"),
      border  = { color = W.border_color(t, "strong"), width = W.border_w(res, "hairline") },
      sheen   = t.sheen,
      shadow  = { color = "#000000B8", size = 24, offset_y = 10 },
      padding = Style.space(16),
      gap     = Style.space(10),
    }, function()
      ui.box({ id = "st_hdr", dir = "row", width = "grow", align_y = "center" }, function()
        ui.text(Style.icon("style", "❖") .. " APPEARANCE CUSTOMIZER",
                Style.font_opts("display", { color = t.text.fg_primary, wrap = "none" }))
        ui.box({ id = "st_hdr_sp", width = "grow" }, function() end)
        W.button("st_close", Style.icon("deny", "✗") .. " Close", { role = "mono", outline = true }, function()
          data.style_open = false
          if ui and ui.focus then pcall(ui.focus, "composer") end
        end)
      end)

      render_pillar_row(res, "1. PALETTE & SURFACES (THEME)", "themes", res.theme_name)
      render_pillar_row(res, "2. SHAPES & GEOMETRY", "shapes", res.shape_name)
      render_pillar_row(res, "3. TYPOGRAPHY & FONTS", "fonts", res.font_name)
      render_pillar_row(res, "4. ICONOGRAPHY", "icons", res.icon_name)
      render_pillar_row(res, "5. MOTION & TIMING", "motion", res.motion_name)

      ui.text("Drop custom *.lua packs into ~/.harness/{themes,shapes,fonts,icons,motion}/ for instant live reload.",
              Style.font_opts("mono", { color = t.text.fg_dim, size = 11, wrap = "words" }))
    end)
  end)
end

local function render_create_modal(res, data)
  local t, p = res.theme, res.preset
  ui.box({
    id       = "create_overlay",
    dir      = "col",
    width    = "grow",
    height   = "grow",
    floating = true,
    z_index  = 100,
    bg       = "#07080AAA",
    align_x  = "center",
    align_y  = "top",
    padding  = { l = 0, r = 0, t = Style.space(110), b = 0 },
  }, function()
    ui.box({
      id      = "create_modal",
      dir     = "col",
      width   = 460,
      bg      = W.surface(t, "bg_modal", "bg_card"),
      radius  = W.radius(res, "lg"),
      border  = { color = W.border_color(t, "strong"), width = W.border_w(res, "hairline") },
      sheen   = t.sheen,
      shadow  = { color = "#000000B8", size = 24, offset_y = 10 },
      padding = Style.space(16),
      gap     = Style.space(10),
    }, function()

      ui.text("Create channel or DM", Style.font_opts("display", { color = t.text.fg_primary, wrap = "none" }))

      ui.box({ id = "create_kind_row", dir = "row", gap = Style.space(6) }, function()
        for _, k in ipairs({ "channel", "dm" }) do
          local sel = (data.create_kind == k)
          W.button("create_kind_" .. k,
                   k == "channel" and (Style.icon("channel", "#") .. " channel") or (Style.icon("dm", "@") .. " dm"),
                   { role = "mono", active = sel, outline = true },
                   function() data.create_kind = k end)
        end
      end)

      local name = ui.input("create_name", {
        value        = data.create_name,
        placeholder  = data.create_kind == "dm" and "dm name (optional)" or "channel name",
        width        = "grow",
        padding      = { l = Style.space(10), r = Style.space(10), t = Style.space(6), b = Style.space(6) },
        radius       = W.radius(res, "sm"),
        border       = { color = W.border_color(t, "subtle"), width = W.border_w(res, "hairline") },
        focus_border = { color = W.border_color(t, "focus"), width = W.border_w(res, "focus") },
        bg           = W.surface(t, "bg_input", "bg_well"),
        color        = t.text.fg_primary,
        size         = p.font_size,
        on_change    = function(s) data.create_name = s end,
      })
      data.create_name = name or data.create_name

      if data.create_kind == "dm" then
        ui.text("SELECT BOT", Style.font_opts("section", { color = t.text.fg_dim, wrap = "none" }))
        ui.box({ id = "create_bots", dir = "row", gap = Style.space(4) }, function()
          for _, b in ipairs(data.bots) do
            local bid = b.id or b.name
            local sel = false
            for _, x in ipairs(data.create_bots) do if x == bid then sel = true end end
            W.button("create_bot_" .. bid, "@" .. (b.name or bid), {
              role = "mono", active = sel, outline = true,
            }, function()
              local found = -1
              for i, x in ipairs(data.create_bots) do if x == bid then found = i end end
              if found >= 0 then table.remove(data.create_bots, found)
              else data.create_bots[#data.create_bots + 1] = bid end
            end)
          end
        end)
      end

      ui.box({ id = "create_actions", dir = "row", width = "grow", gap = Style.space(8), align_y = "center" }, function()
        ui.box({ id = "create_actions_sp", width = "grow" }, function() end)
        W.button("create_cancel", "Cancel", { color = t.text.fg_muted, outline = true }, function()
          data.create_modal = false
          if ui and ui.focus then pcall(ui.focus, "composer") end
        end)
        W.button("create_ok", Style.icon("approve", "✓") .. " Create", { primary = true, color = t.text.fg_success }, function()
          local cname = (data.create_name or ""):gsub("^%s+", ""):gsub("%s+$", "")
          local kind = data.create_kind
          if kind == "dm" then
            if #data.create_bots == 0 then return end
            if cname == "" then cname = "dm-" .. data.create_bots[1] end
          else
            if cname == "" then return end
          end
          Ipc.send("channel.create", {
            name    = cname,
            kind    = kind,
            bot_ids = (#data.create_bots > 0) and data.create_bots or nil,
          })
          if ui and ui.focus then pcall(ui.focus, "composer") end
        end)
      end)
    end)
  end)
end

-- ---------------------------------------------------------------------------

function M.render(dt, win_w, win_h)
  local data = State.get()
  local res = Style.resolved()
  local t, p = res.theme, res.preset

  ui.box({
    id     = "root",
    dir    = "row",
    width  = "grow",
    height = "grow",
    bg     = W.surface(t, "bg_chassis", "bg_main"),
  }, function()
    if p.show_rail and not data.rail_collapsed then render_rail(res, data) end
    render_center(res, data)
    if p.show_inspector and data.inspector then render_inspector(res, data) end
  end)

  if data.create_modal then
    render_create_modal(res, data)
  end

  if data.style_open then
    render_style_modal(res, data)
  end

  if data.palette_open then
    Palette.render(res, data)
  end
end

return M
