# Theming & Density Presets

The harness UI is styled entirely by hot-reloadable Lua files. Editing any
theme or preset file applies in under 10 ms without dropping the `harnessd`
socket or losing UI state.

## Where files live

| Location | Purpose |
| --- | --- |
| `ui/lua/themes/*.lua` | Built-in themes shipped with the app |
| `ui/lua/presets.lua` | The 3 fixed density presets |
| `~/.harness/themes/<name>.lua` | User overrides (deep-merged over the built-in of the same name) |
| `~/.harness/ui/` | User Lua UI overrides |

A user file at `~/.harness/themes/discord_dark.lua` is merged **on top of**
the built-in `discord_dark` theme, so you only need to specify the tokens you
want to change.

## Theme token schema

Every theme returns a table with these semantic groups. Colors are
`"#RRGGBBAA"` strings.

```lua
return {
  name = "my_theme",

  surface = {
    bg_rail, bg_main, bg_inspector, bg_card,
    bg_input, bg_hover, bg_active, bg_modal,
  },

  text = {
    fg_primary, fg_muted, fg_dim,
    fg_accent, fg_danger, fg_success, fg_warn,
  },

  status = {           -- live status dots
    idle, thinking, tool_running, waiting_approval, error,
  },

  diff = {
    diff_add_bg, diff_add_fg,
    diff_del_bg, diff_del_fg,
    diff_hunk_fg,
  },

  border = { subtle },

  radius = { sm, md, lg },
}
```

## Density presets

Presets control spacing and density, independent of colors. Select one from
the left rail or the command palette (`Cmd/Ctrl+K`).

| Preset | Rail | Inspector | Row gap | Msg pad | Font | Auto-collapse tools | Single-line meta |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `compact` | yes | no | 2 | 4 | 13 | yes | yes |
| `comfortable` | yes | no | 8 | 10 | 15 | no | no |
| `zen` | no | no | 10 | 12 | 15 | no | no |

`zen` hides both side panels to maximize the message stream.

## Live editing tips

1. Copy a built-in theme to `~/.harness/themes/` and edit the copy.
2. Change a single token (e.g. `fg_accent`) and save — the UI updates instantly.
3. To reset, delete your override file; the built-in is used again.
4. Theme and preset selection persist across reloads because UI state is kept
   in `_G.__HARNESS_STATE`.

## Programmatic API

The `theme` module (see `ui/lua/theme.lua`) mirrors the host `theme.*` API:

```lua
theme.load(name)        -- -> merged theme table, err
theme.current()         -- -> active theme table
theme.set_theme(name)   -- switch theme
theme.set_density(p)    -- "compact" | "comfortable" | "zen"
theme.density()         -- -> active preset name
theme.resolved()        -- -> { theme, preset, density, name }
```