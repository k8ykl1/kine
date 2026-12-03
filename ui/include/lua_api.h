#ifndef HARNESS_LUA_API_H
#define HARNESS_LUA_API_H

#include <stdint.h>
#include <stdbool.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#include <lua.h>
#include <lauxlib.h>
#include <lualib.h>

/*
 * C-to-Lua API Contract (V1.0 — Extended Wave 3 Customization Surface)
 * -------------------------------------------------------------------
 * Owned by Antigravity. Implemented by ui/src/, consumed by ui/lua/.
 *
 * Lifecycle functions expected on global table `harness` (defined by ui/lua/init.lua):
 *   harness.on_init()                         -- called once after Lua VM & IPC init
 *   harness.on_frame(dt_ms, win_w, win_h)     -- called every frame inside Clay_BeginLayout..EndLayout
 *   harness.on_event(ev)                      -- ev = { type="key"|"mouse"|"text"|"resize", ... }
 *   harness.on_ipc_message(raw_json_line)     -- called on main thread for each NDJSON line from harnessd
 *   harness.on_reload()                       -- called immediately after hot-reloading Lua scripts
 *
 * Host globals registered into Lua by `harness_lua_register`:
 *
 *   ui.box(opts, children_fn)
 *     opts: { id?: string, dir?: "row"|"col", width?: "fit"|"grow"|number,
 *             height?: "fit"|"grow"|number, padding?: number|{l,r,t,b},
 *             gap?: number, bg?: "#RRGGBBAA",
 *             border?: {color="#RRGGBBAA", width=number|{l,r,t,b}},
 *             radius?: number|{tl,tr,bl,br},
 *             sheen?: "#RRGGBBAA",
 *             shadow?: {color="#RRGGBBAA", size=number, offset_y=number},
 *             align_x?: "left"|"center"|"right", align_y?: "top"|"center"|"bottom",
 *             floating?: bool, z_index?: number, offset?: {x,y}, clip?: bool }
 *
 *   ui.text(str, opts)
 *     opts: { color?: "#RRGGBBAA", size?: number,
 *             font?: "sans"|"mono"|"display",
 *             weight?: "normal"|"bold"|"italic"|"bold_italic",
 *             line_height?: number, letter_spacing?: number,
 *             wrap?: "words"|"none", align?: "left"|"center"|"right" }
 *
 *   ui.scroll(id, opts, children_fn)
 *     opts: { width?: ..., height?: ..., vertical?: bool, horizontal?: bool,
 *             auto_bottom?: bool, padding?: ..., gap?: number, bg?: "#RRGGBBAA",
 *             border?: ..., radius?: ...,
 *             scrollbar?: {track="#RRGGBBAA", thumb="#RRGGBBAA", width=number} }
 *
 *   ui.input(id, opts) -> current_text (string)
 *     opts: { value?: string, placeholder?: string, placeholder_color?: "#RRGGBBAA",
 *             cursor_color?: "#RRGGBBAA", multiline?: bool,
 *             width?: ..., height?: ..., padding?: ..., gap?: number,
 *             bg?: "#RRGGBBAA", color?: "#RRGGBBAA",
 *             border?: ..., focus_border?: {color="#RRGGBBAA", width=number|{l,r,t,b}},
 *             radius?: ..., size?: number, font?: "sans"|"mono"|"display",
 *             weight?: "normal"|"bold"|"italic"|"bold_italic",
 *             on_change?: function(text), on_submit?: function(text) }
 *
 *   ui.on_click(id, fn)     -- registers click callback for Clay element `id` in current frame
 *   ui.is_hovered(id)       -- returns bool for element `id`
 *   ui.focus(id)            -- moves keyboard/input focus to element `id` (nil clears focus)
 *   ui.focused_id()         -- returns currently focused element id or nil
 *   ui.set_clipboard(str)   -- sets OS clipboard via SDL_SetClipboardText
 *   ui.get_clipboard()      -- gets OS clipboard string via SDL_GetClipboardText
 *   ui.measure_text(str, opts) -> { width=number, height=number }
 *
 *   ipc.send(method, params_tbl) -> uint64_id (or nil, err)
 *     Serializes {"jsonrpc":"2.0","id":<n>,"method":method,"params":params_tbl}\n
 *     and writes non-blockingly to the harnessd UDS / Named Pipe.
 *   ipc.on(event_name, fn)
 *     Registers handler for pushed notifications ("channel:message", "bot:status",
 *     "tool:output", "approval:requested") or internal events ("connected", "disconnected").
 *   ipc.is_connected() -> bool
 *
 *   theme.load(name_or_path) -> table, err
 *   theme.current() -> table
 *   theme.set_density(preset) -- "compact" | "comfortable" | "zen"
 *   theme.density() -> string
 *
 *   host.log(level, msg)        -- level: "debug"|"info"|"warn"|"error"
 *   host.platform()             -- "linux" | "macos" | "windows"
 *   host.home_dir()             -- resolved user home directory
 *   host.lua_dir()              -- resolved root directory containing init.lua
 *   host.list_dir(path)         -- returns sorted array of entry names in `path`
 *   host.set_fonts(spec_tbl)    -- updates sans/mono/display font paths (with fallback)
 *   host.now_ms()               -- monotonic millisecond clock
 *   host.display_scale()        -- current window display scale factor
 *   host.set_window_title(str)  -- sets OS window title
 *   host.reload_lua()           -- triggers manual hot-reload of Lua UI & ~/.harness/
 *   host.quit()                 -- requests clean UI shutdown (daemon stays running)
 */

