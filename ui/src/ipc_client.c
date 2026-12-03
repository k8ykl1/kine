/*
 * Non-blocking IPC client for the C99 UI host.
 *
 * POSIX: Unix domain socket with O_NONBLOCK + poll(2), reconnect backoff.
 * Windows: named pipe opened in PIPE_NOWAIT mode.
 *
 * No I/O is ever allowed to block the 60fps frame loop. Complete lines are
 * copied into a fixed ring buffer and dispatched on the main thread.
 */
#include "ipc_client.h"
#include "lua_api.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
#else
#include <fcntl.h>
#include <poll.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>
#endif

#define IPC_RING_SLOTS 64
#define IPC_MAX_QUEUED (4u * 1024u * 1024u)
#define IPC_READ_CHUNK 8192

typedef enum {
    IPC_STATE_DISCONNECTED = 0,
    IPC_STATE_CONNECTING,
    IPC_STATE_CONNECTED
} IpcState;

struct IpcClient {
    char *path;
    IpcState state;
    int retry_delay_ms;
    double retry_at_ms;
    double last_now_ms;

#ifdef _WIN32
    HANDLE handle;
#else
    int fd;
#endif

    char read_buf[HARNESS_IPC_MAX_LINE + 1];
    size_t read_len;
    uint64_t lines_dropped;

    char *write_buf;
    size_t write_len;
    size_t write_cap;

    char *lines[IPC_RING_SLOTS];
    size_t line_lens[IPC_RING_SLOTS];
    int line_head;
    int line_count;
};

static void backoff(IpcClient *c, double now_ms) {
    c->retry_delay_ms = c->retry_delay_ms < 250 ? 250 : c->retry_delay_ms * 2;
    if (c->retry_delay_ms > 5000) {
        c->retry_delay_ms = 5000;
    }
    c->retry_at_ms = now_ms + (double)c->retry_delay_ms;
}

static void push_line(IpcClient *c, const char *data, size_t len) {
    if (c->line_count == IPC_RING_SLOTS) {
        free(c->lines[c->line_head]);
        c->lines[c->line_head] = NULL;
        c->line_head = (c->line_head + 1) % IPC_RING_SLOTS;
        c->line_count--;
        c->lines_dropped++;
    }
    int slot = (c->line_head + c->line_count) % IPC_RING_SLOTS;
    char *copy = (char *)malloc(len + 1);
    if (!copy) {
        c->lines_dropped++;
        return;
    }
    memcpy(copy, data, len);
    copy[len] = '\0';
    c->lines[slot] = copy;
    c->line_lens[slot] = len;
    c->line_count++;
}

static void extract_lines(IpcClient *c) {
    for (;;) {
        char *nl = (char *)memchr(c->read_buf, '\n', c->read_len);
        if (!nl) {
            break;
        }
        size_t len = (size_t)(nl - c->read_buf);
        push_line(c, c->read_buf, len);
        size_t rest = c->read_len - len - 1;
        memmove(c->read_buf, nl + 1, rest);
        c->read_len = rest;
    }
    if (c->read_len >= HARNESS_IPC_MAX_LINE) {
        /* Oversized/malformed line: drop it so the buffer cannot grow. */
        c->read_len = 0;
        c->lines_dropped++;
    }
}

IpcClient *ipc_client_new(const char *path) {
    if (!path) {
        return NULL;
    }
    IpcClient *c = (IpcClient *)calloc(1, sizeof(*c));
    if (!c) {
        return NULL;
    }
    size_t n = strlen(path) + 1;
    c->path = (char *)malloc(n);
    if (!c->path) {
        free(c);
        return NULL;
    }
    memcpy(c->path, path, n);
    c->retry_delay_ms = 250;
    c->last_now_ms = 0.0;
#ifdef _WIN32
    c->handle = INVALID_HANDLE_VALUE;
#else
    c->fd = -1;
#endif
    return c;
}

void ipc_client_free(IpcClient *c) {
    if (!c) {
        return;
    }
#ifdef _WIN32
    if (c->handle != INVALID_HANDLE_VALUE) {
        CloseHandle(c->handle);
    }
#else
    if (c->fd >= 0) {
        close(c->fd);
    }
#endif
    for (int i = 0; i < IPC_RING_SLOTS; i++) {
        free(c->lines[i]);
    }
    free(c->write_buf);
    free(c->path);
    free(c);
}

