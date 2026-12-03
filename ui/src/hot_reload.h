#ifndef HARNESS_HOT_RELOAD_H
#define HARNESS_HOT_RELOAD_H

#include <stdbool.h>

typedef struct HotReload HotReload;

/* Watches project Lua (root/blocks/themes) and ~/.harness/{themes,ui}. */
HotReload *hot_reload_new(const char *project_lua_dir,
                          const char *project_blocks_dir,
                          const char *project_themes_dir,
                          const char *home_themes_dir,
                          const char *home_ui_dir,
                          void (*on_change)(void *userdata),
                          void *userdata);

/* Call once per frame with a monotonic millisecond clock. */
void hot_reload_poll(HotReload *h, double now_ms);

/* Forces the change callback (used by host.reload_lua()). */
void hot_reload_force(HotReload *h);

void hot_reload_free(HotReload *h);

#endif /* HARNESS_HOT_RELOAD_H */