#define HARNESS_IPC_MAX_LINE (1024 * 1024)

/* Font role & weight encoding packed into Clay_TextElementConfig.fontId */
#define HARNESS_FONT_ROLE_SANS    0
#define HARNESS_FONT_ROLE_MONO    1
#define HARNESS_FONT_ROLE_DISPLAY 2

#define HARNESS_FONT_WEIGHT_NORMAL      0
#define HARNESS_FONT_WEIGHT_BOLD        1
#define HARNESS_FONT_WEIGHT_ITALIC      2
#define HARNESS_FONT_WEIGHT_BOLD_ITALIC 3

#define HARNESS_FONT_ID(role, weight) ((uint16_t)((((role) & 3) << 2) | ((weight) & 3)))
#define HARNESS_FONT_ROLE_OF(id)      (((id) >> 2) & 3)
#define HARNESS_FONT_WEIGHT_OF(id)    ((id) & 3)

typedef struct HarnessFontSpec {
    const char *sans;
    const char *sans_bold;
    const char *sans_italic;
    const char *mono;
    const char *mono_bold;
    const char *display;
    const char *display_bold;
} HarnessFontSpec;

typedef struct HarnessUIHost HarnessUIHost;

/* Callback table implemented by the C99 host (ui/src/) and invoked by Lua bindings. */
typedef struct HarnessHostVTable {
    bool (*ipc_send_line)(HarnessUIHost *host, const char *json_line, size_t len);
    bool (*ipc_is_connected)(HarnessUIHost *host);
    void (*set_clipboard)(HarnessUIHost *host, const char *text);
    const char *(*get_clipboard)(HarnessUIHost *host);
    void (*request_reload)(HarnessUIHost *host);
    void (*request_quit)(HarnessUIHost *host);
    const char *(*home_dir)(HarnessUIHost *host);
    void (*log_msg)(HarnessUIHost *host, const char *level, const char *msg);
    const char *(*lua_dir)(HarnessUIHost *host);
    bool (*set_fonts)(HarnessUIHost *host, const HarnessFontSpec *spec);
    uint64_t (*now_ms)(HarnessUIHost *host);
    float (*display_scale)(HarnessUIHost *host);
    void (*set_window_title)(HarnessUIHost *host, const char *title);
} HarnessHostVTable;

/* Registers `ui`, `ipc`, `theme`, and `host` modules into the Lua state. */
int harness_lua_register(lua_State *L, HarnessUIHost *host, const HarnessHostVTable *vtable);

/* Frame / event dispatch helpers implemented in ui/src/lua_bridge.c */
bool harness_lua_call_init(lua_State *L);
bool harness_lua_call_frame(lua_State *L, double dt_ms, int win_w, int win_h);
bool harness_lua_call_event(lua_State *L, const char *event_type, const char *key_or_btn,
                            int x, int y, uint32_t mods, const char *text_utf8);
bool harness_lua_call_ipc_line(lua_State *L, const char *json_line, size_t len);
bool harness_lua_call_reload(lua_State *L);

#ifdef __cplusplus
}
#endif

#endif /* HARNESS_LUA_API_H */
