// Package triggers implements the V1 cron, fsnotify (polling fallback) and
// local webhook triggers.
package triggers

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"kine/internal/store"
)

// FireFunc runs a fired trigger. The orchestrator implements this by creating a
// system message and dispatching the target bot.
type FireFunc func(ctx context.Context, tr store.Trigger, prompt string) error

type spec struct {
	Schedule string `json:"schedule"`
	Prompt   string `json:"prompt"`
	Path     string `json:"path"`
	Port     int    `json:"port"`
}

type watchState struct {
	last      map[string]time.Time
	pending   bool
	changedAt time.Time
}

// Manager watches the triggers table and fires them.
type Manager struct {
	store *store.Store
	home  string
	fire  FireFunc

	mu        sync.Mutex
	triggers  map[string]store.Trigger
	watches   map[string]*watchState
	lastCron  map[string]string
	webhook   *http.Server
	listener  net.Listener
	webhookAt string

	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool
}

// NewManager creates a trigger manager.
func NewManager(st *store.Store, home string, fire FireFunc) *Manager {
	return &Manager{
		store:    st,
		home:     home,
		fire:     fire,
		triggers: make(map[string]store.Trigger),
		watches:  make(map[string]*watchState),
		lastCron: make(map[string]string),
	}
}

// Start loads triggers, starts the polling loop and the webhook listener when
// at least one webhook trigger exists.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return nil
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.started = true
	m.mu.Unlock()

	if err := m.Reload(ctx); err != nil {
		return err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.loop()
	}()
	return nil
}

// Reload refreshes the trigger snapshot from SQLite.
func (m *Manager) Reload(ctx context.Context) error {
	triggers, err := m.store.ListTriggers(ctx, "")
	if err != nil {
		return err
	}
	next := make(map[string]store.Trigger, len(triggers))
	for _, tr := range triggers {
		next[tr.ID] = tr
	}

	m.mu.Lock()
	m.triggers = next
	for id, tr := range next {
		if tr.Kind != "fsnotify" || !tr.Enabled {
			delete(m.watches, id)
			continue
		}
		if _, ok := m.watches[id]; !ok {
			sp := parseSpec(tr.SpecJSON)
			m.watches[id] = &watchState{last: snapshot(sp.Path)}
		}
	}
	for id := range m.watches {
		if _, ok := next[id]; !ok {
			delete(m.watches, id)
		}
	}
	err = m.ensureWebhookLocked()
	m.mu.Unlock()
	return err
}

// Stop shuts down the polling loop and webhook listener.
func (m *Manager) Stop() error {
	m.mu.Lock()
	if !m.started {
		m.mu.Unlock()
		return nil
	}
	m.started = false
	cancel := m.cancel
	srv := m.webhook
	ln := m.listener
	m.webhook = nil
	m.listener = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if srv != nil {
		_ = srv.Close()
	}
	m.wg.Wait()
	return nil
}

// WebhookAddr returns the bound webhook address (useful for tests).
func (m *Manager) WebhookAddr() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.webhookAt
}

func (m *Manager) loop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case now := <-ticker.C:
			m.tick(now)
		}
	}
}

func (m *Manager) tick(now time.Time) {
	m.mu.Lock()
	triggers := make([]store.Trigger, 0, len(m.triggers))
	for _, tr := range m.triggers {
		triggers = append(triggers, tr)
	}
	m.mu.Unlock()

	for _, tr := range triggers {
		if !tr.Enabled {
			continue
		}
		sp := parseSpec(tr.SpecJSON)
		switch tr.Kind {
		case "cron":
			ok, err := MatchCron(sp.Schedule, now)
			if err != nil || !ok {
				continue
			}
			key := now.UTC().Format("200601021504")
			m.mu.Lock()
			if m.lastCron[tr.ID] == key {
				m.mu.Unlock()
				continue
			}
			m.lastCron[tr.ID] = key
			m.mu.Unlock()
			m.fireAsync(tr, sp.Prompt)
		case "fsnotify":
			m.checkWatch(tr, sp, now)
		}
	}
}

func (m *Manager) checkWatch(tr store.Trigger, sp spec, now time.Time) {
	current := snapshot(sp.Path)
	if len(current) == 0 {
		return
	}
	m.mu.Lock()
	state := m.watches[tr.ID]
	if state == nil {
		state = &watchState{last: current}
		m.watches[tr.ID] = state
		m.mu.Unlock()
		return
	}
	if !mapsEqual(state.last, current) {
		state.last = current
		state.pending = true
		state.changedAt = now
	}
	if state.pending && now.Sub(state.changedAt) >= 500*time.Millisecond {
		state.pending = false
		m.mu.Unlock()
		m.fireAsync(tr, sp.Prompt)
		return
	}
	m.mu.Unlock()
}

func mapsEqual(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func snapshot(root string) map[string]time.Time {
	out := make(map[string]time.Time)
	if strings.TrimSpace(root) == "" {
		return out
	}
	info, err := os.Stat(root)
	if err != nil {
		return out
	}
	if !info.IsDir() {
		out[root] = info.ModTime()
		return out
	}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			out[path] = info.ModTime()
		}
		return nil
	})
	return out
}

func (m *Manager) fireAsync(tr store.Trigger, prompt string) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		_ = m.fire(ctx, tr, prompt)
	}()
}

func (m *Manager) ensureWebhookLocked() error {
	hasWebhook := false
	port := 0
	for _, tr := range m.triggers {
		if tr.Kind == "webhook" && tr.Enabled {
			hasWebhook = true
			sp := parseSpec(tr.SpecJSON)
			if port == 0 {
				port = sp.Port
			}
		}
	}
	if !hasWebhook || m.webhook != nil {
		return nil
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("triggers: webhook listen %s: %w", addr, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/webhook/", m.handleWebhook)
	srv := &http.Server{Handler: mux}
	m.webhook = srv
	m.listener = ln
	m.webhookAt = ln.Addr().String()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		_ = srv.Serve(ln)
	}()
	return nil
}

func (m *Manager) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/webhook/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	m.mu.Lock()
	tr, ok := m.triggers[id]
	m.mu.Unlock()
	if !ok || !tr.Enabled || tr.Kind != "webhook" {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Prompt string `json:"prompt"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	prompt := body.Prompt
	if strings.TrimSpace(prompt) == "" {
		prompt = parseSpec(tr.SpecJSON).Prompt
	}
	m.fireAsync(tr, prompt)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func parseSpec(raw string) spec {
	var sp spec
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &sp)
	}
	return sp
}
