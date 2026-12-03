/*
 * harness-ui: thin C99 host for the Lua-driven SDL3 + Clay interface.
 *
 * The host owns only platform plumbing: window/renderer, fonts, IPC, hot
 * reload and the 60fps frame pump. All layout and interaction decisions live
 * in ui/lua/ and are made through the API declared in ui/include/lua_api.h.
 */
/* Clay is vendored upstream code; keep its own warnings out of our -Werror build. */
#if defined(__GNUC__)
#pragma GCC diagnostic push
#pragma GCC diagnostic ignored "-Wunused-parameter"
#pragma GCC diagnostic ignored "-Wunused-variable"
#pragma GCC diagnostic ignored "-Wunused-function"
#pragma GCC diagnostic ignored "-Wmissing-field-initializers"
#pragma GCC diagnostic ignored "-Wsign-compare"
#endif
#define CLAY_IMPLEMENTATION
#include "clay.h"
#if defined(__GNUC__)
#pragma GCC diagnostic pop
#endif

#include "ui_host.h"
#include "ipc_client.h"
#include "hot_reload.h"
#include "render.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static HarnessUIHost g_host;
static Clay_Arena g_clay_arena;
static void *g_clay_memory = NULL;
static bool g_running = true;

/* ---------------------------------------------------------------- vtable */

static bool v_ipc_send_line(HarnessUIHost *host, const char *line, size_t len) {
    return host && host->ipc && ipc_client_send(host->ipc, line, len);
}

static bool v_ipc_is_connected(HarnessUIHost *host) {
    return host && ipc_client_is_connected(host->ipc);
}

static void v_set_clipboard(HarnessUIHost *host, const char *text) {
    (void)host;
    SDL_SetClipboardText(text);
}

static const char *v_get_clipboard(HarnessUIHost *host) {
    if (!host) {
        return "";
    }
    if (host->clipboard_tmp) {
        SDL_free(host->clipboard_tmp);
    }
    host->clipboard_tmp = SDL_GetClipboardText();
    return host->clipboard_tmp ? host->clipboard_tmp : "";
}

static void v_request_reload(HarnessUIHost *host) {
    host->reload_requested = true;
}

static void v_request_quit(HarnessUIHost *host) {
    host->quit_requested = true;
}

static const char *v_home_dir(HarnessUIHost *host) {
    return host->home_dir;
}

static void v_log_msg(HarnessUIHost *host, const char *level, const char *msg) {
    (void)host;
    if (strcmp(level, "debug") == 0) {
        SDL_LogDebug(SDL_LOG_CATEGORY_APPLICATION, "%s", msg);
    } else if (strcmp(level, "warn") == 0) {
        SDL_LogWarn(SDL_LOG_CATEGORY_APPLICATION, "%s", msg);
    } else if (strcmp(level, "error") == 0) {
        SDL_LogError(SDL_LOG_CATEGORY_APPLICATION, "%s", msg);
    } else {
        SDL_LogInfo(SDL_LOG_CATEGORY_APPLICATION, "%s", msg);
    }
}

static const char *v_lua_dir(HarnessUIHost *host) {
    return (host && host->lua_dir[0]) ? host->lua_dir : "ui/lua";
}

static bool v_set_fonts(HarnessUIHost *host, const HarnessFontSpec *spec) {
    return harness_ui_apply_font_spec(host, spec);
}

static uint64_t v_now_ms(HarnessUIHost *host) {
    (void)host;
    return SDL_GetTicks();
}

static float v_display_scale(HarnessUIHost *host) {
    return (host && host->display_scale > 0.0f) ? host->display_scale : 1.0f;
}

static void v_set_window_title(HarnessUIHost *host, const char *title) {
    if (host && host->window && title) {
        SDL_SetWindowTitle(host->window, title);
    }
}

const HarnessHostVTable g_harness_vtable = {
    v_ipc_send_line,
    v_ipc_is_connected,
    v_set_clipboard,
    v_get_clipboard,
    v_request_reload,
    v_request_quit,
    v_home_dir,
    v_log_msg,
    v_lua_dir,
    v_set_fonts,
    v_now_ms,
    v_display_scale,
    v_set_window_title,
};

