package triggers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"kine/internal/store"
)

func TestMatchCron(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 34, 0, 0, time.UTC)
	cases := []struct {
		expr string
		want bool
	}{
		{"34 12 * * *", true},
		{"35 12 * * *", false},
		{"*/2 * * * *", true},
		{"*/5 * * * *", false},
		{"0,30,34 * * * *", true},
		{"30-36 12 * * *", true},
		{"30-36 11 * * *", false},
		{"* * * * 4", true}, // Thursday.
	}
	for _, tc := range cases {
		got, err := MatchCron(tc.expr, now)
		if err != nil {
			t.Fatalf("%q: %v", tc.expr, err)
		}
		if got != tc.want {
			t.Errorf("%q = %v, want %v", tc.expr, got, tc.want)
		}
	}
	if _, err := MatchCron("bad", now); err == nil {
		t.Fatal("bad cron should error")
	}
}

func TestManagerWebhookFires(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	ch := &store.Channel{Name: "ops", Kind: "channel"}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	bot := &store.Bot{Name: "ops-bot", Provider: "openai_compat", Model: "m", TrustMode: "ask"}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	spec, _ := json.Marshal(map[string]any{"port": 0, "prompt": "default prompt"})
	tr := &store.Trigger{BotID: bot.ID, ChannelID: ch.ID, Kind: "webhook", SpecJSON: string(spec), Enabled: true}
	if err := st.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}

	fired := make(chan firedEvent, 1)
	m := NewManager(st, t.TempDir(), func(_ context.Context, got store.Trigger, prompt string) error {
		fired <- firedEvent{got.ID, prompt}
		return nil
	})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	resp, err := http.Post("http://"+m.WebhookAddr()+"/webhook/"+tr.ID, "application/json", bytes.NewBufferString(`{"prompt":"external"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	select {
	case ev := <-fired:
		if ev.id != tr.ID || ev.prompt != "external" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("webhook did not fire")
	}
}

func TestManagerFsnotifyPollingFires(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	ch := &store.Channel{Name: "watch", Kind: "channel"}
	if err := st.CreateChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	bot := &store.Bot{Name: "watcher", Provider: "openai_compat", Model: "m", TrustMode: "ask"}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "watched.txt")
	if err := os.WriteFile(file, []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec, _ := json.Marshal(map[string]any{"path": dir, "prompt": "fs changed"})
	tr := &store.Trigger{BotID: bot.ID, ChannelID: ch.ID, Kind: "fsnotify", SpecJSON: string(spec), Enabled: true}
	if err := st.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var firedCount int
	fired := make(chan struct{}, 1)
	m := NewManager(st, t.TempDir(), func(context.Context, store.Trigger, string) error {
		mu.Lock()
		firedCount++
		mu.Unlock()
		select {
		case fired <- struct{}{}:
		default:
		}
		return nil
	})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	// The watcher takes an initial snapshot, so changing now must fire exactly once.
	time.Sleep(1100 * time.Millisecond)
	if err := os.WriteFile(file, []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fired:
	case <-time.After(5 * time.Second):
		t.Fatal("fsnotify trigger did not fire")
	}
	mu.Lock()
	defer mu.Unlock()
	if firedCount != 1 {
		t.Fatalf("fires = %d, want 1", firedCount)
	}
}

type firedEvent struct {
	id     string
	prompt string
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}
