-- ui/lua/test_smoke.lua
-- Standalone smoke test: run with `luajit ui/lua/test_smoke.lua`
-- Asserts IPC routing into State, theme/density persistence across a simulated
-- hot-reload, and a clean multi-block render (no array paddings, no dup IDs).

local script_dir = (arg and arg[0] or "test_smoke.lua"):match("^(.*)/") or "."
package.path = script_dir .. "/?.lua;" .. script_dir .. "/?/init.lua;" .. package.path

-- ---------------------------------------------------------------------------
-- Host stubs (must exist before requiring modules that call them)
-- ---------------------------------------------------------------------------

host = { home_dir = function() return "/tmp/kilo/nohome" end,
         log = function() end, reload_lua = function() end, quit = function() end }

local next_id = 0
local sent = {}
local ipc_handlers = {}
ipc = {
  send = function(method, params)
    next_id = next_id + 1
    sent[#sent + 1] = { id = next_id, method = method, params = params }
    return next_id
  end,
  on = function(ev, fn) ipc_handlers[ev] = fn end,
  is_connected = function() return true end,
}
local function find_id(method)
  for i = #sent, 1, -1 do
    if sent[i].method == method then return sent[i].id end
  end
  return nil
end

local seen_ids, dup_ids, array_padding = {}, {}, {}
local function note_id(id)
  if type(id) ~= "string" then return end
  if seen_ids[id] then dup_ids[#dup_ids + 1] = id else seen_ids[id] = true end
end
local function check_padding(o)
  local pd = o and o.padding
  if type(pd) == "table" and pd.l == nil and pd.r == nil and pd.t == nil and pd.b == nil
     and (pd[1] ~= nil or pd[2] ~= nil) then
    array_padding[#array_padding + 1] = "array padding"
  end
end
local click_handlers = {}
ui = {
  box = function(o, fn) note_id(o.id); check_padding(o); if fn then fn() end end,
  text = function() end,
  scroll = function(id, o, fn) note_id(id); check_padding(o); if fn then fn() end end,
  input = function(id, o) note_id(id); check_padding(o); return (o and o.value) or "" end,
  on_click = function(id, fn) click_handlers[id] = fn end,
  is_hovered = function() return false end,
  focus = function() end,
  focused_id = function() return nil end,
  set_clipboard = function() end,
  get_clipboard = function() return "" end,
}

-- ---------------------------------------------------------------------------
-- Tiny assert helpers
-- ---------------------------------------------------------------------------

local passed = 0
local function ok(cond, msg)
  if not cond then error("ASSERT FAILED: " .. msg, 2) end
  passed = passed + 1
end

-- ---------------------------------------------------------------------------
-- 1) IPC routing into State
-- ---------------------------------------------------------------------------

local Ipc   = require("ipc")
local State = require("state")
Ipc.init()

local id1 = Ipc.send("channel.list", {})
Ipc.handle_line('{"jsonrpc":"2.0","id":' .. id1 ..
  ',"result":{"channels":[{"id":"c1","name":"general","kind":"channel","max_hops":8}]}}')
ok(#State.data.channels == 1 and State.data.channels[1].id == "c1", "channel.list -> State")
ok(State.data.active_channel_id == "c1", "active_channel_id selected")

local hid = find_id("channel.history")
ok(hid ~= nil, "channel.history auto-sent after channel.list")
Ipc.handle_line('{"jsonrpc":"2.0","id":' .. hid ..
  ',"result":{"messages":[{"id":"m1","sender_type":"user","sender_id":"u","hop_count":0,' ..
  '"created_at":"t","blocks":[{"id":"b1","block_type":"terminal","seq":0,' ..
  '"payload_json":"{\\"call_id\\":\\"call1\\",\\"tool\\":\\"bash\\",\\"command\\":\\"ls\\",' ..
  '\\"stdout\\":\\"\\",\\"stderr\\":\\"\\",\\"running\\":true}"}]}]}}')
ok(#State.data.messages["c1"] == 1, "channel.history -> messages")
local b1 = State.find_block("b1")
ok(b1 and b1.payload.call_id == "call1", "payload_json decoded into block")

local bid = Ipc.send("bot.list", {})
Ipc.handle_line('{"jsonrpc":"2.0","id":' .. bid .. ',"result":{"bots":[{"id":"coder","name":"coder"}]}}')
ok(#State.data.bots == 1 and State.data.bots[1].id == "coder", "bot.list -> State")

local tid = find_id("trigger.list")
Ipc.handle_line('{"jsonrpc":"2.0","id":' .. tid ..
  ',"result":{"triggers":[{"id":"t1","kind":"cron","spec":{"schedule":"0 * * * *"}}]}}')
ok(#State.data.triggers["c1"] == 1, "trigger.list -> State")

Ipc.handle_line('{"jsonrpc":"2.0","method":"tool:output","params":{"channel_id":"c1",' ..
  '"message_id":"m1","block_id":"b1","call_id":"call1","stream":"stdout","chunk":"hello\\n",' ..
  '"seq":1,"done":false}}')
Ipc.handle_line('{"jsonrpc":"2.0","method":"tool:output","params":{"channel_id":"c1",' ..
  '"message_id":"m1","block_id":"b1","call_id":"call1","stream":"stderr","chunk":"oops\\n",' ..
  '"seq":2,"done":true,"exit_code":1}}')
ok(b1.payload.stdout == "hello\n" and b1.payload.stderr == "oops\n", "tool:output chunks appended")
ok(b1.payload.running == false and b1.payload.exit_code == 1, "tool:output done+exit")

Ipc.handle_line('{"jsonrpc":"2.0","method":"approval:requested","params":{"approval_id":"a1",' ..
  '"channel_id":"c1","message_id":"m1","bot_id":"coder","tool":"bash",' ..
  '"args":{"command":"rm -rf tmp"},"reason":"workspace"}}')
local ab = State.data.approvals["a1"]
ok(ab and ab.payload.status == "pending" and ab.block_type == "approval", "approval:requested -> pending")

Ipc.handle_line('{"jsonrpc":"2.0","method":"channel:message","params":{"channel_id":"c1",' ..
  '"message":{"id":"m2","sender_type":"bot","sender_id":"coder","hop_count":1,' ..
  '"chain_paused":false,"created_at":"t2","blocks":[{"id":"b2","block_type":"markdown",' ..
  '"seq":0,"payload":{"text":"# hi","streaming":false}}]}}}')
ok(#State.data.messages["c1"] == 2, "channel:message -> upsert message")

-- existing message upsert overwrites scalar fields (chain_paused true -> false)
Ipc.handle_line('{"jsonrpc":"2.0","method":"channel:message","params":{"channel_id":"c1",' ..
  '"message":{"id":"m1","sender_type":"user","sender_id":"u","hop_count":0,' ..
  '"chain_paused":true,"created_at":"t"}}}')
local m1
for _, m in ipairs(State.data.messages["c1"]) do if m.id == "m1" then m1 = m end end
ok(m1 and m1.chain_paused == true, "chain_paused set true on upsert")
Ipc.handle_line('{"jsonrpc":"2.0","method":"channel:message","params":{"channel_id":"c1",' ..
  '"message":{"id":"m1","sender_type":"user","sender_id":"u","hop_count":0,' ..
  '"chain_paused":false,"created_at":"t"}}}')
ok(m1 and m1.chain_paused == false, "chain_paused overwritten to false on upsert")

-- tool.approve RPC success updates the approval status/note immediately
local aid = Ipc.send("tool.approve", { approval_id = "a1", decision = "approve_once", note = "ok" })
Ipc.handle_line('{"jsonrpc":"2.0","id":' .. aid .. ',"result":{"ok":true}}')
ok(ab.payload.status == "approve_once" and ab.payload.note == "ok", "tool.approve -> status/note updated")

local eid = Ipc.send("channel.send_message", { channel_id = "c1", text = "x" })
Ipc.handle_line('{"jsonrpc":"2.0","id":' .. eid .. ',"error":{"code":-32000,"message":"boom"}}')
ok(State.data.last_error == "boom", "RPC error -> last_error")

-- ---------------------------------------------------------------------------
-- 2) Theme/density persist across a simulated hot-reload
-- ---------------------------------------------------------------------------

local Theme = require("theme")
Theme.init()
ok(Theme.set_density("compact"), "set_density compact")
ok(Theme.set_theme("solarized_dark"), "set_theme solarized_dark")
ok(Theme.density() == "compact" and Theme.current().name == "solarized_dark", "pre-reload selection")

for k, _ in pairs(package.loaded) do
  if k ~= "state" then package.loaded[k] = nil end
end
local Theme2 = require("theme")
Theme2.init()
ok(Theme2.density() == "compact", "density persists across reload (got " .. tostring(Theme2.density()) .. ")")
ok(Theme2.current() and Theme2.current().name == "solarized_dark", "theme persists across reload")

-- ---------------------------------------------------------------------------
-- 3) Multi-block render: no array paddings, no duplicate Clay IDs
-- ---------------------------------------------------------------------------

local harness = require("init")
harness.on_init()

local d = State.get()
d.connected = true
d.last_error = "boom"
d.inspector = true
d.create_modal = true
d.create_kind = "dm"
d.create_name = "dm-coder"
d.create_bots = { "coder" }
d.palette_open = true
d.palette_query = ""
d.channels = { { id = "c1", name = "general", kind = "channel", max_hops = 8, bots = { "coder" } } }
d.bots = { { id = "coder", name = "coder", status = "idle", trust_mode = "workspace", workspace_root = "/work" } }
d.active_channel_id = "c1"
d.triggers = { c1 = { { id = "t1", kind = "cron", spec = { schedule = "0 * * * *" } } } }
d.messages = { c1 = { { id = "m1", channel_id = "c1", sender_type = "bot", sender_id = "coder",
  hop_count = 1, created_at = "t", chain_paused = true } } }
d.blocks = { m1 = {
  { id = "b_md", block_type = "markdown", seq = 0,
    payload = { text = "# T\ninline `c`\n```\na\n```\ntext\n```\nb\n```\n", streaming = false } },
  { id = "b_t", block_type = "terminal", seq = 1,
    payload = { call_id = "x", tool = "bash", command = "ls", stdout = "ok\n", stderr = "", exit_code = 0, running = false } },
  { id = "b_d", block_type = "diff", seq = 2,
    payload = { file_path = "a.go", hunks = { { old_start = 1, old_count = 1, new_start = 1, new_count = 2,
      lines = { " ctx", "-o", "+n" } } } } },
  { id = "b_a", block_type = "approval", seq = 3,
    payload = { approval_id = "a1", bot_id = "coder", tool = "bash", args = { command = "rm" },
      reason = "r", status = "pending", note = "" } },
} }

seen_ids, dup_ids, array_padding = {}, {}, {}
harness.on_frame(16, 1200, 800)
ok(#dup_ids == 0, "no duplicate Clay IDs (dupes: " .. table.concat(dup_ids, ",") .. ")")
ok(#array_padding == 0, "no array-style padding tables (" .. #array_padding .. ")")

-- Static scan: no `padding = { <digit>` in shipped Lua.
local files = {
  "layout.lua", "palette.lua", "theme.lua", "presets.lua", "state.lua", "ipc.lua", "init.lua", "ansi.lua",
  "blocks/markdown.lua", "blocks/terminal.lua", "blocks/diff.lua", "blocks/approval.lua",
}
for _, rel in ipairs(files) do
  local f = io.open(script_dir .. "/" .. rel, "r")
  if f then
    for line in f:lines() do
      if line:find("padding = { %d") then
        array_padding[#array_padding + 1] = rel .. ": " .. line
      end
    end
    f:close()
  end
end
ok(#array_padding == 0, "static scan: no array paddings (" .. table.concat(array_padding, "; ") .. ")")

-- ---------------------------------------------------------------------------
-- 4) channel.create payload omits empty bot_ids (no `{}` object sent to Go)
-- ---------------------------------------------------------------------------

local function last_sent(method)
  for i = #sent, 1, -1 do
    if sent[i].method == method then return sent[i] end
  end
  return nil
end

d.create_modal = true
d.create_kind = "channel"
d.create_name = "newchan"
d.create_bots = {}
click_handlers = {}
harness.on_frame(16, 1200, 800)
ok(click_handlers["create_ok"] ~= nil, "create_ok button registered")
click_handlers["create_ok"]()
local created = last_sent("channel.create")
ok(created ~= nil, "channel.create sent")
ok(created and created.params.bot_ids == nil, "channel.create omits empty bot_ids")

print("SMOKE OK — " .. passed .. " assertions passed")