void harness_host_log(const char *level, const char *msg) {
    v_log_msg(NULL, level, msg);
}

/* ------------------------------------------------------------- platform */

/* host.home_dir() must be the resolved user home, not ~/.harness. */
static void locate_home(char *out, size_t cap) {
    const char *base = NULL;
#ifdef _WIN32
    base = SDL_getenv("USERPROFILE");
    if (!base) {
        base = SDL_getenv("HOMEPATH");
    }
#else
    base = SDL_getenv("HOME");
#endif
    if (base && *base) {
        snprintf(out, cap, "%s", base);
    } else {
        snprintf(out, cap, ".");
    }
}

static void locate_harness_dir(char *out, size_t cap, const char *home) {
    snprintf(out, cap, "%s/.harness", home);
}

static void locate_platform(char *out, size_t cap) {
#if defined(__APPLE__)
    snprintf(out, cap, "macos");
#elif defined(_WIN32)
    snprintf(out, cap, "windows");
#else
    snprintf(out, cap, "linux");
#endif
}

static bool has_init_lua(const char *dir) {
    if (!dir || !*dir) {
        return false;
    }
    char path[1200];
    snprintf(path, sizeof(path), "%s/init.lua", dir);
    FILE *f = fopen(path, "rb");
    if (f) {
        fclose(f);
        return true;
    }
    return false;
}

static void resolve_lua_dir(char *out, size_t cap) {
    const char *env = SDL_getenv("HARNESS_LUA_DIR");
    if (env && has_init_lua(env)) {
        snprintf(out, cap, "%s", env);
        return;
    }
    if (has_init_lua("ui/lua")) {
        snprintf(out, cap, "ui/lua");
        return;
    }
    const char *base = SDL_GetBasePath();
    if (base && *base) {
        char candidate[1024];
        int n = snprintf(candidate, sizeof(candidate), "%s../share/harness/lua", base);
        if (n > 0 && (size_t)n < sizeof(candidate) && has_init_lua(candidate)) {
            snprintf(out, cap, "%s", candidate);
            return;
        }
        n = snprintf(candidate, sizeof(candidate), "%sshare/harness/lua", base);
        if (n > 0 && (size_t)n < sizeof(candidate) && has_init_lua(candidate)) {
            snprintf(out, cap, "%s", candidate);
            return;
        }
    }
    if (has_init_lua("/usr/local/share/harness/lua")) {
        snprintf(out, cap, "/usr/local/share/harness/lua");
        return;
    }
    snprintf(out, cap, "ui/lua");
}

static void update_window_scale(HarnessUIHost *host) {
    if (!host || !host->window || !host->renderer) {
        return;
    }
    float ds = SDL_GetWindowDisplayScale(host->window);
    float pd = SDL_GetWindowPixelDensity(host->window);
    host->display_scale = ds > 0.0f ? ds : 1.0f;
    host->pixel_density = pd > 0.0f ? pd : 1.0f;
    SDL_SetRenderScale(host->renderer, host->pixel_density, host->pixel_density);
}

static void clay_error_handler(Clay_ErrorData error) {
    char buf[1024];
    snprintf(buf, sizeof(buf), "clay: %s", error.errorText.chars);
    harness_host_log("error", buf);
}

/* ------------------------------------------------------------- lua init */

static bool load_lua_entry(lua_State *L, const char *dir) {
    char path[1200];
    snprintf(path, sizeof(path), "%s/init.lua", dir);
    if (luaL_loadfile(L, path) != LUA_OK) {
        char buf[1536];
        snprintf(buf, sizeof(buf), "lua load %s: %s", path, lua_tostring(L, -1));
        harness_host_log("warn", buf);
        lua_pop(L, 1);
        return false;
    }
    if (lua_pcall(L, 0, 0, 0) != LUA_OK) {
        char buf[1536];
        snprintf(buf, sizeof(buf), "lua init %s: %s", path, lua_tostring(L, -1));
        harness_host_log("error", buf);
        lua_pop(L, 1);
        return false;
    }
    return true;
}

