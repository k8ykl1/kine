# Clay UI Layout Library (Vendoring)

This directory holds the single-header Clay layout library and its SDL3 renderer:
- `clay.h` — from `https://raw.githubusercontent.com/nicbarker/clay/main/clay.h`
- `clay_renderer_SDL3.c` — from `https://raw.githubusercontent.com/nicbarker/clay/main/renderers/SDL3/clay_renderer_SDL3.c`

Run from repo root when online:

```sh
make vendor-clay
```

Or copy both files manually into `ui/vendor/clay/` if building offline.
