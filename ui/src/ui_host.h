#ifndef HARNESS_UI_HOST_H
#define HARNESS_UI_HOST_H

#include "lua_api.h"

#include <SDL3/SDL.h>
#include <SDL3_ttf/SDL_ttf.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct IpcClient IpcClient;
typedef struct HotReload HotReload;

#define HARNESS_FONT_SLOTS 12

/* Opaque in lua_api.h; the concrete definition lives here (ui/src ownership). */
struct HarnessUIHost {
    lua_State *L;
    SDL_Window *window;
    SDL_Renderer *renderer;
    TTF_TextEngine *text_engine;

    char font_paths[HARNESS_FONT_SLOTS][512];
    uint32_t font_gen;
    float display_scale;
    float pixel_density;
    bool vsync_enabled;

    IpcClient *ipc;
    HotReload *hot_reload;

    uint64_t next_request_id;
    bool quit_requested;
    bool reload_requested;
    char *clipboard_tmp;

    char home_dir[1024];
    char lua_dir[1024];
    char platform[16];
};

extern const HarnessHostVTable g_harness_vtable;

/* Forward declarations used by lua_bridge.c event handling. */
int harness_lua_register(lua_State *L, HarnessUIHost *host, const HarnessHostVTable *vtable);
bool harness_lua_call_init(lua_State *L);
bool harness_lua_call_frame(lua_State *L, double dt_ms, int win_w, int win_h);
bool harness_lua_call_event(lua_State *L, const char *event_type, const char *key_or_btn,
                            int x, int y, uint32_t mods, const char *text_utf8);
bool harness_lua_call_ipc_line(lua_State *L, const char *json_line, size_t len);
void harness_lua_call_ipc_event(lua_State *L, const char *event);
bool harness_lua_call_reload(lua_State *L);

/* Logging helper shared by all ui/src modules. */
void harness_host_log(const char *level, const char *msg);

#ifdef __cplusplus
}
#endif

#endif /* HARNESS_UI_HOST_H */
