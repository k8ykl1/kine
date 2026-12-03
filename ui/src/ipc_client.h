#ifndef HARNESS_IPC_CLIENT_H
#define HARNESS_IPC_CLIENT_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef struct IpcClient IpcClient;

/* Creates a client for the given UDS path (or named pipe on Windows). */
IpcClient *ipc_client_new(const char *path);
void ipc_client_free(IpcClient *c);

/* Queues an NDJSON line (without requiring the caller to keep the buffer). */
bool ipc_client_send(IpcClient *c, const char *line, size_t len);
bool ipc_client_is_connected(const IpcClient *c);

/* Non-blocking connect/read/write pump. now_ms is a monotonic millisecond clock. */
void ipc_client_poll(IpcClient *c, double now_ms);

/* Returns a heap-allocated copy of the next complete line; caller frees it. */
char *ipc_client_take_line(IpcClient *c, size_t *out_len);

#endif /* HARNESS_IPC_CLIENT_H */
