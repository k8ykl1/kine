# Theming & 5-Pillar Modular Customization

The harness UI defaults to **"Dark Mode Chassis"** (matte anodized charcoal surfaces, recessed wells, 1px hairline seams) and decouples styling into **five independent, hot-reloadable Lua pillars** plus **three density presets**. Editing or switching any layer applies live in under 10 ms without dropping the `harnessd` socket or losing UI state.

## 1. The Five Modular Pillars

| Pillar | Built-in Dir | User Drop-in Dir | Built-in Packs |
| --- | --- | --- | --- |
| **1. Palette & Surfaces** | `ui/lua/themes/*.lua` | `~/.harness/themes/` | `chassis_dark` *(default)*, `discord_dark`, `solarized_dark` |
| **2. Shapes & Geometry** | `ui/lua/shapes/*.lua` | `~/.harness/shapes/` | `precision` *(default)*, `sharp`, `soft`, `brutalist` |
| **3. Typography & Fonts** | `ui/lua/fonts/*.lua` | `~/.harness/fonts/` | `instrument` *(default)*, `editorial`, `compact_mono` |
| **4. Iconography** | `ui/lua/icons/*.lua` | `~/.harness/icons/` | `geometric` *(default)*, `ascii`, `nerd` |
| **5. Motion & Timing** | `ui/lua/motion/*.lua` | `~/.harness/motion/` | `snappy` *(default)*, `fluid`, `reduced` |

Any `*.lua` file dropped into `~/.harness/<pillar>/` is discovered automatically via `host.list_dir` and appears in both the **Style Customizer** (`Cmd/Ctrl + ,` or rail `Style` button) and the **Command Palette** (`Cmd/Ctrl + K`).

## 2. Theme Token Schema

Colors use `"#RRGGBBAA"` hex strings. Partial user overrides in `~/.harness/themes/<name>.lua` are deep-merged onto the base pack (`chassis_dark` defaults fill any omitted token):

```lua
return {
  name = "my_theme",
  surface = {
    bg_chassis, bg_rail, bg_main, bg_inspector,
    bg_well, bg_card, bg_input, bg_hover, bg_active, bg_modal, bg_badge,
  },
  text = {
    fg_primary, fg_muted, fg_dim, fg_accent, fg_danger, fg_success, fg_warn,
  },
  status = {
    idle, thinking, tool_running, waiting_approval, error,
  },
  diff = {
    diff_add_bg, diff_add_fg, diff_del_bg, diff_del_fg, diff_hunk_fg,
  },
  border = { subtle, strong, focus, warn },
}
```

## 3. Shapes, Typography, Icons & Motion Packs

- **Shapes (`shapes/*.lua`):** `radius.{xs,sm,md,lg,pill}`, `border.{hairline,focus,accent,divider}`, `spacing_scale`.
- **Fonts (`fonts/*.lua`):** `spec = { sans, sans_bold, sans_italic, mono, mono_bold, display, display_bold }` (font filename/stem or full path, synced via `host.set_fonts` with automatic fallback to system defaults) + `roles.{prose,mono,display,section}`.
- **Icons (`icons/*.lua`):** `glyphs` map keyed by semantic intent (`channel`, `dm`, `bot`, `rail_open`, `rail_close`, `palette`, `inspector`, `style`, `send`, `approve`, `approve_session`, `deny`, `kill`, `copy`, `expand`, `collapse`, `plus`, `delete`, `warn`, `cron`, `fsnotify`, `webhook`, `status_*`).
- **Motion (`motion/*.lua`):** `hover_ms`, `modal_ms`, `pulse_ms`, `reduced` (`true` disables transitions and status pulses).

## 4. Density Presets

| Preset | Rail | Inspector | Row gap | Msg pad | Font | Auto-collapse tools | Single-line meta |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `compact` | yes | no | 2 | 4 | 13 | yes | yes |
| `comfortable` | yes | no | 8 | 10 | 15 | no | no |
| `zen` | no | no | 10 | 12 | 15 | no | no |

## 5. Graceful Fallbacks & Hot Reload

If a custom pack contains syntax errors or references a missing font file, `ui/lua/style.lua` and the C99 host log a warning and fall back cleanly to the Dark Mode Chassis defaults without crashing or breaking layout. All 5 pillar selections and density persist across reloads in `_G.__HARNESS_STATE`.
