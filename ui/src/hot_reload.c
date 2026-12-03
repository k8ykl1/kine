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

#define WATCH_CAP 16
#define DEBOUNCE_MS 40
#define POLL_INTERVAL_MS 200

struct HotReload {
    char *dirs[WATCH_CAP];
    int count;
    time_t mtimes[WATCH_CAP];
    double last_poll_ms;
    double last_change_ms;
    void (*on_change)(void *userdata);
    void *userdata;
    bool forced;
#ifdef HARNESS_USE_INOTIFY
    int fd;
    int wd[WATCH_CAP];
#endif
};

static char *dup_fmt(const char *base, const char *sub) {
    if (!base || !*base) {
        return NULL;
    }
    size_t n = strlen(base) + (sub ? strlen(sub) + 2 : 1);
    char *out = (char *)malloc(n);
    if (!out) {
        return NULL;
    }
    if (sub && *sub) {
        snprintf(out, n, "%s/%s", base, sub);
    } else {
        snprintf(out, n, "%s", base);
    }
    return out;
}

static void add_watch_dir(HotReload *h, const char *base, const char *sub) {
    if (!h || h->count >= WATCH_CAP || !base || !*base) {
        return;
    }
    char *p = dup_fmt(base, sub);
    if (p) {
        h->dirs[h->count++] = p;
    }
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

HotReload *hot_reload_new(const char *lua_dir,
                          const char *harness_dir,
                          void (*on_change)(void *userdata),
                          void *userdata) {
    HotReload *h = (HotReload *)calloc(1, sizeof(*h));
    if (!h) {
        return NULL;
    }
    static const char *const lua_subs[] = {
        NULL, "blocks", "themes", "shapes", "fonts", "icons", "motion", NULL,
    };
    static const char *const user_subs[] = {
        "themes", "shapes", "fonts", "icons", "motion", "ui", NULL,
    };
    add_watch_dir(h, lua_dir, NULL);
    for (int i = 1; lua_subs[i]; i++) {
        add_watch_dir(h, lua_dir, lua_subs[i]);
    }
    for (int i = 0; user_subs[i]; i++) {
        add_watch_dir(h, harness_dir, user_subs[i]);
    }

    h->on_change = on_change;
    h->userdata = userdata;
    h->last_change_ms = -1e9;

#ifdef HARNESS_USE_INOTIFY
    h->fd = -1;
    for (int i = 0; i < WATCH_CAP; i++) {
        h->wd[i] = -1;
    }
    h->fd = inotify_init1(IN_NONBLOCK | IN_CLOEXEC);
    if (h->fd >= 0) {
        uint32_t mask = IN_CLOSE_WRITE | IN_MODIFY | IN_CREATE | IN_DELETE |
                        IN_DELETE_SELF | IN_MOVED_TO | IN_MOVED_FROM;
        for (int i = 0; i < h->count; i++) {
            h->wd[i] = inotify_add_watch(h->fd, h->dirs[i], mask);
        }
    }
#else
    for (int i = 0; i < h->count; i++) {
        h->mtimes[i] = dir_mtime(h->dirs[i]);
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
    for (int i = 0; i < h->count; i++) {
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
    for (int i = 0; i < h->count; i++) {
        time_t mtime = dir_mtime(h->dirs[i]);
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
    for (int i = 0; i < h->count; i++) {
        free(h->dirs[i]);
    }
    free(h);
}
