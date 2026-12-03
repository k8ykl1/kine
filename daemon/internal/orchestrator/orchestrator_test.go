package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kine/internal/security"
	"kine/internal/store"
	"kine/internal/tools"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// writeBot creates <home>/bots/<name>/bot.toml + system.md and a workspace dir.
func writeBot(t *testing.T, home, name, model, trust, baseURL string) string {
	t.Helper()
	dir := filepath.Join(home, "bots", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(home, "ws", name)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := fmt.Sprintf(`name = %q
display_name = %q
workspace = %q
trust_mode = %q

[provider]
type = "openai_compat"
base_url = %q
model = %q
temperature = 0
max_tokens = 512
native_tools = true

[tools]
allowed_bash_prefixes = []
command_timeout_sec = 30
hard_delete_allowed = false
`, name, name, ws, trust, baseURL, model)
	if err := os.WriteFile(filepath.Join(dir, "bot.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.md"), []byte("You are "+name), 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

type mockLLM struct {
	mu      sync.Mutex
	calls   map[string]int
	handler func(model string, call int) string
	srv     *httptest.Server
}

func newMockLLM(t *testing.T, handler func(model string, call int) string) *mockLLM {
	t.Helper()
	m := &mockLLM{calls: make(map[string]int), handler: handler}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		m.mu.Lock()
		m.calls[req.Model]++
		n := m.calls[req.Model]
		m.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, m.handler(req.Model, n))
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockLLM) count(model string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[model]
}

func sseContent(s string) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"content": s}}},
	})
	return "data: " + string(b) + "\n"
}

func sseTool(id, name, args string) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index": 0, "id": id, "type": "function",
					"function": map[string]any{"name": name, "arguments": args},
				}},
			},
		}},
	})
	return "data: " + string(b) + "\n"
}

const sseDone = "data: [DONE]\n"

type recorder struct {
	mu        sync.Mutex
	events    []map[string]any
	approvals chan string
}

func newRecorder() *recorder {
	return &recorder{approvals: make(chan string, 16)}
}

func (r *recorder) broadcast(method string, params any) {
	r.mu.Lock()
	r.events = append(r.events, map[string]any{"method": method, "params": params})
	r.mu.Unlock()
	if method == "approval:requested" {
		if p, ok := params.(map[string]any); ok {
			if id, ok := p["approval_id"].(string); ok {
				select {
				case r.approvals <- id:
				default:
				}
			}
		}
	}
}

func newTestOrch(t *testing.T, home string, st *store.Store, gate *security.ApprovalGate, rec *recorder) *Orchestrator {
	t.Helper()
	o := New(Config{Home: home, Store: st, Gate: gate, Broadcast: rec.broadcast})
	if err := o.ReloadBots(context.Background()); err != nil {
		t.Fatalf("ReloadBots: %v", err)
	}
	t.Cleanup(func() { _ = o.Close() })
	return o
}

func addUserMessage(t *testing.T, st *store.Store, channelID, text string) *store.Message {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"text": text, "streaming": false})
	m := &store.Message{
		ChannelID:  channelID,
		SenderType: "user",
		SenderID:   "user",
		Blocks:     []store.MessageBlock{{Seq: 0, BlockType: "markdown", PayloadJSON: string(payload)}},
	}
	if err := st.CreateMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	return m
}