static void setup_lua_path(lua_State *L, const char *dir) {
    lua_getglobal(L, "package");
    if (!lua_istable(L, -1)) {
        lua_pop(L, 1);
        return;
    }
    lua_getfield(L, -1, "path");
    const char *old = lua_tostring(L, -1);
    lua_pushfstring(L, "%s/?.lua;%s/?/init.lua;%s", dir, dir, old ? old : "");
    lua_setfield(L, -3, "path");
    lua_pop(L, 2);
}

static bool reloadable_module(const char *name) {
    if (!name || strcmp(name, "state") == 0) {
        return false; /* keep _G.__HARNESS_STATE alive across reloads */
    }
    static const char *const prefixes[] = {
        "blocks.", "themes.", "shapes.", "fonts.", "icons.", "motion.", NULL,
    };
    for (int i = 0; prefixes[i]; i++) {
        if (strncmp(name, prefixes[i], strlen(prefixes[i])) == 0) {
            return true;
        }
    }
    static const char *const exact[] = {
        "init", "style", "theme", "presets", "ipc", "layout", "palette", "ansi", NULL,
    };
    for (int i = 0; exact[i]; i++) {
        if (strcmp(name, exact[i]) == 0) {
            return true;
        }
    }
    return false;
}

static void clear_reloadable_modules(lua_State *L) {
    lua_getglobal(L, "package");
    if (!lua_istable(L, -1)) {
        lua_pop(L, 1);
        return;
    }
    lua_getfield(L, -1, "loaded");
    if (!lua_istable(L, -1)) {
        lua_pop(L, 2);
        return;
    }
    int loaded_idx = lua_gettop(L);
    lua_pushnil(L);
    while (lua_next(L, loaded_idx) != 0) {
        const char *name = lua_tostring(L, -2);
        if (reloadable_module(name)) {
            lua_pushvalue(L, -2);
            lua_pushnil(L);
            lua_rawset(L, loaded_idx);
        }
        lua_pop(L, 1);
    }
    lua_pop(L, 2);
}

static void reload_lua(HarnessUIHost *host) {
    lua_State *L = host->L;
    if (!L) {
        return;
    }
    clear_reloadable_modules(L);
    load_lua_entry(L, host->lua_dir);
    harness_lua_call_reload(L);
}

static void on_reload_request(void *userdata) {
    HarnessUIHost *host = (HarnessUIHost *)userdata;
    host->reload_requested = true;
}

/* ------------------------------------------------------------ event loop */

static void handle_sdl_event(HarnessUIHost *host, const SDL_Event *ev,
                             float *mx, float *my, bool *mouse_down,
                             float *scroll_x, float *scroll_y) {
    lua_State *L = host->L;
    switch (ev->type) {
    case SDL_EVENT_QUIT:
        host->quit_requested = true;
        break;
    case SDL_EVENT_WINDOW_RESIZED:
    case SDL_EVENT_WINDOW_PIXEL_SIZE_CHANGED:
    case SDL_EVENT_WINDOW_DISPLAY_SCALE_CHANGED:
        update_window_scale(host);
        if (ev->type == SDL_EVENT_WINDOW_RESIZED) {
            harness_lua_call_event(L, "resize", NULL, (int)ev->window.data1, (int)ev->window.data2,
                                   SDL_GetModState(), NULL);
        }
        break;
    case SDL_EVENT_MOUSE_MOTION:
        *mx = ev->motion.x;
        *my = ev->motion.y;
        break;
    case SDL_EVENT_MOUSE_BUTTON_DOWN:
        *mouse_down = true;
        harness_lua_call_event(L, "mouse", "left", (int)ev->button.x, (int)ev->button.y,
                               SDL_GetModState(), NULL);
        break;
    case SDL_EVENT_MOUSE_BUTTON_UP:
        *mouse_down = false;
        harness_lua_call_event(L, "mouse", "released", (int)ev->button.x, (int)ev->button.y,
                               SDL_GetModState(), NULL);
        break;
    case SDL_EVENT_MOUSE_WHEEL:
        *scroll_x += ev->wheel.x * 28.0f;
        *scroll_y += ev->wheel.y * 28.0f;
        break;
    case SDL_EVENT_TEXT_INPUT:
        harness_lua_call_event(L, "text", NULL, (int)*mx, (int)*my,
                               SDL_GetModState(), ev->text.text);
        break;
    case SDL_EVENT_KEY_DOWN:
        if (!ev->key.repeat) {
            harness_lua_call_event(L, "key", SDL_GetKeyName(ev->key.key),
                                   (int)*mx, (int)*my, SDL_GetModState(), NULL);
        }
        break;
    default:
        break;
    }
}