bool ipc_client_is_connected(const IpcClient *c) {
    return c && c->state == IPC_STATE_CONNECTED;
}

static void disconnect(IpcClient *c, double now_ms) {
#ifdef _WIN32
    if (c->handle != INVALID_HANDLE_VALUE) {
        CloseHandle(c->handle);
        c->handle = INVALID_HANDLE_VALUE;
    }
#else
    if (c->fd >= 0) {
        close(c->fd);
        c->fd = -1;
    }
#endif
    c->state = IPC_STATE_DISCONNECTED;
    backoff(c, now_ms);
}

static bool append_write(IpcClient *c, const char *line, size_t len) {
    if (len > IPC_MAX_QUEUED - c->write_len) {
        return false;
    }
    size_t need = c->write_len + len;
    if (need > c->write_cap) {
        size_t cap = c->write_cap ? c->write_cap : 4096;
        while (cap < need) {
            cap *= 2;
        }
        char *next = (char *)realloc(c->write_buf, cap);
        if (!next) {
            return false;
        }
        c->write_buf = next;
        c->write_cap = cap;
    }
    memcpy(c->write_buf + c->write_len, line, len);
    c->write_len = need;
    return true;
}

bool ipc_client_send(IpcClient *c, const char *line, size_t len) {
    if (!c || !line || len == 0 || len > IPC_MAX_QUEUED) {
        return false;
    }
    if (!append_write(c, line, len)) {
        return false;
    }
    return true;
}

static void flush_write(IpcClient *c) {
    if (c->write_len == 0) {
        return;
    }
#ifdef _WIN32
    DWORD written = 0;
    if (!WriteFile(c->handle, c->write_buf, (DWORD)c->write_len, &written, NULL)) {
        disconnect(c, c->last_now_ms);
        return;
    }
    c->write_len -= written;
    memmove(c->write_buf, c->write_buf + written, c->write_len);
#else
    ssize_t n = write(c->fd, c->write_buf, c->write_len);
    if (n > 0) {
        c->write_len -= (size_t)n;
        memmove(c->write_buf, c->write_buf + n, c->write_len);
    } else if (n < 0 && errno != EAGAIN && errno != EWOULDBLOCK && errno != EINTR) {
        disconnect(c, c->last_now_ms);
    }
#endif
}

#ifndef _WIN32
static void try_connect(IpcClient *c, double now_ms) {
    c->retry_at_ms = now_ms + (double)c->retry_delay_ms;
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) {
        backoff(c, now_ms);
        return;
    }
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags >= 0) {
        (void)fcntl(fd, F_SETFL, flags | O_NONBLOCK);
    }
#ifdef FD_CLOEXEC
    (void)fcntl(fd, F_SETFD, FD_CLOEXEC);
#endif

    struct sockaddr_un addr;
    memset(&addr, 0, sizeof(addr));
    addr.sun_family = AF_UNIX;
    size_t path_len = strlen(c->path);
    if (path_len >= sizeof(addr.sun_path)) {
        close(fd);
        backoff(c, now_ms);
        return;
    }
    memcpy(addr.sun_path, c->path, path_len + 1);

    if (connect(fd, (struct sockaddr *)&addr, (socklen_t)sizeof(addr)) == 0) {
        c->fd = fd;
        c->state = IPC_STATE_CONNECTED;
        c->retry_delay_ms = 250;
        return;
    }
    if (errno == EINPROGRESS || errno == EALREADY) {
        c->fd = fd;
        c->state = IPC_STATE_CONNECTING;
        return;
    }
    close(fd);
    backoff(c, now_ms);
}

