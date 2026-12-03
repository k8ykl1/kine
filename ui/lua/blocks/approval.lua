-- ui/lua/blocks/approval.lua
-- Inline Trust Gate bar. When status == "pending" it shows Approve Once,
-- Approve for Session and Deny buttons (with an optional note input),
-- dispatching Ipc.send("tool.approve", ...).

local M = {}

local Ipc = require("ipc")

local function button(id, label, color, size, fn)
  ui.box({ id = id, dir = "row", padding = { l = 10, r = 10, t = 4, b = 4 }, radius = 4, bg = "#00000000" }, function()
    ui.text(label, { color = color, size = size, wrap = "none" })
  end)
  if fn then ui.on_click(id, fn) end
end

local function args_to_string(args)
  if type(args) ~= "table" then return tostring(args or "") end
  local parts = {}
  for k, v in pairs(args) do
    parts[#parts + 1] = tostring(k) .. "=" .. tostring(v)
  end
  if #parts == 0 then return "{}" end
  return "{ " .. table.concat(parts, ", ") .. " }"
end

local function send_approve(pl, decision, note)
  Ipc.send("tool.approve", {
    approval_id = pl.approval_id,
    decision    = decision,
    note        = note or "",
  })
end

function M.render(block, ctx)
  local t = ctx.theme
  local p = ctx.preset
  local size = p.font_size
  local pl = block.payload or {}
  local id = block.id
  local status = pl.status or "pending"

  ui.box({ id = id .. "_wrap", dir = "col", width = "grow",
           bg = t.surface.bg_card, radius = t.radius.sm, padding = 8, gap = 6,
           border = { color = t.border.subtle, width = 1 } }, function()

    ui.box({ id = id .. "_h", dir = "row", width = "grow", gap = 6, align_y = "center" }, function()
      ui.text("⚠ Approval", { color = t.text.fg_warn, size = size, wrap = "none" })
      ui.text(("@%s · %s"):format(tostring(pl.bot_id or "?"), tostring(pl.tool or "?")),
              { color = t.text.fg_muted, size = size - 1, wrap = "none" })
    end)

    ui.text("args: " .. args_to_string(pl.args),
            { color = t.text.fg_dim, size = size - 1, font = "mono", wrap = "words" })
    ui.text("reason: " .. (pl.reason or ""),
            { color = t.text.fg_dim, size = size - 1, wrap = "words" })

    if status == "pending" then
      local note = ui.input(id .. "_note", {
        value       = pl.note or "",
        placeholder = "optional note",
        width       = "grow",
        bg          = t.surface.bg_input,
        color       = t.text.fg_primary,
        size        = size - 1,
        on_change   = function(s) pl.note = s end,
      })
      pl.note = note or pl.note

      ui.box({ id = id .. "_actions", dir = "row", width = "grow", gap = 6 }, function()
        button(id .. "_once", "Approve Once", t.text.fg_success, size - 1,
               function() send_approve(pl, "approve_once", pl.note) end)
        button(id .. "_session", "Approve for Session", t.text.fg_success, size - 1,
               function() send_approve(pl, "approve_session", pl.note) end)
        button(id .. "_deny", "Deny", t.text.fg_danger, size - 1,
               function() send_approve(pl, "deny", pl.note) end)
      end)
    else
      ui.text("status: " .. status, { color = t.text.fg_muted, size = size - 1, wrap = "none" })
    end
  end)
end

return M