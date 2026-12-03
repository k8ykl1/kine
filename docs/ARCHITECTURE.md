# Architecture

Harness V1.0 is a local-first, multi-bot harness split across two cooperating
binaries that communicate over a single JSON-RPC 2.0 socket. This document
describes the split, the storage model, message routing, the tool layer, and
the V2 extension seams.

## 1. Two-binary split

```text
            NDJSON / JSON-RPC 2.0 over UDS (0600) / Named Pipe
  ┌──────────────────────┐  ◄──────────────────────────►  ┌───────────────────────┐
  │      harnessd        │                                │      harness-ui       │
  │  (Go background      │   channel:message              │  (C99 + SDL3 + Clay   │
  │   daemon)            │   bot:status                   │   + LuaJIT host)      │
  │                      │   tool:output                  │                       │
  │  SQLite (WAL) store  │   approval:requested           │  embeds LuaJIT,       │
  │  bot dispatch        │                                │  registers ui/ipc/    │
  │  tool execution      │   ◄─── requests (id,method) ───  theme/host modules,  │
  │  trust gates         │                                │  runs ui/lua/*.lua    │
  └──────────────────────┘                                └───────────────────────┘
                                                                    │ hot-reload <10ms
                                                                    ▼
                                                          ui/lua/**, ~/.harness/themes/,
                                                          ~/.harness/ui/
```

- **`harnessd`** owns all durable state and side effects: the SQLite database,
  bot configuration, the LLM provider loop, tool execution, and trust gating.
  It never renders pixels.
- **`harness-ui`** is a *thin* native host. It embeds LuaJIT and exposes four
  host modules (`ui`, `ipc`, `theme`, `host`) plus a `harness` lifecycle table
  implemented in `ui/lua/init.lua`. All layout, styling, and interaction live
  in Lua, which is hot-reloadable.

### Lifecycle contract (`ui/include/lua_api.h`)

The C host calls these globals on the `harness` table:

| Function | When |
| --- | --- |
| `harness.on_init()` | Once after the Lua VM and IPC are initialised |
| `harness.on_frame(dt_ms, win_w, win_h)` | Every frame, inside Clay begin/end layout |
| `harness.on_event(ev)` | `ev = { type="key"\|"mouse"\|"text"\|"resize", ... }` |
| `harness.on_ipc_message(raw_json_line)` | Main thread, per NDJSON line from `harnessd` |
| `harness.on_reload()` | Immediately after hot-reloading Lua scripts |

### Hot reload & 5-pillar style engine

Saving any `.lua` file in `ui/lua/**` (`blocks/`, `themes/`, `shapes/`, `fonts/`,
`icons/`, `motion/`) or `~/.harness/{themes,shapes,fonts,icons,motion,ui}/`
triggers a host reload in **under 10 ms**. The `harnessd` socket is untouched,
and UI state + selected style pillars persist across reloads in
`_G.__HARNESS_STATE` (see `ui/lua/state.lua` and `ui/lua/style.lua`).

## 2. Storage model & `~/.harness/`

All runtime state lives under `~/.harness/`:

```text
~/.harness/
  harness.db                  # SQLite database (WAL mode)
  harnessd.sock               # Unix Domain Socket (Windows: \\.\pipe\harnessd)
  harnessd.pid                # Optional daemon lock/pid file
  .harness-trash/             # Default destination for delete_file (soft-delete)
  bots/<bot_name>/
    bot.toml                  # Bot config (provider, model, trust_mode, workspace, triggers)
    system.md                 # Bot system prompt
  themes/                     # User live-editable Lua themes (watched, <10ms hot-reload)
  ui/                         # User Lua UI overrides (watched, <10ms hot-reload)
```

### SQLite (WAL) pragmas

