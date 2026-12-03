# Harness — User Guide

A local-first, multi-bot harness with a Discord-style desktop UI. This guide
covers running it, adding bots, trust modes, channels/DMs, and shortcuts.

## 1. Running

```bash
# Terminal 1 — the daemon (SQLite store + JSON-RPC over a Unix socket)
make daemon
./bin/harnessd            # listens on ~/.harness/harnessd.sock

# Terminal 2 — the desktop UI (SDL3 + Clay + LuaJIT)
make ui
./bin/harness-ui

# Or install system-wide (binaries + Lua UI into $(PREFIX)/share/harness/lua)
sudo make install
harnessd &
harness-ui
```

When installed outside the repo, `harness-ui` resolves Lua scripts from `$HARNESS_LUA_DIR`, `./ui/lua`, `<exe_dir>/../share/harness/lua`, or `/usr/local/share/harness/lua`.

The UI connects to `harnessd` automatically. The rail indicator turns `ONLINE` when connected. All runtime state lives under `~/.harness/`:

```text
~/.harness/
  harness.db          # SQLite (WAL)
  harnessd.sock       # IPC socket
  bots/<name>/        # bot.toml + system.md
  themes/<name>.lua   # user theme overrides (hot-reloaded)
  shapes/<name>.lua   # user shape/geometry packs (hot-reloaded)
  fonts/<name>.lua    # user font stacks (hot-reloaded)
  icons/<name>.lua    # user icon packs (hot-reloaded)
  motion/<name>.lua   # user motion profiles (hot-reloaded)
  ui/                 # user Lua UI overrides (hot-reloaded)
```

## 2. Adding a bot

Create `~/.harness/bots/<name>/bot.toml` (see `examples/bot.toml`) and
`~/.harness/bots/<name>/system.md` (see `examples/system.md`).

**Cloud / OpenAI-compatible provider:**

```toml
name = "coder"
display_name = "Coder Bot"
workspace = "/path/to/project"
trust_mode = "workspace"

[provider]
type = "openai_compat"
base_url = "https://api.openai.com/v1"
api_key_env = "OPENAI_API_KEY"
model = "gpt-4o-mini"
native_tools = true
```

**Local Ollama / llama-server:**

```toml
[provider]
type = "openai_compat"
base_url = "http://127.0.0.1:11434/v1"   # Ollama
# base_url = "http://127.0.0.1:8080/v1"  # llama-server
model = "qwen2.5-coder:14b"
native_tools = false                      # use bracket syntax for small models
```

Reload bots from the command palette (`Reload Bots`) or restart `harnessd`.

## 3. Trust modes & approvals

Each bot has a `trust_mode` (overridable per channel in the Inspector):

| Mode | Behaviour |
| --- | --- |
| `ask` | Every write, delete, outside-workspace access, `bash`, `python` blocks on approval. |
| `workspace` | Reads/creates/edits inside the workspace auto-run; deletes, outside access, `bash`/`python` block on approval. |
| `autonomous` | All six tools auto-run (still obeying path jailing and `hard_delete_allowed`). |

When a tool needs approval, an inline **Trust Gate** bar appears in the message
stream with **Approve Once**, **Approve for Session**, and **Deny** (plus an
optional note). Session approvals are scoped per `(channel, bot, tool)`.

## 4. Channels, DMs, mentions & loop prevention

- **Shared channels** (`#general`, `#ops`, …) are created with the rail's
  `+ Channel` button or the palette's `New Channel / DM` command.
- **DMs** are created the same way with kind `@ dm` and one or more bots.
- Bots stay silent in shared channels unless **@mentioned** by a user or bot,
  the channel is a DM, or a trigger fires.
- Every reply increments `hop_count`. If a bot mentions another bot and the
  next hop would exceed the channel's `max_hops` (default 8), the chain pauses
  and a **Continue chain?** banner appears — click it to resume.

## 5. Triggers

The Inspector lists a channel's triggers (`cron`, `fsnotify`, `webhook`) with
their schedule/path/url. Use `+ Cron` to add a schedule and `Delete` to remove
one. Triggers can make a bot speak without a mention.

## 6. Keyboard shortcuts

| Shortcut | Action |
| --- | --- |
| `Cmd/Ctrl + K` | Open the command palette |
| `Cmd/Ctrl + B` | Collapse / expand the left rail |
| `Cmd/Ctrl + ,` | Open the 5-pillar Appearance Customizer |
| `↑` / `↓` | Move selection in the palette |
| `Enter` | Select palette item / send message |
| `Shift + Enter` | Newline in the composer |
| `Cmd/Ctrl + V` | Paste clipboard into focused input |
| `Esc` | Close palette / modal / inspector |

## 7. Theming & Modular Customization

See `docs/THEMING.md`. Edit or drop files into `~/.harness/{themes,shapes,fonts,icons,motion}/` and changes hot-reload in under 10 ms; all 5 pillar selections and density persist across reloads.