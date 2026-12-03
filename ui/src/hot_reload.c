/*
 * Lua hot-reload watcher.
 *
 * Linux uses inotify (sub-10ms notification). Other POSIX systems fall back to
 * polling directory mtimes. Neither path ever touches the harnessd socket.
 */
#include "hot_reload.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>

#if defined(__linux__)
#include <errno.h>
#include <fcntl.h>
#include <sys/inotify.h>
#include <unistd.h>
#define HARNESS_USE_INOTIFY 1
#endif

#define WATCH_COUNT 5
#define DEBOUNCE_MS 40
#define POLL_INTERVAL_MS 200

struct HotReload {
    char *dirs[WATCH_COUNT];
    time_t mtimes[WATCH_COUNT];
    double last_poll_ms;
    double last_change_ms;
    void (*on_change)(void *userdata);
    void *userdata;
    bool forced;
#ifdef HARNESS_USE_INOTIFY
    int fd;
    int wd[WATCH_COUNT];
#endif
};

static char *dup_string(const char *s) {
    if (!s) {
        return NULL;
    }
    size_t n = strlen(s) + 1;
    char *out = (char *)malloc(n);
    if (out) {
        memcpy(out, s, n);
    }
    return out;
}

#ifndef HARNESS_USE_INOTIFY
static time_t dir_mtime(const char *path) {
    struct stat st;
    if (stat(path, &st) == 0 && S_ISDIR(st.st_mode)) {
        return st.st_mtime;
    }
    return (time_t)-1;
}
#endif

HotReload *hot_reload_new(const char *project_lua_dir,
                          const char *project_blocks_dir,
                          const char *project_themes_dir,
                          const char *home_themes_dir,
                          const char *home_ui_dir,
                          void (*on_change)(void *userdata),
                          void *userdata) {
    HotReload *h = (HotReload *)calloc(1, sizeof(*h));
    if (!h) {
        return NULL;
    }
    h->dirs[0] = dup_string(project_lua_dir);
    h->dirs[1] = dup_string(project_blocks_dir);
    h->dirs[2] = dup_string(project_themes_dir);
    h->dirs[3] = dup_string(home_themes_dir);
    h->dirs[4] = dup_string(home_ui_dir);
    h->on_change = on_change;
    h->userdata = userdata;
    h->last_change_ms = -1e9;

#ifdef HARNESS_USE_INOTIFY
    h->fd = -1;
    for (int i = 0; i < WATCH_COUNT; i++) {
        h->wd[i] = -1;
    }
    h->fd = inotify_init1(IN_NONBLOCK | IN_CLOEXEC);
    if (h->fd >= 0) {
        uint32_t mask = IN_CLOSE_WRITE | IN_MODIFY | IN_CREATE | IN_DELETE |
                        IN_DELETE_SELF | IN_MOVED_TO | IN_MOVED_FROM;
        for (int i = 0; i < WATCH_COUNT; i++) {
            if (h->dirs[i]) {
                h->wd[i] = inotify_add_watch(h->fd, h->dirs[i], mask);
            }
        }
    }
#else
    for (int i = 0; i < WATCH_COUNT; i++) {
        h->mtimes[i] = h->dirs[i] ? dir_mtime(h->dirs[i]) : (time_t)-1;
    }
#endif
    return h;
}

static void notify(HotReload *h, double now_ms) {
    if (now_ms - h->last_change_ms < DEBOUNCE_MS) {
        return;
    }
    h->last_change_ms = now_ms;
    if (h->on_change) {
        h->on_change(h->userdata);
    }
}

#ifdef HARNESS_USE_INOTIFY
static void poll_inotify(HotReload *h, double now_ms) {
    char buf[4096] __attribute__((aligned(__alignof__(struct inotify_event))));
    for (;;) {
        ssize_t n = read(h->fd, buf, sizeof(buf));
        if (n <= 0) {
            break;
        }
        bool relevant = false;
        for (char *p = buf; p < buf + n;) {
            struct inotify_event *ev = (struct inotify_event *)p;
            /* Reload on .lua changes, or when a watched dir itself changes. */
            if ((ev->mask & (IN_DELETE_SELF | IN_MOVE_SELF)) ||
                (ev->len > 0 && strstr(ev->name, ".lua") != NULL)) {
                relevant = true;
            }
            p += sizeof(struct inotify_event) + ev->len;
        }
        if (relevant) {
            notify(h, now_ms);
        }
    }
}

static void refresh_watches(HotReload *h) {
    uint32_t mask = IN_CLOSE_WRITE | IN_MODIFY | IN_CREATE | IN_DELETE |
                    IN_DELETE_SELF | IN_MOVED_TO | IN_MOVED_FROM;
    for (int i = 0; i < WATCH_COUNT; i++) {
        if (!h->dirs[i]) {
            continue;
        }
        if (h->wd[i] < 0) {
            h->wd[i] = inotify_add_watch(h->fd, h->dirs[i], mask);
        }
    }
}
#endif /* HARNESS_USE_INOTIFY */

void hot_reload_poll(HotReload *h, double now_ms) {
    if (!h) {
        return;
    }
    if (h->forced) {
        h->forced = false;
        notify(h, now_ms);
    }
#ifdef HARNESS_USE_INOTIFY
    if (h->fd < 0) {
        return;
    }
    if (now_ms - h->last_poll_ms >= POLL_INTERVAL_MS) {
        h->last_poll_ms = now_ms;
        refresh_watches(h);
    }
    poll_inotify(h, now_ms);
#else
    if (now_ms - h->last_poll_ms < POLL_INTERVAL_MS) {
        return;
    }
    h->last_poll_ms = now_ms;
    for (int i = 0; i < WATCH_COUNT; i++) {
        time_t mtime = h->dirs[i] ? dir_mtime(h->dirs[i]) : (time_t)-1;
        if (mtime != h->mtimes[i]) {
            h->mtimes[i] = mtime;
            notify(h, now_ms);
        }
    }
#endif
}

void hot_reload_force(HotReload *h) {
    if (h) {
        h->forced = true;
    }
}

void hot_reload_free(HotReload *h) {
    if (!h) {
        return;
    }
#ifdef HARNESS_USE_INOTIFY
    if (h->fd >= 0) {
        close(h->fd);
    }
#endif
    for (int i = 0; i < WATCH_COUNT; i++) {
        free(h->dirs[i]);
    }
    free(h);
}