static void poll_client(IpcClient *c, double now_ms) {
    if (c->state == IPC_STATE_DISCONNECTED) {
        if (now_ms >= c->retry_at_ms) {
            try_connect(c, now_ms);
        }
        return;
    }

    struct pollfd pfd;
    memset(&pfd, 0, sizeof(pfd));
    pfd.fd = c->fd;
    if (c->state == IPC_STATE_CONNECTING) {
        pfd.events = POLLOUT;
    } else {
        pfd.events = POLLIN;
        if (c->write_len > 0) {
            pfd.events |= POLLOUT;
        }
    }
    if (poll(&pfd, 1, 0) <= 0) {
        return;
    }

    if (c->state == IPC_STATE_CONNECTING) {
        if (pfd.revents & (POLLOUT | POLLERR | POLLHUP)) {
            int sock_err = 0;
            socklen_t len = (socklen_t)sizeof(sock_err);
            if (getsockopt(c->fd, SOL_SOCKET, SO_ERROR, &sock_err, &len) == 0 && sock_err == 0) {
                c->state = IPC_STATE_CONNECTED;
                c->retry_delay_ms = 250;
            } else {
                disconnect(c, now_ms);
                return;
            }
        }
    }

    if (c->state == IPC_STATE_CONNECTED) {
        if (pfd.revents & POLLOUT) {
            flush_write(c);
        }
        if (pfd.revents & (POLLIN | POLLERR | POLLHUP)) {
            for (;;) {
                char chunk[IPC_READ_CHUNK];
                ssize_t n = read(c->fd, chunk, sizeof(chunk));
                if (n > 0) {
                    if (c->read_len + (size_t)n > HARNESS_IPC_MAX_LINE) {
                        c->read_len = 0;
                        c->lines_dropped++;
                    }
                    if (c->read_len + (size_t)n <= sizeof(c->read_buf)) {
                        memcpy(c->read_buf + c->read_len, chunk, (size_t)n);
                        c->read_len += (size_t)n;
                        extract_lines(c);
                    }
                } else if (n == 0) {
                    disconnect(c, now_ms);
                    break;
                } else if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) {
                    break;
                } else {
                    disconnect(c, now_ms);
                    break;
                }
            }
        }
    }
}
#else /* _WIN32 */
static void try_connect(IpcClient *c, double now_ms) {
    c->retry_at_ms = now_ms + (double)c->retry_delay_ms;
    HANDLE h = CreateFileA(c->path, GENERIC_READ | GENERIC_WRITE, 0, NULL,
                           OPEN_EXISTING, 0, NULL);
    if (h == INVALID_HANDLE_VALUE) {
        backoff(c, now_ms);
        return;
    }
    DWORD mode = PIPE_READMODE_BYTE | PIPE_NOWAIT;
    if (!SetNamedPipeHandleState(h, &mode, NULL, NULL)) {
        CloseHandle(h);
        backoff(c, now_ms);
        return;
    }
    c->handle = h;
    c->state = IPC_STATE_CONNECTED;
    c->retry_delay_ms = 250;
}

static void poll_client(IpcClient *c, double now_ms) {
    if (c->state == IPC_STATE_DISCONNECTED) {
        if (now_ms >= c->retry_at_ms) {
            try_connect(c, now_ms);
        }
        return;
    }
    if (c->write_len > 0) {
        flush_write(c);
    }
    for (;;) {
        DWORD available = 0;
        if (!PeekNamedPipe(c->handle, NULL, 0, NULL, &available, NULL) || available == 0) {
            break;
        }
        DWORD want = available;
        if (want > sizeof(c->read_buf) - c->read_len) {
            want = (DWORD)(sizeof(c->read_buf) - c->read_len);
        }
        if (want == 0) {
            c->read_len = 0;
            c->lines_dropped++;
            break;
        }
        DWORD read_bytes = 0;
        if (!ReadFile(c->handle, c->read_buf + c->read_len, want, &read_bytes, NULL)) {
            disconnect(c, now_ms);
            break;
        }
        c->read_len += read_bytes;
        extract_lines(c);
    }
}
#endif /* _WIN32 */

void ipc_client_poll(IpcClient *c, double now_ms) {
    if (c) {
        c->last_now_ms = now_ms;
        poll_client(c, now_ms);
    }
}

char *ipc_client_take_line(IpcClient *c, size_t *out_len) {
    if (!c || c->line_count == 0) {
        return NULL;
    }
    char *line = c->lines[c->line_head];
    size_t len = c->line_lens[c->line_head];
    c->lines[c->line_head] = NULL;
    c->line_head = (c->line_head + 1) % IPC_RING_SLOTS;
    c->line_count--;
    if (out_len) {
        *out_len = len;
    }
    if (!line) {
        return NULL;
    }
    line[len] = '\0';
    return line;
}