func joinBot(t *testing.T, st *store.Store, channelID, name string) {
	t.Helper()
	b, err := st.GetBotByName(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.JoinBot(context.Background(), channelID, b.ID, nil); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// a. Shared-channel silence vs @mention vs DM dispatch
// ---------------------------------------------------------------------------

func TestOrchestratorDispatchRules(t *testing.T) {
	home := t.TempDir()
	mock := newMockLLM(t, func(string, int) string { return sseContent("ok") + sseDone })
	writeBot(t, home, "alpha", "alpha-model", "workspace", mock.srv.URL)
	writeBot(t, home, "beta", "beta-model", "workspace", mock.srv.URL)

	st := openTestStore(t)
	ctx := context.Background()
	o := newTestOrch(t, home, st, security.NewApprovalGate(), newRecorder())

	ch := &store.Channel{Name: "general", Kind: "channel", MaxHops: 8}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	joinBot(t, st, ch.ID, "alpha")
	joinBot(t, st, ch.ID, "beta")

	// No mention in a shared channel: nobody runs.
	if err := o.HandleUserMessage(ctx, addUserMessage(t, st, ch.ID, "hello")); err != nil {
		t.Fatal(err)
	}
	if mock.count("alpha-model") != 0 || mock.count("beta-model") != 0 {
		t.Fatalf("silent channel dispatched: alpha=%d beta=%d", mock.count("alpha-model"), mock.count("beta-model"))
	}

	// @mention selects only that bot.
	if err := o.HandleUserMessage(ctx, addUserMessage(t, st, ch.ID, "@alpha hi")); err != nil {
		t.Fatal(err)
	}
	if mock.count("alpha-model") != 1 || mock.count("beta-model") != 0 {
		t.Fatalf("mention dispatch: alpha=%d beta=%d", mock.count("alpha-model"), mock.count("beta-model"))
	}

	// DM implicitly targets the bot with no mention.
	dm := &store.Channel{Name: "dm-alpha", Kind: "dm", MaxHops: 8}
	if err := st.CreateChannel(ctx, dm); err != nil {
		t.Fatal(err)
	}
	joinBot(t, st, dm.ID, "alpha")
	if err := o.HandleUserMessage(ctx, addUserMessage(t, st, dm.ID, "hi")); err != nil {
		t.Fatal(err)
	}
	if mock.count("alpha-model") != 2 {
		t.Fatalf("dm dispatch: alpha=%d, want 2", mock.count("alpha-model"))
	}
}

// ---------------------------------------------------------------------------
// b. Multi-turn tool call: create_file auto-runs, bash blocks then resumes
// ---------------------------------------------------------------------------

func TestOrchestratorToolLoopApproval(t *testing.T) {
	home := t.TempDir()
	mock := newMockLLM(t, func(_ string, call int) string {
		switch call {
		case 1:
			return sseTool("call_1", "create_file", `{"path":"hello.txt","content":"hi"}`) + sseDone
		case 2:
			return sseTool("call_2", "bash", `{"command":"echo hi"}`) + sseDone
		default:
			return sseContent("done") + sseDone
		}
	})
	ws := writeBot(t, home, "coder", "coder-model", "workspace", mock.srv.URL)

	st := openTestStore(t)
	ctx := context.Background()
	gate := security.NewApprovalGate()
	rec := newRecorder()
	o := newTestOrch(t, home, st, gate, rec)

	ch := &store.Channel{Name: "ops", Kind: "channel", MaxHops: 8}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	joinBot(t, st, ch.ID, "coder")

	msg := addUserMessage(t, st, ch.ID, "@coder do it")
	done := make(chan error, 1)
	go func() { done <- o.HandleUserMessage(ctx, msg) }()

	var approvalID string
	select {
	case approvalID = <-rec.approvals:
	case <-time.After(5 * time.Second):
		t.Fatal("bash did not request approval")
	}

	// create_file runs before bash, so the file must already exist.
	if _, err := os.Stat(filepath.Join(ws, "hello.txt")); err != nil {
		t.Fatalf("create_file did not auto-run: %v", err)
	}

	gate.Resolve(approvalID, tools.ApprovalResponse{Decision: tools.DecisionApproveOnce})

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not resume after approval")
	}

	ap, err := st.GetApproval(ctx, approvalID)
	if err != nil {
		t.Fatal(err)
	}
	if ap.Decision != string(tools.DecisionApproveOnce) {
		t.Fatalf("approval decision = %q, want approve_once", ap.Decision)
	}

	msgs, err := st.ListMessages(ctx, ch.ID, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range msgs {
		if m.SenderType == "bot" && strings.Contains(messageText(&m), "done") {
			found = true
		}
	}
	if !found {
		t.Fatal("final assistant text missing")
	}
}

// ---------------------------------------------------------------------------
// c. Bot-to-bot @mention handoff hitting max_hops, then ContinueChain
// ---------------------------------------------------------------------------

func TestOrchestratorMentionHandoffMaxHops(t *testing.T) {
	home := t.TempDir()
	mock := newMockLLM(t, func(model string, _ int) string {
		if model == "alpha-model" {
			return sseContent("@beta please help") + sseDone
		}
		return sseContent("done") + sseDone
	})
	writeBot(t, home, "alpha", "alpha-model", "workspace", mock.srv.URL)
	writeBot(t, home, "beta", "beta-model", "workspace", mock.srv.URL)

	st := openTestStore(t)
	ctx := context.Background()
	o := newTestOrch(t, home, st, security.NewApprovalGate(), newRecorder())

	ch := &store.Channel{Name: "chain", Kind: "channel", MaxHops: 2}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	joinBot(t, st, ch.ID, "alpha")
	joinBot(t, st, ch.ID, "beta")

	if err := o.HandleUserMessage(ctx, addUserMessage(t, st, ch.ID, "@alpha start")); err != nil {
		t.Fatal(err)
	}

	msgs, err := st.ListMessages(ctx, ch.ID, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	var alphaMsg *store.Message
	for i := range msgs {
		if msgs[i].SenderType == "bot" && msgs[i].SenderID == "alpha" {
			alphaMsg = &msgs[i]
		}
	}
	if alphaMsg == nil {
		t.Fatal("alpha reply missing")
	}
	if !alphaMsg.ChainPaused {
		t.Fatal("chain was not paused at max_hops")
	}

	if err := o.ContinueChain(ctx, ch.ID, alphaMsg.ID); err != nil {
		t.Fatalf("ContinueChain: %v", err)
	}

	msgs, err = st.ListMessages(ctx, ch.ID, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	betaRan := false
	for _, m := range msgs {
		if m.SenderType == "bot" && m.SenderID == "beta" {
			betaRan = true
		}
	}
	if !betaRan {
		t.Fatal("beta did not run after ContinueChain")
	}

	resumed, err := st.GetMessage(ctx, alphaMsg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.ChainPaused {
		t.Fatal("chain_paused was not cleared by ContinueChain")
	}
}
