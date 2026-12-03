#ifndef HARNESS_HOT_RELOAD_H
#define HARNESS_HOT_RELOAD_H

#include <stdbool.h>

typedef struct HotReload HotReload;

/* Watches lua_dir (+ subdirs) and harness_dir/{themes,shapes,fonts,icons,motion,ui}. */
HotReload *hot_reload_new(const char *lua_dir,
                          const char *harness_dir,
                          void (*on_change)(void *userdata),
                          void *userdata);

/* Call once per frame with a monotonic millisecond clock. */
void hot_reload_poll(HotReload *h, double now_ms);

/* Forces the change callback (used by host.reload_lua()). */
void hot_reload_force(HotReload *h);

void hot_reload_free(HotReload *h);

#endif /* HARNESS_HOT_RELOAD_H */