static void pump_ipc(HarnessUIHost *host) {
    IpcClient *ipc = host->ipc;
    if (!ipc) {
        return;
    }
    size_t len = 0;
    char *line;
    while ((line = ipc_client_take_line(ipc, &len)) != NULL) {
        harness_lua_call_ipc_line(host->L, line, len);
        free(line);
    }
}

/* ------------------------------------------------------------------ main */

int main(int argc, char *argv[]) {
    (void)argc;
    (void)argv;

    memset(&g_host, 0, sizeof(g_host));
    locate_home(g_host.home_dir, sizeof(g_host.home_dir));
    locate_platform(g_host.platform, sizeof(g_host.platform));
    resolve_lua_dir(g_host.lua_dir, sizeof(g_host.lua_dir));
    g_host.display_scale = 1.0f;
    g_host.pixel_density = 1.0f;
    g_host.next_request_id = 0;

    if (!SDL_Init(SDL_INIT_VIDEO | SDL_INIT_EVENTS)) {
        fprintf(stderr, "harness-ui: SDL_Init failed: %s\n", SDL_GetError());
        return 1;
    }
    if (!TTF_Init()) {
        fprintf(stderr, "harness-ui: TTF_Init failed: %s\n", SDL_GetError());
        SDL_Quit();
        return 1;
    }

    harness_ui_init_default_fonts(&g_host);

    SDL_Window *window = SDL_CreateWindow("harness — Dark Mode Chassis", 1280, 800,
                                          SDL_WINDOW_RESIZABLE | SDL_WINDOW_HIGH_PIXEL_DENSITY);
    if (!window) {
        fprintf(stderr, "harness-ui: SDL_CreateWindow failed: %s\n", SDL_GetError());
        goto fail_fonts;
    }
    SDL_Renderer *renderer = SDL_CreateRenderer(window, NULL);
    if (!renderer) {
        fprintf(stderr, "harness-ui: SDL_CreateRenderer failed: %s\n", SDL_GetError());
        goto fail_window;
    }
    SDL_StartTextInput(window);
    g_host.window = window;
    g_host.renderer = renderer;
    g_host.vsync_enabled = SDL_SetRenderVSync(renderer, 1);
    update_window_scale(&g_host);

    g_host.text_engine = TTF_CreateRendererTextEngine(renderer);
    if (!g_host.text_engine) {
        fprintf(stderr, "harness-ui: TTF_CreateRendererTextEngine failed: %s\n", SDL_GetError());
        goto fail_renderer;
    }

    int win_w = 1280, win_h = 800;
    SDL_GetWindowSize(window, &win_w, &win_h);
    uint32_t arena_size = Clay_MinMemorySize();
    g_clay_memory = calloc(1, arena_size);
    if (!g_clay_memory) {
        fprintf(stderr, "harness-ui: Clay arena allocation failed\n");
        goto fail_engine;
    }
    g_clay_arena = Clay_CreateArenaWithCapacityAndMemory(arena_size, g_clay_memory);
    Clay_Initialize(g_clay_arena, (Clay_Dimensions){(float)win_w, (float)win_h},
                    (Clay_ErrorHandler){clay_error_handler, NULL});
    Clay_SetMeasureTextFunction(harness_ui_measure_text, &g_host);

    g_host.L = luaL_newstate();
    if (!g_host.L) {
        fprintf(stderr, "harness-ui: luaL_newstate failed\n");
        goto fail_arena;
    }
    luaL_openlibs(g_host.L);
    setup_lua_path(g_host.L, g_host.lua_dir);
    harness_lua_register(g_host.L, &g_host, &g_harness_vtable);
    if (load_lua_entry(g_host.L, g_host.lua_dir)) {
        harness_lua_call_init(g_host.L);
    } else {
        harness_host_log("warn", "init.lua missing; waiting for hot-reload");
    }

    char harness_dir[2048];
    locate_harness_dir(harness_dir, sizeof(harness_dir), g_host.home_dir);

#ifdef _WIN32
    const char *ipc_path = "\\\\.\\pipe\\harnessd";
#else
    char ipc_path[2160];
    snprintf(ipc_path, sizeof(ipc_path), "%s/harnessd.sock", harness_dir);
#endif
    g_host.ipc = ipc_client_new(ipc_path);
    g_host.hot_reload = hot_reload_new(g_host.lua_dir, harness_dir,
                                       on_reload_request, &g_host);
    if (!g_host.hot_reload) {
        harness_host_log("warn", "hot reload watcher unavailable");
    }

    harness_host_log("info", "harness-ui ready");

    Uint64 last_ticks = SDL_GetTicks();
    float mx = 0, my = 0, scroll_x = 0, scroll_y = 0;
    bool mouse_down = false;
    bool was_connected = false;

    while (g_running && !g_host.quit_requested) {
        SDL_Event ev;
        if (SDL_WaitEventTimeout(&ev, 16)) {
            do {
                handle_sdl_event(&g_host, &ev, &mx, &my, &mouse_down, &scroll_x, &scroll_y);
            } while (SDL_PollEvent(&ev));
        }
        if (g_host.quit_requested) {
            break;
        }

        Uint64 now_ticks = SDL_GetTicks();
        double dt_ms = (double)(now_ticks - last_ticks);
        if (dt_ms < 1.0) {
            dt_ms = 1.0;
        }
        if (dt_ms > 100.0) {
            dt_ms = 100.0;
        }
        last_ticks = now_ticks;

        ipc_client_poll(g_host.ipc, (double)now_ticks);
        bool connected = ipc_client_is_connected(g_host.ipc);
        if (connected != was_connected) {
            was_connected = connected;
            harness_lua_call_ipc_event(g_host.L, connected ? "connected" : "disconnected");
        }
        pump_ipc(&g_host);
        hot_reload_poll(g_host.hot_reload, (double)now_ticks);
        if (g_host.reload_requested) {
            g_host.reload_requested = false;
            hot_reload_force(g_host.hot_reload);
            reload_lua(&g_host);
        }

        SDL_GetWindowSize(window, &win_w, &win_h);
        Clay_SetLayoutDimensions((Clay_Dimensions){(float)win_w, (float)win_h});
        Clay_SetPointerState((Clay_Vector2){mx, my}, mouse_down);
        Clay_UpdateScrollContainers(true, (Clay_Vector2){scroll_x, scroll_y},
                                    (float)(dt_ms / 1000.0));
        scroll_x = 0;
        scroll_y = 0;

        Clay_BeginLayout();
        harness_lua_call_frame(g_host.L, dt_ms, win_w, win_h);
        Clay_RenderCommandArray commands = Clay_EndLayout((float)(dt_ms / 1000.0));

        SDL_SetRenderDrawColor(renderer, 11, 13, 17, 255);
        SDL_RenderClear(renderer);
        harness_ui_render(&g_host, &commands);
        SDL_RenderPresent(renderer);
        if (!g_host.vsync_enabled) {
            SDL_Delay(16);
        }
    }

    hot_reload_free(g_host.hot_reload);
    ipc_client_free(g_host.ipc);
    if (g_host.L) {
        lua_close(g_host.L);
    }

fail_arena:
    free(g_clay_memory);
    g_clay_memory = NULL;
fail_engine:
    if (g_host.text_engine) {
        TTF_DestroyRendererTextEngine(g_host.text_engine);
    }
fail_renderer:
    if (g_host.renderer) {
        SDL_DestroyRenderer(g_host.renderer);
    }
fail_window:
    if (g_host.window) {
        SDL_DestroyWindow(g_host.window);
    }
fail_fonts:
    harness_ui_render_shutdown();
    if (g_host.clipboard_tmp) {
        SDL_free(g_host.clipboard_tmp);
        g_host.clipboard_tmp = NULL;
    }
    TTF_Quit();
    SDL_Quit();
    return 0;
}
