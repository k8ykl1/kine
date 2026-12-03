# IPC Protocol & C-to-Lua API

Harness uses **NDJSON / JSON-RPC 2.0** over a single local socket. This
document is the wire contract; the authoritative source is `.agents/SPEC.md` §8
and `ui/include/lua_api.h`.

## 1. Transport & framing

- **Transport:** Unix Domain Socket `~/.harness/harnessd.sock` (mode `0600`) on
  Linux/macOS; Named Pipe `\\.\pipe\harnessd` on Windows.
- **Framing:** one UTF-8 JSON object per line (`\n`).
- **Max line size:** 1 MiB (`HARNESS_IPC_MAX_LINE`).
- Requests carry a monotonically increasing `id`; responses echo it. Pushed
  notifications carry a `method` and no `id`.

## 2. Client → Daemon requests

Envelope: `{"jsonrpc":"2.0","id":1,"method":"...","params":{...}}`

| Method | Params | Result |
| --- | --- | --- |
| `daemon.ping` | `{}` | `{"pong":true,"version":"1.0.0"}` |
| `daemon.status` | `{}` | `{"uptime_sec":12,"db_path":"...","bots":3}` |
| `channel.list` | `{}` | `{"channels":[...]}` |
| `channel.create` | `{"name":"general","kind":"channel","bot_ids":["coder"]}` | `{"channel":{...}}` |
| `channel.history` | `{"channel_id":"...","limit":100,"before_id":""}` | `{"messages":[...]}` |
| `channel.send_message` | `{"channel_id":"...","text":"@coder fix bug"}` | `{"message":{...}}` |
| `channel.continue_chain` | `{"channel_id":"...","message_id":"..."}` | `{"ok":true}` |
| `channel.set_trust_override` | `{"channel_id":"...","bot_id":"...","trust_mode":"ask"}` | `{"ok":true}` |
| `bot.list` | `{}` | `{"bots":[...]}` |
| `bot.reload` | `{}` | `{"bots":[...]}` |
| `tool.approve` | `{"approval_id":"...","decision":"approve_once\|approve_session\|deny","note":""}` | `{"ok":true}` |
| `tool.cancel` | `{"call_id":"..."}` | `{"ok":true}` |
| `trigger.list` | `{"channel_id":""}` | `{"triggers":[...]}` |
| `trigger.create` | `{"bot_id":"...","channel_id":"...","kind":"...","spec":{...}}` | `{"trigger":{...}}` |
| `trigger.delete` | `{"trigger_id":"..."}` | `{"ok":true}` |

Errors use the standard JSON-RPC envelope:
`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"boom"}}`.

## 3. Daemon → Client pushed notifications

Envelope: `{"jsonrpc":"2.0","method":"<event>","params":{...}}`

### `channel:message`

```json
{"channel_id":"...","message":{"id":"...","sender_type":"bot","sender_id":"coder","hop_count":1,"chain_paused":false,"created_at":"...","blocks":[...]}}
```

### `bot:status`

```json
{"bot_id":"coder","channel_id":"...","state":"idle|thinking|tool_running|waiting_approval|error","tokens_in":120,"tokens_out":45,"error":""}
```

### `tool:output`

```json
{"channel_id":"...","message_id":"...","block_id":"...","call_id":"...","stream":"stdout|stderr","chunk":"...","seq":1,"done":false,"exit_code":0}
```

### `approval:requested`

```json
{"approval_id":"...","channel_id":"...","message_id":"...","bot_id":"coder","tool":"bash","args":{"command":"rm -rf tmp"},"reason":"bash requires approval in workspace mode","workspace":"/path"}
```

## 4. The four fixed message blocks (`payload_json`)

Each entry in a message's `blocks[]` has `{ id, block_type, seq, payload }`
(`payload` arrives as `payload_json` and is decoded by the UI).

### `markdown`

```json
{"text":"...","streaming":true}
```

### `terminal`

```json
{"call_id":"...","tool":"bash|python","command":"...","stdout":"...","stderr":"...","exit_code":0,"running":true}
```

### `diff`

```json
{"file_path":"...","hunks":[{"old_start":1,"old_count":3,"new_start":1,"new_count":4,"lines":[" ...","-...","+..."]}]}
```

