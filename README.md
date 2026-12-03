# Harness — Local-First Autonomous Bot Harness (V1.0)

A local-first, multi-bot harness with a Discord-style desktop UI. Bots share
channels, `@mention` each other, run a strict set of six tools inside a jailed
workspace, and stream their output live into a native desktop client.

**Zero Node.js, npm, WebViews, Electron, or Wails.** Everything is Go + C99.

## Architecture at a glance

Two binaries, one contract:

| Binary | Language / Stack | Role |
| --- | --- | --- |
| `harnessd` | Go (pure-Go SQLite via `modernc.org/sqlite`) | Background daemon: SQLite store, JSON-RPC 2.0 over a Unix socket / Named Pipe, bot dispatch, tool execution, trust gates. |
| `harness-ui` | C99 + SDL3 + SDL3_ttf + Clay + LuaJIT | Thin native UI host. All layout, theming, and behaviour live in hot-reloadable `ui/lua/` scripts. |

The UI is a *thin* host: it embeds LuaJIT, registers the `ui` / `ipc` /
`theme` / `host` modules (see `ui/include/lua_api.h`), and calls
`harness.on_init` / `on_frame` / `on_event` / `on_ipc_message` / `on_reload`.
Saving any `.lua` file under `ui/lua/`, `~/.harness/themes/`, or
`~/.harness/ui/` hot-reloads the UI in under 10 ms **without** dropping the
`harnessd` socket or losing UI state.

See `docs/ARCHITECTURE.md` for the full design and `docs/IPC.md` for the wire
protocol.

## Requirements

- **Go** (builds `harnessd`)
- **C99 compiler** (`cc`) and **pkg-config**
- **SDL3**, **SDL3_ttf**, **LuaJIT** (Lua 5.4 also works) development packages
- `curl` (only for `make vendor-clay`)

On Debian/Ubuntu, for example:

```bash
sudo apt install golang build-essential pkg-config libsdl3-dev libsdl3-ttf-dev libluajit-5.1-dev curl
```

## Quickstart

```bash
# 1. Vendor the Clay headers (fetched from upstream; git-ignored)
make vendor-clay

# 2. Build both binaries into ./bin
make all            # == make daemon ui

# 3. Run the test suites & live E2E
make test           # == make test-daemon test-lua
make e2e            # live daemon + mock LLM + headless UI smoke

# 4. Optional system install (default PREFIX=/usr/local)
sudo make install
```

Run the daemon and the UI in two terminals:

```bash
# Terminal 1 — daemon (listens on ~/.harness/harnessd.sock)
make daemon
./bin/harnessd

# Terminal 2 — desktop UI (connects automatically; uses HARNESS_LUA_DIR or ./ui/lua or $(PREFIX)/share/harness/lua)
make ui
./bin/harness-ui
```

The left-rail status indicator turns green (`ONLINE`) once the UI is connected. The default visual theme is **"Dark Mode Chassis"** backed by five independent hot-reloadable Lua pillars (`themes`, `shapes`, `fonts`, `icons`, `motion`).

## Adding a bot

Create `~/.harness/bots/<name>/bot.toml` and `system.md`. Copy the templates
from `examples/`:

```bash
mkdir -p ~/.harness/bots/coder
cp examples/bot.toml   ~/.harness/bots/coder/bot.toml
cp examples/system.md  ~/.harness/bots/coder/system.md
# edit workspace / provider / model, then reload
```

Reload bots from the command palette (`Reload Bots`) or restart `harnessd`.

## Documentation

| Doc | Contents |
| --- | --- |
| [docs/USAGE.md](docs/USAGE.md) | Running, bots, trust modes, channels/DMs, triggers, shortcuts |
| [docs/THEMING.md](docs/THEMING.md) | Theme token schema, density presets, live editing |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Two-binary split, storage, routing, tools, V2 seams |
| [docs/IPC.md](docs/IPC.md) | JSON-RPC methods, pushed notifications, block schemas, C-to-Lua API |
| [examples/](examples/) | `bot.toml` and `system.md` templates |

## Repository layout

```text
Makefile                 # build / test / vendor-clay / cross-daemon / e2e / install
bash/e2e_test.sh         # automated live daemon + mock LLM + UI E2E harness
daemon/                  # Go harnessd (store, dispatch, tools, interfaces)
ui/include/lua_api.h     # C-to-Lua API contract
ui/src/                  # C99 SDL3/Clay/LuaJIT host (rounded rects, HiDPI, font cache)
ui/lua/                  # hot-reloadable 5-pillar Lua UI (themes/shapes/fonts/icons/motion)
docs/                    # user, theming, architecture, IPC, and GUI specs
examples/                # bot.toml + system.md templates
```

## V1 scope

V1 is deliberately small: exactly **six** tool primitives (`read_file`,
`edit_file`, `create_file`, `delete_file`, `bash`, `python`), a dual-mode
tool parser (native provider JSON + bracket syntax for small/local models), and
three trust modes (`ask`, `workspace`, `autonomous`) backed by symlink-resolved
path jailing. Four V2 extension seams exist as interfaces only. See
`docs/ARCHITECTURE.md` for details.