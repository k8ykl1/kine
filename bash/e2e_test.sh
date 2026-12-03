#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_DIR="$(mktemp -d)"
DAEMON_PID=""
MOCK_PID=""

cleanup() {
  if [[ -n "$DAEMON_PID" ]]; then
    kill "$DAEMON_PID" 2>/dev/null || true
    wait "$DAEMON_PID" 2>/dev/null || true
  fi
  if [[ -n "$MOCK_PID" ]]; then
    kill "$MOCK_PID" 2>/dev/null || true
    wait "$MOCK_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

HOME_DIR="$TMP_DIR/home"
WS_DIR="$TMP_DIR/workspace"
HARNESS_DIR="$HOME_DIR/.harness"
mkdir -p "$HARNESS_DIR/bots/coder" "$WS_DIR"

# 1. Start mock OpenAI-compatible SSE server (create_file -> bash -> final reply)
PORT_FILE="$TMP_DIR/mock.port"
python3 - "$PORT_FILE" <<'PY' &
import http.server, json, sys

port_file = sys.argv[1]
call_count = 0

def sse_chunk(obj):
    return ("data: " + json.dumps(obj) + "\n\n").encode()

class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass
    def do_POST(self):
        global call_count
        length = int(self.headers.get("Content-Length", "0"))
        _ = self.rfile.read(length)
        call_count += 1
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        if call_count == 1:
            tc = [{"index": 0, "id": "c1", "type": "function",
                   "function": {"name": "create_file",
                                "arguments": json.dumps({"path": "e2e.txt", "content": "hello v1\n"})}}]
            self.wfile.write(sse_chunk({"choices": [{"delta": {"tool_calls": tc}}]}))
        elif call_count == 2:
            tc = [{"index": 0, "id": "c2", "type": "function",
                   "function": {"name": "bash",
                                "arguments": json.dumps({"command": "echo e2e-ok"})}}]
            self.wfile.write(sse_chunk({"choices": [{"delta": {"tool_calls": tc}}]}))
        else:
            self.wfile.write(sse_chunk({"choices": [{"delta": {"content": "All V1 E2E checks complete."}}]}))
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
with open(port_file, "w") as f:
    f.write(str(srv.server_address[1]))
srv.serve_forever()
PY
MOCK_PID=$!

for _ in $(seq 1 50); do
  [[ -s "$PORT_FILE" ]] && break
  sleep 0.05
done
MOCK_PORT="$(cat "$PORT_FILE")"

cat > "$HARNESS_DIR/bots/coder/bot.toml" <<EOF
name = "coder"
display_name = "Coder"
workspace = "$WS_DIR"
trust_mode = "workspace"

[provider]
type = "openai_compat"
base_url = "http://127.0.0.1:$MOCK_PORT/v1"
model = "mock-coder"
temperature = 0.0
max_tokens = 1024
native_tools = true

[tools]
allowed_bash_prefixes = ["git status"]
command_timeout_sec = 10
hard_delete_allowed = false
EOF
echo "You are a concise coding bot." > "$HARNESS_DIR/bots/coder/system.md"

# 2. Boot harnessd
"$ROOT_DIR/bin/harnessd" --home "$HARNESS_DIR" >"$TMP_DIR/harnessd.log" 2>&1 &
DAEMON_PID=$!

SOCK_PATH="$HARNESS_DIR/harnessd.sock"
for _ in $(seq 1 50); do
  [[ -S "$SOCK_PATH" ]] && break
  sleep 0.05
done
[[ -S "$SOCK_PATH" ]] || { echo "FAIL: harnessd socket did not appear"; cat "$TMP_DIR/harnessd.log"; exit 1; }

# 3. Exercise full live JSON-RPC flow over UDS (ping, channels, bots, tool approval)
python3 - "$SOCK_PATH" "$WS_DIR" <<'PY'
import json, os, socket, sys, time

sock_path, ws_dir = sys.argv[1], sys.argv[2]
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.settimeout(8.0)
s.connect(sock_path)
f = s.makefile("rw", encoding="utf-8", newline="\n")

req_id = 0
events = []

def rpc(method, params=None):
    global req_id
    req_id += 1
    f.write(json.dumps({"jsonrpc": "2.0", "id": req_id, "method": method, "params": params or {}}) + "\n")
    f.flush()
    while True:
        line = f.readline()
        if not line:
            raise RuntimeError(f"EOF waiting for {method}")
        msg = json.loads(line)
        if msg.get("id") == req_id:
            if msg.get("error"):
                raise RuntimeError(f"{method} error: {msg['error']}")
            return msg["result"]
        events.append(msg)

def wait_event(method, predicate=None):
    for i, ev in enumerate(events):
        if ev.get("method") == method and (predicate is None or predicate(ev["params"])):
            return events.pop(i)["params"]
    while True:
        line = f.readline()
        if not line:
            raise RuntimeError(f"EOF waiting for event {method}")
        msg = json.loads(line)
        if msg.get("method") == method and (predicate is None or predicate(msg.get("params", {}))):
            return msg["params"]
        events.append(msg)

assert rpc("daemon.ping")["pong"] is True
chans = rpc("channel.list")["channels"]
assert len(chans) == 1 and chans[0]["name"] == "general", chans
cid = chans[0]["id"]
bots = rpc("bot.list")["bots"]
assert len(bots) == 1 and bots[0]["name"] == "coder", bots

rpc("channel.send_message", {"channel_id": cid, "text": "@coder run e2e"})
ap = wait_event("approval:requested")
assert ap["tool"] == "bash", ap
assert os.path.isfile(os.path.join(ws_dir, "e2e.txt")), "create_file did not auto-run"

rpc("tool.approve", {"approval_id": ap["approval_id"], "decision": "approve_once", "note": "ok"})
out = wait_event("tool:output", lambda p: p.get("done") is True)
assert out["exit_code"] == 0, out

done_msg = wait_event("channel:message", lambda p: "All V1 E2E checks complete." in json.dumps(p))
assert done_msg["channel_id"] == cid
print("E2E DAEMON+LLM+TOOLS OK")
PY

# 4. Boot relocatable installed harness-ui briefly under SDL dummy driver
DESTDIR="$TMP_DIR/pkg" make -C "$ROOT_DIR" install >/dev/null
INSTALLED_BIN="$TMP_DIR/pkg/usr/local/bin/harness-ui"
test -x "$INSTALLED_BIN"
test -f "$TMP_DIR/pkg/usr/local/share/harness/lua/init.lua"

(
  cd "$TMP_DIR"
  set +e
  SDL_VIDEODRIVER=dummy HOME="$HOME_DIR" timeout 1.5s "$INSTALLED_BIN" >"$TMP_DIR/ui.log" 2>&1
  rc=$?
  # timeout exits 124 after running cleanly for 1.5s; anything else besides 0/124 is an error.
  if [[ "$rc" -ne 0 && "$rc" -ne 124 ]]; then
    echo "FAIL: harness-ui exited $rc"
    cat "$TMP_DIR/ui.log"
    exit 1
  fi
)
if grep -qiE "lua load|lua init|clay:|error" "$TMP_DIR/ui.log"; then
  echo "FAIL: harness-ui logged error:"
  cat "$TMP_DIR/ui.log"
  exit 1
fi
echo "E2E RELOCATABLE UI OK"