### `approval`

```json
{"approval_id":"...","bot_id":"coder","tool":"bash","args":{},"reason":"...","status":"pending|approve_once|approve_session|deny","note":""}
```

## 5. C-to-Lua API summary

Registered into Lua by `harness_lua_register` (see `ui/include/lua_api.h`).

### `ui.*` — layout primitives

| Call | Notes |
| --- | --- |
| `ui.box(opts, children_fn)` | `opts`: `id`, `dir` (`"row"`\|`"col"`), `width`/`height` (`"fit"`\|`"grow"`\|number), `padding` (number or `{l,r,t,b}`), `gap`, `bg` (`"#RRGGBBAA"`), `border` (`{color,width}` where `width` is number or `{l,r,t,b}`), `radius` (number or `{tl,tr,bl,br}`), `align_x`, `align_y`, `floating`, `z_index`, `offset`, `clip` |
| `ui.text(str, opts)` | `opts`: `color`, `size`, `font` (`"sans"`\|`"mono"`\|`"display"`), `weight` (`"normal"`\|`"bold"`\|`"italic"`\|`"bold_italic"`), `line_height`, `letter_spacing`, `wrap` (`"words"`\|`"none"`), `align` |
| `ui.scroll(id, opts, children_fn)` | `opts`: `width`, `height`, `vertical`, `horizontal`, `auto_bottom` (sticky), `padding`, `gap`, `bg`, `border`, `radius`, `scrollbar` (`{thumb,width}`) |
| `ui.input(id, opts) -> text` | `opts`: `value`, `placeholder`, `placeholder_color`, `multiline`, `width`, `height`, `padding`, `bg`, `color`, `border`, `focus_border`, `radius`, `size`, `font`, `weight`, `on_change`, `on_submit` |
| `ui.on_click(id, fn)` | Register a click callback for element `id` in the current frame |
| `ui.is_hovered(id) -> bool` | |
| `ui.focus(id)` / `ui.focused_id()` | Move / query focus (`nil` clears focus) |
| `ui.set_clipboard(str)` / `ui.get_clipboard() -> str` | SDL clipboard |
| `ui.measure_text(str, opts) -> {width,height}` | Measure rendered text metrics |

### `ipc.*` — daemon wire

| Call | Notes |
| --- | --- |
| `ipc.send(method, params_tbl) -> id` | Serialises a JSON-RPC request and writes it non-blockingly; returns the request id (or `nil, err`) |
| `ipc.on(event_name, fn)` | Handler for pushed notifications (`channel:message`, `bot:status`, `tool:output`, `approval:requested`) or internal events (`connected`, `disconnected`) |
| `ipc.is_connected() -> bool` | |

### `theme.*` — styling

| Call | Notes |
| --- | --- |
| `theme.load(name_or_path) -> table, err` | |
| `theme.current() -> table` | |
| `theme.set_density(preset)` | `"compact"` \| `"comfortable"` \| `"zen"` |
| `theme.density() -> string` | |

### `host.*` — environment

| Call | Notes |
| --- | --- |
| `host.log(level, msg)` | `level`: `"debug"`\|`"info"`\|`"warn"`\|`"error"` |
| `host.platform() -> string` | `"linux"` \| `"macos"` \| `"windows"` |
| `host.home_dir() -> string` | Resolved user home directory |
| `host.lua_dir() -> string` | Resolved Lua UI root (`$HARNESS_LUA_DIR`, `./ui/lua`, or `$(PREFIX)/share/harness/lua`) |
| `host.list_dir(path) -> table` | Sorted filenames in `path` (drop-in pack discovery) |
| `host.set_fonts(spec_tbl) -> bool` | Apply `{sans,sans_bold,sans_italic,mono,mono_bold,display,display_bold}` with fallback |
| `host.now_ms() -> number` | Monotonic millisecond clock |
| `host.display_scale() -> number` | Window display scale factor |
| `host.set_window_title(str)` | Set OS window title |
| `host.reload_lua()` | Trigger a manual hot-reload of Lua UI & `~/.harness/` |
| `host.quit()` | Request a clean UI shutdown (daemon keeps running) |