Every connection opens with:

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;
```

WAL mode lets the UI's read-only history queries run concurrently with the
daemon's writes. The core tables are `channels`, `bots`, `channel_bots`,
`messages`, `message_blocks`, `tool_approvals`, and `triggers` (full DDL in
`.agents/SPEC.md` §3). `message_blocks.payload_json` holds the per-block JSON
described in `docs/IPC.md`.

## 3. Multi-bot routing & loop prevention

Bots stay silent in a shared channel unless one of three things happens:

1. A user or another bot **`@mentions`** the bot.
2. The channel **`kind == "dm"`** (the user message targets the DM's bot).
3. A **trigger** fires (`cron`, `fsnotify`, or a `127.0.0.1` webhook).

Every message carries a `hop_count` (a user message is `0`; a bot reply is
`parent.hop_count + 1`). When a bot `@mentions` another bot and the next hop
would reach the channel's `max_hops` (default **8**), the daemon:

- stops dispatching,
- sets `chain_paused = 1` on the message, and
- emits an inline **"Continue chain?"** prompt.

The user resumes the chain with `channel.continue_chain`, which clears
`chain_paused` and re-enables dispatch.

## 4. Tool layer

### Exactly six V1 primitives

| Tool | Key args | Notes |
| --- | --- | --- |
| `read_file` | `path`, `start_line?`, `end_line?` | |
| `edit_file` | `path`, `old_text`, `new_text` | Emits a unified `DiffHunk` slice |
| `create_file` | `path`, `content` | `MkdirAll` inside the workspace root |
| `delete_file` | `path`, `hard?` | Soft-delete to `.harness-trash` unless `hard` + `hard_delete_allowed` |
| `bash` | `command`, `timeout_sec?` | Streams stdout/stderr; supports `CancelTool` |
| `python` | `code`, `timeout_sec?` | Runs in the bot/shared venv; streams output; returns exit code |

### Dual-mode parser

1. **Native provider JSON** — OpenAI `tool_calls`, Anthropic `tool_use`,
   Gemini `functionCall`.
2. **Bracket syntax** (for small / local models that lack native tool calling):
   - Single line: `[read_file path="main.go" start_line=1 end_line=50]`
   - Multiline block:
     ```text
     [create_file path="src/hello.go"]
     package main
     [/create_file]
     ```
     ```text
     [edit_file path="src/hello.go"]
     <<<
     old lines
     ===
     new lines
     >>>
     [/edit_file]
     ```

### Trust modes & path jailing

Each bot has a `trust_mode` (overridable per channel):

| Mode | Auto-runs | Blocks on approval |
| --- | --- | --- |
| `ask` | nothing | all writes/deletes, outside-workspace access, `bash`, `python` |
| `workspace` | `read_file` / `create_file` / `edit_file` inside the workspace | `delete_file`, outside access, `bash` (unless it matches `allowed_bash_prefixes` with no shell metacharacters `;&\|$`>`<`), `python` |
| `autonomous` | all six tools | still obeys `hard_delete_allowed` and path sanity |

**Symlink-resolved path jailing** (`filepath.EvalSymlinks`):

1. Resolve `workspaceRoot` with `EvalSymlinks`.
2. Resolve the target (or nearest existing ancestor for `create_file`).
3. Reject if `filepath.Rel(root, target)` starts with `..` or is absolute.
4. In `workspace` mode a violation escalates to an approval gate.

Session approvals (`approve_session`) are scoped per
`(channel_id, bot_id, tool_name)`. `bash` / `python` run in their own process
group (`Setpgid` on Unix, Job Object on Windows); `CancelTool` sends `SIGKILL`
to `-pgid` and closes pipes cleanly with no leaked reader goroutines.

## 5. V2 extension seams (interfaces only in V1)

V1 ships four Go interfaces with minimal/noop implementations. V2 plugs in
backends without changing the wire contract.

| Seam | Package | V1 | V2 direction |
| --- | --- | --- | --- |
| `ExecutionBackend` | `daemon/internal/backend` | `HostBackend` (local process) | Scriptable Linux MicroVMs |
| `ContextMiddleware` | `daemon/internal/context` | Rolling history window | Graph-vector memory, curator, inbound compression, outbound verbosity |
| `ToolRegistry` | `daemon/internal/tools` | The 6 core primitives | Graph web search, self-modifying / disposable tools |
| `SidecarSupervisor` | `daemon/internal/sidecar` | `NoopSupervisor` | Supervise memory / search / sandbox daemons over UDS / Named Pipe |

These seams are owned by Antigravity and must not be modified without Lead
Architect approval.