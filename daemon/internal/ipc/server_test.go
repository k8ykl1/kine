package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"kine/internal/security"
	"kine/internal/store"
	"kine/internal/tools"
)

type testDaemon struct {
	srv  *Server
	st   *store.Store
	path string
}

func startDaemon(t *testing.T) *testDaemon {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "harness.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	srv := NewServer(home, st, security.NewApprovalGate())
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ctx) }()

	path := filepath.Join(home, "harnessd.sock")
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(path); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("socket was not created: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		_ = st.Close()
		select {
		case err := <-errCh:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("Serve did not exit on shutdown")
		}
	})
	return &testDaemon{srv: srv, st: st, path: path}
}

func (d *testDaemon) connect(t *testing.T) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("unix", d.path, time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	return conn, bufio.NewReader(conn)
}

func writeRPC(t *testing.T, conn net.Conn, id any, method string, params any) {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func readFrame(t *testing.T, r *bufio.Reader) map[string]any {
	t.Helper()
	line, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var frame map[string]any
	if err := json.Unmarshal(line, &frame); err != nil {
		t.Fatalf("decode frame %q: %v", line, err)
	}
	return frame
}

func readResponse(t *testing.T, r *bufio.Reader, id float64) map[string]any {
	t.Helper()
	for i := 0; i < 8; i++ {
		frame := readFrame(t, r)
		if got, ok := frame["id"].(float64); ok && got == id {
			return frame
		}
	}
	t.Fatalf("no response with id %v", id)
	return nil
}

func TestSocketPermissions(t *testing.T) {
	d := startDaemon(t)
	info, err := os.Stat(d.path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %o, want 600", info.Mode().Perm())
	}
}

func TestRPCPingStatusAndMethods(t *testing.T) {
	d := startDaemon(t)
	conn, r := d.connect(t)

	writeRPC(t, conn, 1, "daemon.ping", map[string]any{})
	resp := readResponse(t, r, 1)
	result, _ := resp["result"].(map[string]any)
	if result["pong"] != true || result["version"] != "1.0.0" {
		t.Fatalf("ping result = %+v", result)
	}

	writeRPC(t, conn, 2, "channel.create", map[string]any{
		"name": "general", "kind": "channel", "bot_ids": []string{},
	})
	resp = readResponse(t, r, 2)
	if resp["error"] != nil {
		t.Fatalf("channel.create error = %+v", resp["error"])
	}
	ch, _ := resp["result"].(map[string]any)["channel"].(map[string]any)
	channelID, _ := ch["id"].(string)
	if channelID == "" {
		t.Fatalf("channel = %+v", ch)
	}

	writeRPC(t, conn, 3, "daemon.status", map[string]any{})
	resp = readResponse(t, r, 3)
	status, _ := resp["result"].(map[string]any)
	if status["bots"] != float64(0) || status["db_path"] == nil {
		t.Fatalf("status = %+v", status)
	}

	writeRPC(t, conn, 4, "bot.reload", map[string]any{})
	resp = readResponse(t, r, 4)
	if resp["error"] != nil {
		t.Fatalf("bot.reload error = %+v", resp["error"])
	}

	writeRPC(t, conn, 5, "channel.list", map[string]any{})
	resp = readResponse(t, r, 5)
	channels, _ := resp["result"].(map[string]any)["channels"].([]any)
	if len(channels) != 1 {
		t.Fatalf("channels = %+v", channels)
	}

	bot := &store.Bot{Name: "coder", Provider: "openai_compat", Model: "m", TrustMode: "workspace"}
	if err := d.st.CreateBot(context.Background(), bot); err != nil {
		t.Fatal(err)
	}
	writeRPC(t, conn, 6, "trigger.create", map[string]any{
		"bot_id": bot.ID, "channel_id": channelID, "kind": "cron", "spec": map[string]any{"schedule": "* * * * *"},
	})
	resp = readResponse(t, r, 6)
	if resp["error"] != nil {
		t.Fatalf("trigger.create error = %+v", resp["error"])
	}
	trigger, _ := resp["result"].(map[string]any)["trigger"].(map[string]any)
	triggerID, _ := trigger["id"].(string)

	writeRPC(t, conn, 7, "trigger.list", map[string]any{"channel_id": channelID})
	resp = readResponse(t, r, 7)
	triggers, _ := resp["result"].(map[string]any)["triggers"].([]any)
	if len(triggers) != 1 {
		t.Fatalf("triggers = %+v", triggers)
	}
	writeRPC(t, conn, 8, "trigger.delete", map[string]any{"trigger_id": triggerID})
	resp = readResponse(t, r, 8)
	if resp["error"] != nil {
		t.Fatalf("trigger.delete error = %+v", resp["error"])
	}
}

func TestSendMessageBroadcastsToAllClients(t *testing.T) {
	d := startDaemon(t)
	conn1, r1 := d.connect(t)
	conn2, r2 := d.connect(t)

	writeRPC(t, conn1, 1, "channel.create", map[string]any{"name": "general", "kind": "channel"})
	resp := readResponse(t, r1, 1)
	ch, _ := resp["result"].(map[string]any)["channel"].(map[string]any)
	channelID, _ := ch["id"].(string)

	writeRPC(t, conn1, 2, "channel.send_message", map[string]any{
		"channel_id": channelID, "text": "@coder fix bug",
	})

	// Both clients receive channel:message before the request response.
	for _, pair := range []struct {
		name string
		r    *bufio.Reader
	}{{"sender", r1}, {"observer", r2}} {
		frame := readFrame(t, pair.r)
		if frame["method"] != "channel:message" {
			t.Fatalf("%s got %+v, want channel:message", pair.name, frame)
		}
		params, _ := frame["params"].(map[string]any)
		if params["channel_id"] != channelID {
			t.Fatalf("%s notification channel = %v", pair.name, params["channel_id"])
		}
		msg, _ := params["message"].(map[string]any)
		if msg["sender_type"] != "user" || msg["hop_count"] != float64(0) {
			t.Fatalf("%s message = %+v", pair.name, msg)
		}
		blocks, _ := msg["blocks"].([]any)
		if len(blocks) != 1 {
			t.Fatalf("%s blocks = %+v", pair.name, blocks)
		}
		block, _ := blocks[0].(map[string]any)
		if block["block_type"] != "markdown" {
			t.Fatalf("%s block = %+v", pair.name, block)
		}
		payload, _ := block["payload_json"].(string)
		if !json.Valid([]byte(payload)) {
			t.Fatalf("%s payload = %q", pair.name, payload)
		}
	}

	resp = readResponse(t, r1, 2)
	if resp["error"] != nil {
		t.Fatalf("send_message error = %+v", resp["error"])
	}

	writeRPC(t, conn2, 3, "channel.history", map[string]any{"channel_id": channelID, "limit": 10})
	resp = readResponse(t, r2, 3)
	msgs, _ := resp["result"].(map[string]any)["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("history = %+v", msgs)
	}
}

func TestJSONRPCErrorsAndNotifications(t *testing.T) {
	d := startDaemon(t)
	conn, r := d.connect(t)

	if _, err := conn.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	frame := readFrame(t, r)
	errObj, _ := frame["error"].(map[string]any)
	if errObj["code"] != float64(-32700) {
		t.Fatalf("parse error frame = %+v", frame)
	}

	writeRPC(t, conn, 2, "does.not.exist", map[string]any{})
	frame = readFrame(t, r)
	errObj, _ = frame["error"].(map[string]any)
	if errObj["code"] != float64(-32601) {
		t.Fatalf("method error frame = %+v", frame)
	}

	// A notification (no id) must not receive a reply.
	if _, err := conn.Write([]byte(`{"jsonrpc":"2.0","method":"daemon.ping"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	writeRPC(t, conn, 3, "tool.approve", map[string]any{
		"approval_id": "x", "decision": "bogus",
	})
	frame = readResponse(t, r, 3)
	errObj, _ = frame["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("invalid decision should fail: %+v", frame)
	}
}

func TestApproveResumesGateAndRegistersSession(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	ch := &store.Channel{Name: "general", Kind: "channel"}
	if err := d.st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	bot := &store.Bot{Name: "coder", Provider: "openai_compat", Model: "m", TrustMode: "workspace"}
	if err := d.st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	msg := &store.Message{ChannelID: ch.ID, SenderType: "user", SenderID: "user"}
	if err := d.st.CreateMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	approval := &store.ToolApproval{
		ID: "approval-1", ChannelID: ch.ID, MessageID: msg.ID, BotID: bot.ID,
		ToolName: "bash", ArgsJSON: `{"command":"git status"}`, Reason: "test",
	}
	if err := d.st.CreateApproval(ctx, approval); err != nil {
		t.Fatal(err)
	}

	gate := d.srv.Gate()
	paused := gate.Request(approval.ID)
	resolved := make(chan tools.ApprovalResponse, 1)
	go func() { resolved <- <-paused }()

	conn, r := d.connect(t)
	writeRPC(t, conn, 1, "tool.approve", map[string]any{
		"approval_id": "approval-1", "decision": "approve_session", "note": "ok",
	})
	resp := readResponse(t, r, 1)
	if resp["error"] != nil {
		t.Fatalf("tool.approve error = %+v", resp["error"])
	}
	select {
	case got := <-resolved:
		if got.Decision != "approve_session" || got.Note != "ok" {
			t.Fatalf("gate response = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("gate did not resume")
	}
	if !gate.Sessions().IsApproved(ch.ID, bot.ID, "bash") {
		t.Fatal("approve_session did not register a session grant")
	}
}

func TestBroadcastFailsGracefullyAfterClose(t *testing.T) {
	srv := NewServer(t.TempDir(), nil, nil)
	if n := srv.Broadcast("channel:message", map[string]any{}); n != 0 {
		t.Fatalf("Broadcast with no clients = %d", n)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("double Close: %v", err)
	}
}

func TestCancelRegistry(t *testing.T) {
	r := NewCancelRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	r.Register("call-1", cancel)
	if r.Len() != 1 {
		t.Fatalf("Len = %d", r.Len())
	}
	if !r.Cancel("call-1") {
		t.Fatal("Cancel returned false")
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("context was not cancelled")
	}
	if r.Cancel("call-1") {
		t.Fatal("double cancel returned true")
	}
	if r.Len() != 0 {
		t.Fatalf("Len after cancel = %d", r.Len())
	}
}

func TestConcurrentClients(t *testing.T) {
	d := startDaemon(t)
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			conn, err := net.DialTimeout("unix", d.path, time.Second)
			if err != nil {
				errCh <- err
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			line := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"daemon.ping","params":{}}`+"\n", i)
			if _, err := conn.Write([]byte(line)); err != nil {
				errCh <- err
				return
			}
			br := bufio.NewReader(conn)
			frame, err := br.ReadBytes('\n')
			if err != nil {
				errCh <- err
				return
			}
			var resp map[string]any
			if err := json.Unmarshal(frame, &resp); err != nil {
				errCh <- err
				return
			}
			if resp["error"] != nil {
				errCh <- errors.New(fmt.Sprint(resp["error"]))
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

type fakeDispatcher struct {
	mu              sync.Mutex
	called          bool
	continueChannel string
	continueMessage string
	calledCh        chan struct{}
}

func (f *fakeDispatcher) HandleUserMessage(context.Context, *store.Message) error { return nil }
func (f *fakeDispatcher) ReloadBots(context.Context) error                        { return nil }
func (f *fakeDispatcher) ContinueChain(_ context.Context, channelID, messageID string) error {
	f.mu.Lock()
	f.called = true
	f.continueChannel = channelID
	f.continueMessage = messageID
	f.mu.Unlock()
	select {
	case f.calledCh <- struct{}{}:
	default:
	}
	return nil
}

func TestChannelSetTrustOverrideValidation(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	ch := &store.Channel{Name: "general", Kind: "channel"}
	if err := d.st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	bot := &store.Bot{Name: "coder", Provider: "openai_compat", Model: "m", TrustMode: "ask"}
	if err := d.st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	if err := d.st.JoinBot(ctx, ch.ID, bot.ID, nil); err != nil {
		t.Fatal(err)
	}

	conn, r := d.connect(t)

	writeRPC(t, conn, 1, "channel.set_trust_override", map[string]any{
		"channel_id": ch.ID, "bot_id": bot.ID, "trust_mode": "bogus",
	})
	if resp := readResponse(t, r, 1); resp["error"] == nil {
		t.Fatalf("invalid trust_mode should fail: %+v", resp)
	}

	writeRPC(t, conn, 2, "channel.set_trust_override", map[string]any{
		"bot_id": bot.ID, "trust_mode": "ask",
	})
	if resp := readResponse(t, r, 2); resp["error"] == nil {
		t.Fatalf("missing channel_id should fail: %+v", resp)
	}

	writeRPC(t, conn, 3, "channel.set_trust_override", map[string]any{
		"channel_id": ch.ID, "bot_id": bot.ID, "trust_mode": "workspace",
	})
	if resp := readResponse(t, r, 3); resp["error"] != nil {
		t.Fatalf("valid override failed: %+v", resp["error"])
	}

	members, err := d.st.ListChannelBots(ctx, ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 1 || members[0].TrustOverride == nil || *members[0].TrustOverride != "workspace" {
		t.Fatalf("members = %+v, want workspace override", members)
	}
}

func TestChannelContinueChainResolvesChannelFromMessage(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	ch := &store.Channel{Name: "general", Kind: "channel"}
	if err := d.st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	msg := &store.Message{ChannelID: ch.ID, SenderType: "user", SenderID: "user", ChainPaused: true}
	if err := d.st.CreateMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}

	fd := &fakeDispatcher{calledCh: make(chan struct{}, 1)}
	d.srv.SetDispatcher(fd)

	conn, r := d.connect(t)
	// Only message_id is supplied; channel must be resolved from the message.
	writeRPC(t, conn, 1, "channel.continue_chain", map[string]any{"message_id": msg.ID})
	if resp := readResponse(t, r, 1); resp["error"] != nil {
		t.Fatalf("continue_chain error = %+v", resp["error"])
	}

	select {
	case <-fd.calledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher ContinueChain was not called")
	}

	fd.mu.Lock()
	defer fd.mu.Unlock()
	if fd.continueChannel != "" {
		t.Fatalf("channelID = %q, want empty (resolved from stored message)", fd.continueChannel)
	}
	if fd.continueMessage != msg.ID {
		t.Fatalf("messageID = %q, want %q", fd.continueMessage, msg.ID)
	}
}

type testDispatcher struct {
	sent      chan *store.Message
	continued chan string
	reloads   int
	mu        sync.Mutex
}

func (d *testDispatcher) HandleUserMessage(_ context.Context, msg *store.Message) error {
	d.sent <- msg
	return nil
}

func (d *testDispatcher) ContinueChain(_ context.Context, channelID, messageID string) error {
	d.continued <- channelID + "|" + messageID
	return nil
}

func (d *testDispatcher) ReloadBots(context.Context) error {
	d.mu.Lock()
	d.reloads++
	d.mu.Unlock()
	return nil
}

func TestChannelViewsAndOrchestratorWiring(t *testing.T) {
	d := startDaemon(t)
	bot := &store.Bot{Name: "coder", Provider: "openai_compat", Model: "m", TrustMode: "workspace"}
	if err := d.st.CreateBot(context.Background(), bot); err != nil {
		t.Fatal(err)
	}
	disp := &testDispatcher{sent: make(chan *store.Message, 1), continued: make(chan string, 1)}
	d.srv.SetDispatcher(disp)

	conn, r := d.connect(t)
	writeRPC(t, conn, 1, "channel.create", map[string]any{"name": "general", "kind": "channel", "bot_ids": []string{"coder"}})
	resp := readResponse(t, r, 1)
	if resp["error"] != nil {
		t.Fatalf("create error = %+v", resp["error"])
	}
	ch, _ := resp["result"].(map[string]any)["channel"].(map[string]any)
	channelID, _ := ch["id"].(string)
	bots, _ := ch["bots"].([]any)
	if len(bots) != 1 {
		t.Fatalf("channel bots = %+v", ch["bots"])
	}

	writeRPC(t, conn, 2, "channel.get", map[string]any{"channel_id": channelID})
	resp = readResponse(t, r, 2)
	gotCh, _ := resp["result"].(map[string]any)["channel"].(map[string]any)
	if gotCh["id"] != channelID || len(gotCh["bots"].([]any)) != 1 {
		t.Fatalf("channel.get = %+v", gotCh)
	}

	writeRPC(t, conn, 3, "bot.reload", map[string]any{})
	_ = readResponse(t, r, 3)
	disp.mu.Lock()
	reloads := disp.reloads
	disp.mu.Unlock()
	if reloads != 1 {
		t.Fatalf("dispatcher reloads = %d", reloads)
	}

	writeRPC(t, conn, 4, "channel.send_message", map[string]any{"channel_id": channelID, "text": "hello"})
	select {
	case msg := <-disp.sent:
		if msg.ChannelID != channelID {
			t.Fatalf("dispatch channel = %q", msg.ChannelID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher was not called")
	}
	_ = readResponse(t, r, 4)

	writeRPC(t, conn, 5, "channel.set_trust_override", map[string]any{
		"channel_id": channelID, "bot_id": bot.ID, "trust_mode": "ask",
	})
	// The update notification can precede the response.
	notificationReceived := false
	for i := 0; i < 4; i++ {
		frame := readFrame(t, r)
		if frame["method"] == "channel:trust_override" {
			notificationReceived = true
		}
		if id, ok := frame["id"].(float64); ok && id == 5 {
			if frame["error"] != nil {
				t.Fatalf("trust override error = %+v", frame["error"])
			}
			break
		}
	}
	if !notificationReceived {
		t.Fatal("trust override was not broadcast")
	}

	msgs, err := d.st.ListMessages(context.Background(), channelID, 10, "")
	if err != nil || len(msgs) == 0 {
		t.Fatalf("messages = %+v, err = %v", msgs, err)
	}
	last := msgs[len(msgs)-1]
	writeRPC(t, conn, 6, "channel.continue_chain", map[string]any{
		"channel_id": channelID, "message_id": last.ID,
	})
	_ = readResponse(t, r, 6)
	select {
	case got := <-disp.continued:
		if got != channelID+"|"+last.ID {
			t.Fatalf("continue args = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("continue chain dispatcher was not called")
	}
}
