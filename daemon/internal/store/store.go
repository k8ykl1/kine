// Package store implements the V1 SQLite persistence layer for harnessd.
//
// All SQL uses modernc.org/sqlite (pure Go). Every pooled connection is opened
// with the WAL pragmas required by .agents/SPEC.md section 3 via DSN pragmas,
// so readers and a single writer can run concurrently without "database is
// locked" errors on freshly-created connections.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned by lookup methods when no row matches.
var ErrNotFound = errors.New("store: not found")

// Channel mirrors the `channels` table.
type Channel struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	MaxHops   int       `json:"max_hops"`
	CreatedAt time.Time `json:"created_at"`
}

// Bot mirrors the `bots` table.
type Bot struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	TrustMode     string    `json:"trust_mode"`
	WorkspaceRoot string    `json:"workspace_root"`
	ConfigPath    string    `json:"config_path"`
	Status        string    `json:"status"`
	TokensIn      int       `json:"tokens_in"`
	TokensOut     int       `json:"tokens_out"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ChannelBot mirrors the `channel_bots` join table.
type ChannelBot struct {
	ChannelID     string    `json:"channel_id"`
	BotID         string    `json:"bot_id"`
	TrustOverride *string   `json:"trust_override,omitempty"`
	JoinedAt      time.Time `json:"joined_at"`
}

// Message mirrors the `messages` table; Blocks is populated by ListMessages.
type Message struct {
	ID          string         `json:"id"`
	ChannelID   string         `json:"channel_id"`
	SenderType  string         `json:"sender_type"`
	SenderID    string         `json:"sender_id"`
	HopCount    int            `json:"hop_count"`
	ParentMsgID string         `json:"parent_msg_id,omitempty"`
	ChainPaused bool           `json:"chain_paused"`
	CreatedAt   time.Time      `json:"created_at"`
	Blocks      []MessageBlock `json:"blocks,omitempty"`
}

// MessageBlock mirrors the `message_blocks` table.
type MessageBlock struct {
	ID          string    `json:"id"`
	MessageID   string    `json:"message_id"`
	Seq         int       `json:"seq"`
	BlockType   string    `json:"block_type"`
	PayloadJSON string    `json:"payload_json"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ToolApproval mirrors the `tool_approvals` table.
type ToolApproval struct {
	ID           string     `json:"id"`
	ChannelID    string     `json:"channel_id"`
	MessageID    string     `json:"message_id"`
	BotID        string     `json:"bot_id"`
	ToolName     string     `json:"tool_name"`
	ArgsJSON     string     `json:"args_json"`
	Reason       string     `json:"reason"`
	Decision     string     `json:"decision"`
	DecisionNote string     `json:"decision_note"`
	CreatedAt    time.Time  `json:"created_at"`
	ResolvedAt   *time.Time `json:"resolved_at,omitempty"`
}

// Trigger mirrors the `triggers` table.
type Trigger struct {
	ID        string    `json:"id"`
	BotID     string    `json:"bot_id"`
	ChannelID string    `json:"channel_id"`
	Kind      string    `json:"kind"`
	SpecJSON  string    `json:"spec_json"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// Store owns the SQLite connection pool.
type Store struct {
	db   *sql.DB
	path string
}

// NewID returns a cryptographically random, hex-encoded 16-byte identifier.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is fatal in practice; keep a deterministic
		// fallback so callers never receive an empty key.
		return fmt.Sprintf("%016x%016x", time.Now().UnixNano(), os.Getpid())
	}
	return hex.EncodeToString(b[:])
}

// Open opens (or creates) the database at path and applies all migrations.
func Open(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("store: abs path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, fmt.Errorf("store: mkdir: %w", err)
	}

	u := &url.URL{
		Scheme: "file",
		Path:   abs,
		RawQuery: url.Values{
			"_pragma": {
				"journal_mode(WAL)",
				"synchronous(NORMAL)",
				"foreign_keys(ON)",
				"busy_timeout(5000)",
			},
		}.Encode(),
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// WAL allows N readers + 1 writer. Let the pool actually use them.
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	db.SetConnMaxLifetime(0)

	s := &Store{db: db, path: abs}
	if err := s.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.Migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Ping verifies the pool can acquire a connection.
func (s *Store) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("store: ping: %w", err)
	}
	return nil
}

// Path returns the absolute database path.
func (s *Store) Path() string { return s.path }

// DB exposes the underlying pool for the few callers that need raw SQL.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the pool.
func (s *Store) Close() error { return s.db.Close() }

// Migrate creates every V1 table and index if absent. Safe to call repeatedly.
func (s *Store) Migrate(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS channels (
			id              TEXT PRIMARY KEY,
			name            TEXT NOT NULL UNIQUE,
			kind            TEXT NOT NULL CHECK (kind IN ('channel', 'dm')),
			max_hops        INTEGER NOT NULL DEFAULT 8,
			created_at      TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS bots (
			id              TEXT PRIMARY KEY,
			name            TEXT NOT NULL UNIQUE,
			provider        TEXT NOT NULL,
			model           TEXT NOT NULL,
			trust_mode      TEXT NOT NULL CHECK (trust_mode IN ('ask', 'workspace', 'autonomous')),
			workspace_root  TEXT NOT NULL,
			config_path     TEXT NOT NULL,
			status          TEXT NOT NULL DEFAULT 'idle',
			tokens_in       INTEGER NOT NULL DEFAULT 0,
			tokens_out      INTEGER NOT NULL DEFAULT 0,
			updated_at      TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS channel_bots (
			channel_id      TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
			bot_id          TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
			trust_override  TEXT CHECK (trust_override IN ('ask', 'workspace', 'autonomous')),
			joined_at       TEXT NOT NULL,
			PRIMARY KEY (channel_id, bot_id)
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id              TEXT PRIMARY KEY,
			channel_id      TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
			sender_type     TEXT NOT NULL CHECK (sender_type IN ('user', 'bot', 'system')),
			sender_id       TEXT NOT NULL,
			hop_count       INTEGER NOT NULL DEFAULT 0,
			parent_msg_id   TEXT,
			chain_paused    INTEGER NOT NULL DEFAULT 0,
			created_at      TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_channel_time ON messages(channel_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS message_blocks (
			id              TEXT PRIMARY KEY,
			message_id      TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			seq             INTEGER NOT NULL,
			block_type      TEXT NOT NULL CHECK (block_type IN ('markdown', 'terminal', 'diff', 'approval')),
			payload_json    TEXT NOT NULL,
			updated_at      TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_blocks_message_seq ON message_blocks(message_id, seq)`,
		`CREATE TABLE IF NOT EXISTS tool_approvals (
			id              TEXT PRIMARY KEY,
			channel_id      TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
			message_id      TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			bot_id          TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
			tool_name       TEXT NOT NULL,
			args_json       TEXT NOT NULL,
			reason          TEXT NOT NULL,
			decision        TEXT CHECK (decision IN ('pending', 'approve_once', 'approve_session', 'deny')),
			decision_note   TEXT NOT NULL DEFAULT '',
			created_at      TEXT NOT NULL,
			resolved_at     TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_approvals_pending ON tool_approvals(decision, channel_id)`,
		`CREATE TABLE IF NOT EXISTS triggers (
			id              TEXT PRIMARY KEY,
			bot_id          TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
			channel_id      TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
			kind            TEXT NOT NULL CHECK (kind IN ('cron', 'fsnotify', 'webhook')),
			spec_json       TEXT NOT NULL,
			enabled         INTEGER NOT NULL DEFAULT 1,
			created_at      TEXT NOT NULL
		)`,
	}
	for _, stmt := range statements {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("store: migrate: %w", err)
		}
	}
	return nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func notFound(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrNotFound, what)
	}
	return fmt.Errorf("store: %s: %w", what, err)
}

// ---------------------------------------------------------------- channels

// CreateChannel inserts a channel, allocating ID/CreatedAt when empty.
func (s *Store) CreateChannel(ctx context.Context, c *Channel) error {
	if c == nil {
		return errors.New("store: nil channel")
	}
	if c.ID == "" {
		c.ID = NewID()
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now()
	}
	if c.Kind == "" {
		c.Kind = "channel"
	}
	if c.MaxHops == 0 {
		c.MaxHops = 8
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO channels (id, name, kind, max_hops, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.Kind, c.MaxHops, formatTime(c.CreatedAt))
	if err != nil {
		return fmt.Errorf("store: create channel: %w", err)
	}
	return nil
}

func scanChannel(sc interface{ Scan(...any) error }) (*Channel, error) {
	var c Channel
	var created string
	if err := sc.Scan(&c.ID, &c.Name, &c.Kind, &c.MaxHops, &created); err != nil {
		return nil, err
	}
	c.CreatedAt = parseTime(created)
	return &c, nil
}

// GetChannel looks up a channel by id.
func (s *Store) GetChannel(ctx context.Context, id string) (*Channel, error) {
	c, err := scanChannel(s.db.QueryRowContext(ctx,
		`SELECT id, name, kind, max_hops, created_at FROM channels WHERE id = ?`, id))
	if err != nil {
		return nil, notFound(err, "get channel")
	}
	return c, nil
}

// GetChannelByName looks up a channel by its unique name.
func (s *Store) GetChannelByName(ctx context.Context, name string) (*Channel, error) {
	c, err := scanChannel(s.db.QueryRowContext(ctx,
		`SELECT id, name, kind, max_hops, created_at FROM channels WHERE name = ?`, name))
	if err != nil {
		return nil, notFound(err, "get channel by name")
	}
	return c, nil
}

// ListChannels returns channels ordered by creation time.
func (s *Store) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, kind, max_hops, created_at FROM channels ORDER BY created_at, name`)
	if err != nil {
		return nil, fmt.Errorf("store: list channels: %w", err)
	}
	defer rows.Close()
	out := make([]Channel, 0)
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan channel: %w", err)
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// DeleteChannel removes a channel; FK cascades remove its messages, blocks,
// memberships, approvals and triggers.
func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete channel: %w", err)
	}
	return nil
}

// -------------------------------------------------------------------- bots

func scanBot(sc interface{ Scan(...any) error }) (*Bot, error) {
	var b Bot
	var updated string
	if err := sc.Scan(&b.ID, &b.Name, &b.Provider, &b.Model, &b.TrustMode,
		&b.WorkspaceRoot, &b.ConfigPath, &b.Status, &b.TokensIn, &b.TokensOut, &updated); err != nil {
		return nil, err
	}
	b.UpdatedAt = parseTime(updated)
	return &b, nil
}

// CreateBot inserts a bot, allocating ID/UpdatedAt when empty.
func (s *Store) CreateBot(ctx context.Context, b *Bot) error {
	if b == nil {
		return errors.New("store: nil bot")
	}
	if b.ID == "" {
		b.ID = NewID()
	}
	if b.UpdatedAt.IsZero() {
		b.UpdatedAt = time.Now()
	}
	if b.Status == "" {
		b.Status = "idle"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO bots (id, name, provider, model, trust_mode, workspace_root,
			config_path, status, tokens_in, tokens_out, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Name, b.Provider, b.Model, b.TrustMode, b.WorkspaceRoot,
		b.ConfigPath, b.Status, b.TokensIn, b.TokensOut, formatTime(b.UpdatedAt))
	if err != nil {
		return fmt.Errorf("store: create bot: %w", err)
	}
	return nil
}

// GetBot looks up a bot by id.
func (s *Store) GetBot(ctx context.Context, id string) (*Bot, error) {
	b, err := scanBot(s.db.QueryRowContext(ctx,
		`SELECT id, name, provider, model, trust_mode, workspace_root, config_path,
			status, tokens_in, tokens_out, updated_at FROM bots WHERE id = ?`, id))
	if err != nil {
		return nil, notFound(err, "get bot")
	}
	return b, nil
}

// GetBotByName looks up a bot by its unique name.
func (s *Store) GetBotByName(ctx context.Context, name string) (*Bot, error) {
	b, err := scanBot(s.db.QueryRowContext(ctx,
		`SELECT id, name, provider, model, trust_mode, workspace_root, config_path,
			status, tokens_in, tokens_out, updated_at FROM bots WHERE name = ?`, name))
	if err != nil {
		return nil, notFound(err, "get bot by name")
	}
	return b, nil
}

// ListBots returns all bots ordered by name.
func (s *Store) ListBots(ctx context.Context) ([]Bot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, provider, model, trust_mode, workspace_root, config_path,
			status, tokens_in, tokens_out, updated_at FROM bots ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("store: list bots: %w", err)
	}
	defer rows.Close()
	out := make([]Bot, 0)
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan bot: %w", err)
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// UpdateBot updates all mutable bot columns (not the primary key).
func (s *Store) UpdateBot(ctx context.Context, b *Bot) error {
	if b == nil || b.ID == "" {
		return errors.New("store: update bot requires id")
	}
	b.UpdatedAt = time.Now()
	res, err := s.db.ExecContext(ctx,
		`UPDATE bots SET name = ?, provider = ?, model = ?, trust_mode = ?,
			workspace_root = ?, config_path = ?, status = ?, tokens_in = ?, tokens_out = ?,
			updated_at = ? WHERE id = ?`,
		b.Name, b.Provider, b.Model, b.TrustMode, b.WorkspaceRoot, b.ConfigPath,
		b.Status, b.TokensIn, b.TokensOut, formatTime(b.UpdatedAt), b.ID)
	if err != nil {
		return fmt.Errorf("store: update bot: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: bot %s", ErrNotFound, b.ID)
	}
	return nil
}

// SetBotStatus updates the live status/token counters.
func (s *Store) SetBotStatus(ctx context.Context, id, status string, tokensIn, tokensOut int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE bots SET status = ?, tokens_in = ?, tokens_out = ?, updated_at = ? WHERE id = ?`,
		status, tokensIn, tokensOut, formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: set bot status: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: bot %s", ErrNotFound, id)
	}
	return nil
}

// DeleteBot removes a bot; FK cascades remove memberships, approvals, triggers.
func (s *Store) DeleteBot(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM bots WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete bot: %w", err)
	}
	return nil
}

// BotCount returns the number of registered bots.
func (s *Store) BotCount(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bots`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: bot count: %w", err)
	}
	return n, nil
}

// ----------------------------------------------------------- channel_bots

// JoinBot adds a bot to a channel with an optional trust override.
func (s *Store) JoinBot(ctx context.Context, channelID, botID string, trustOverride *string) error {
	if trustOverride != nil && !validTrust(*trustOverride) {
		return fmt.Errorf("store: invalid trust override %q", *trustOverride)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO channel_bots (channel_id, bot_id, trust_override, joined_at)
		 VALUES (?, ?, ?, ?)`, channelID, botID, trustOverride, formatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("store: join bot: %w", err)
	}
	return nil
}

func validTrust(mode string) bool {
	switch mode {
	case "ask", "workspace", "autonomous":
		return true
	}
	return false
}

// LeaveBot removes a bot from a channel.
func (s *Store) LeaveBot(ctx context.Context, channelID, botID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM channel_bots WHERE channel_id = ? AND bot_id = ?`, channelID, botID)
	if err != nil {
		return fmt.Errorf("store: leave bot: %w", err)
	}
	return nil
}

// SetTrustOverride updates the per-channel trust override for a bot.
func (s *Store) SetTrustOverride(ctx context.Context, channelID, botID, mode string) error {
	if !validTrust(mode) {
		return fmt.Errorf("store: invalid trust mode %q", mode)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE channel_bots SET trust_override = ? WHERE channel_id = ? AND bot_id = ?`,
		mode, channelID, botID)
	if err != nil {
		return fmt.Errorf("store: set trust override: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: membership %s/%s", ErrNotFound, channelID, botID)
	}
	return nil
}

// ListChannelBots returns the memberships of a channel.
func (s *Store) ListChannelBots(ctx context.Context, channelID string) ([]ChannelBot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT channel_id, bot_id, trust_override, joined_at FROM channel_bots
		 WHERE channel_id = ? ORDER BY joined_at`, channelID)
	if err != nil {
		return nil, fmt.Errorf("store: list channel bots: %w", err)
	}
	defer rows.Close()
	out := make([]ChannelBot, 0)
	for rows.Next() {
		var cb ChannelBot
		var override sql.NullString
		var joined string
		if err := rows.Scan(&cb.ChannelID, &cb.BotID, &override, &joined); err != nil {
			return nil, fmt.Errorf("store: scan channel bot: %w", err)
		}
		if override.Valid {
			v := override.String
			cb.TrustOverride = &v
		}
		cb.JoinedAt = parseTime(joined)
		out = append(out, cb)
	}
	return out, rows.Err()
}

// IsMember reports whether a bot belongs to a channel.
func (s *Store) IsMember(ctx context.Context, channelID, botID string) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM channel_bots WHERE channel_id = ? AND bot_id = ?`,
		channelID, botID).Scan(&n); err != nil {
		return false, fmt.Errorf("store: is member: %w", err)
	}
	return n > 0, nil
}

// ---------------------------------------------------------------- messages

func scanMessage(sc interface{ Scan(...any) error }) (*Message, error) {
	var m Message
	var parent sql.NullString
	var paused int
	var created string
	if err := sc.Scan(&m.ID, &m.ChannelID, &m.SenderType, &m.SenderID, &m.HopCount,
		&parent, &paused, &created); err != nil {
		return nil, err
	}
	if parent.Valid {
		m.ParentMsgID = parent.String
	}
	m.ChainPaused = paused != 0
	m.CreatedAt = parseTime(created)
	return &m, nil
}

// CreateMessage inserts a message and its blocks atomically.
func (s *Store) CreateMessage(ctx context.Context, m *Message) error {
	if m == nil {
		return errors.New("store: nil message")
	}
	if m.ID == "" {
		m.ID = NewID()
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin create message: %w", err)
	}
	defer tx.Rollback()

	paused := 0
	if m.ChainPaused {
		paused = 1
	}
	var parent any
	if m.ParentMsgID != "" {
		parent = m.ParentMsgID
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO messages (id, channel_id, sender_type, sender_id, hop_count, parent_msg_id, chain_paused, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ChannelID, m.SenderType, m.SenderID, m.HopCount, parent, paused, formatTime(m.CreatedAt)); err != nil {
		return fmt.Errorf("store: create message: %w", err)
	}
	for i := range m.Blocks {
		b := &m.Blocks[i]
		if b.ID == "" {
			b.ID = NewID()
		}
		if b.MessageID == "" {
			b.MessageID = m.ID
		}
		if b.UpdatedAt.IsZero() {
			b.UpdatedAt = m.CreatedAt
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO message_blocks (id, message_id, seq, block_type, payload_json, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			b.ID, b.MessageID, b.Seq, b.BlockType, b.PayloadJSON, formatTime(b.UpdatedAt)); err != nil {
			return fmt.Errorf("store: create message block: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit create message: %w", err)
	}
	return nil
}

// GetMessage looks up a message by id (without blocks).
func (s *Store) GetMessage(ctx context.Context, id string) (*Message, error) {
	m, err := scanMessage(s.db.QueryRowContext(ctx,
		`SELECT id, channel_id, sender_type, sender_id, hop_count, parent_msg_id, chain_paused, created_at
		 FROM messages WHERE id = ?`, id))
	if err != nil {
		return nil, notFound(err, "get message")
	}
	return m, nil
}

// ListMessages returns up to limit messages before beforeID, oldest first,
// with their blocks attached in seq order. limit <= 0 means 100.
func (s *Store) ListMessages(ctx context.Context, channelID string, limit int, beforeID string) ([]Message, error) {
	if limit <= 0 {
		limit = 100
	}
	before := ""
	if beforeID != "" {
		m, err := s.GetMessage(ctx, beforeID)
		if err != nil {
			return nil, err
		}
		before = formatTime(m.CreatedAt)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, channel_id, sender_type, sender_id, hop_count, parent_msg_id, chain_paused, created_at
		 FROM messages WHERE channel_id = ? AND (? = '' OR created_at < ?)
		 ORDER BY created_at DESC LIMIT ?`, channelID, before, before, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list messages: %w", err)
	}
	defer rows.Close()
	out := make([]Message, 0, limit)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan message: %w", err)
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate messages: %w", err)
	}
	// Reverse to chronological order.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	for i := range out {
		blocks, err := s.ListBlocks(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Blocks = blocks
	}
	return out, nil
}

// SetChainPaused toggles the inline "Continue chain?" prompt flag.
func (s *Store) SetChainPaused(ctx context.Context, messageID string, paused bool) error {
	v := 0
	if paused {
		v = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET chain_paused = ? WHERE id = ?`, v, messageID)
	if err != nil {
		return fmt.Errorf("store: set chain paused: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: message %s", ErrNotFound, messageID)
	}
	return nil
}

// ---------------------------------------------------------- message_blocks

// AddBlock appends a block to a message.
func (s *Store) AddBlock(ctx context.Context, b *MessageBlock) error {
	if b == nil {
		return errors.New("store: nil block")
	}
	if b.ID == "" {
		b.ID = NewID()
	}
	if b.UpdatedAt.IsZero() {
		b.UpdatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO message_blocks (id, message_id, seq, block_type, payload_json, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		b.ID, b.MessageID, b.Seq, b.BlockType, b.PayloadJSON, formatTime(b.UpdatedAt))
	if err != nil {
		return fmt.Errorf("store: add block: %w", err)
	}
	return nil
}

// ListBlocks returns a message's blocks in seq order.
func (s *Store) ListBlocks(ctx context.Context, messageID string) ([]MessageBlock, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, message_id, seq, block_type, payload_json, updated_at
		 FROM message_blocks WHERE message_id = ? ORDER BY seq`, messageID)
	if err != nil {
		return nil, fmt.Errorf("store: list blocks: %w", err)
	}
	defer rows.Close()
	out := make([]MessageBlock, 0)
	for rows.Next() {
		var b MessageBlock
		var updated string
		if err := rows.Scan(&b.ID, &b.MessageID, &b.Seq, &b.BlockType, &b.PayloadJSON, &updated); err != nil {
			return nil, fmt.Errorf("store: scan block: %w", err)
		}
		b.UpdatedAt = parseTime(updated)
		out = append(out, b)
	}
	return out, rows.Err()
}

// UpdateBlockPayload replaces the JSON payload of a block.
func (s *Store) UpdateBlockPayload(ctx context.Context, id, payload string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE message_blocks SET payload_json = ?, updated_at = ? WHERE id = ?`,
		payload, formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: update block: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: block %s", ErrNotFound, id)
	}
	return nil
}

// ----------------------------------------------------------- tool_approvals

func scanApproval(sc interface{ Scan(...any) error }) (*ToolApproval, error) {
	var a ToolApproval
	var decision sql.NullString
	var resolved sql.NullString
	var created string
	if err := sc.Scan(&a.ID, &a.ChannelID, &a.MessageID, &a.BotID, &a.ToolName,
		&a.ArgsJSON, &a.Reason, &decision, &a.DecisionNote, &created, &resolved); err != nil {
		return nil, err
	}
	a.Decision = decision.String
	a.CreatedAt = parseTime(created)
	if resolved.Valid {
		t := parseTime(resolved.String)
		a.ResolvedAt = &t
	}
	return &a, nil
}

// CreateApproval records a pending approval gate.
func (s *Store) CreateApproval(ctx context.Context, a *ToolApproval) error {
	if a == nil {
		return errors.New("store: nil approval")
	}
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.Decision == "" {
		a.Decision = "pending"
	}
	if a.Decision != "pending" {
		return fmt.Errorf("store: new approval must be pending, got %q", a.Decision)
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO tool_approvals (id, channel_id, message_id, bot_id, tool_name,
			args_json, reason, decision, decision_note, created_at, resolved_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		a.ID, a.ChannelID, a.MessageID, a.BotID, a.ToolName,
		a.ArgsJSON, a.Reason, a.Decision, a.DecisionNote, formatTime(a.CreatedAt))
	if err != nil {
		return fmt.Errorf("store: create approval: %w", err)
	}
	return nil
}

// GetApproval looks up an approval by id.
func (s *Store) GetApproval(ctx context.Context, id string) (*ToolApproval, error) {
	a, err := scanApproval(s.db.QueryRowContext(ctx,
		`SELECT id, channel_id, message_id, bot_id, tool_name, args_json, reason,
			decision, decision_note, created_at, resolved_at FROM tool_approvals WHERE id = ?`, id))
	if err != nil {
		return nil, notFound(err, "get approval")
	}
	return a, nil
}

// ListPendingApprovals returns pending approvals, optionally filtered by channel.
func (s *Store) ListPendingApprovals(ctx context.Context, channelID string) ([]ToolApproval, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, channel_id, message_id, bot_id, tool_name, args_json, reason,
			decision, decision_note, created_at, resolved_at
		 FROM tool_approvals WHERE decision = 'pending' AND (? = '' OR channel_id = ?)
		 ORDER BY created_at`, channelID, channelID)
	if err != nil {
		return nil, fmt.Errorf("store: list pending approvals: %w", err)
	}
	defer rows.Close()
	out := make([]ToolApproval, 0)
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan approval: %w", err)
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ResolveApproval atomically moves a pending approval to a final decision.
// Resolving an already-resolved approval returns an error.
func (s *Store) ResolveApproval(ctx context.Context, id, decision, note string) error {
	switch decision {
	case "approve_once", "approve_session", "deny":
	default:
		return fmt.Errorf("store: invalid approval decision %q", decision)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin resolve approval: %w", err)
	}
	defer tx.Rollback()

	var current sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT decision FROM tool_approvals WHERE id = ?`, id).Scan(&current); err != nil {
		return notFound(err, "resolve approval")
	}
	if current.String != "pending" {
		return fmt.Errorf("store: approval %s already resolved as %q", id, current.String)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE tool_approvals SET decision = ?, decision_note = ?, resolved_at = ?
		 WHERE id = ? AND decision = 'pending'`,
		decision, note, formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: resolve approval: %w", err)
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return fmt.Errorf("store: approval %s was resolved concurrently", id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit resolve approval: %w", err)
	}
	return nil
}

// ----------------------------------------------------------------- triggers

// CreateTrigger inserts a trigger, allocating ID/CreatedAt when empty.
func (s *Store) CreateTrigger(ctx context.Context, t *Trigger) error {
	if t == nil {
		return errors.New("store: nil trigger")
	}
	switch t.Kind {
	case "cron", "fsnotify", "webhook":
	default:
		return fmt.Errorf("store: invalid trigger kind %q", t.Kind)
	}
	if t.ID == "" {
		t.ID = NewID()
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	enabled := 1
	if !t.Enabled {
		enabled = 0
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO triggers (id, bot_id, channel_id, kind, spec_json, enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.BotID, t.ChannelID, t.Kind, t.SpecJSON, enabled, formatTime(t.CreatedAt))
	if err != nil {
		return fmt.Errorf("store: create trigger: %w", err)
	}
	return nil
}

// GetTrigger looks up a trigger by id.
func (s *Store) GetTrigger(ctx context.Context, id string) (*Trigger, error) {
	var t Trigger
	var enabled int
	var created string
	if err := s.db.QueryRowContext(ctx,
		`SELECT id, bot_id, channel_id, kind, spec_json, enabled, created_at FROM triggers WHERE id = ?`,
		id).Scan(&t.ID, &t.BotID, &t.ChannelID, &t.Kind, &t.SpecJSON, &enabled, &created); err != nil {
		return nil, notFound(err, "get trigger")
	}
	t.Enabled = enabled != 0
	t.CreatedAt = parseTime(created)
	return &t, nil
}

// ListTriggers returns triggers, optionally filtered by channel ("" = all).
func (s *Store) ListTriggers(ctx context.Context, channelID string) ([]Trigger, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, bot_id, channel_id, kind, spec_json, enabled, created_at
		 FROM triggers WHERE (? = '' OR channel_id = ?) ORDER BY created_at`, channelID, channelID)
	if err != nil {
		return nil, fmt.Errorf("store: list triggers: %w", err)
	}
	defer rows.Close()
	out := make([]Trigger, 0)
	for rows.Next() {
		var t Trigger
		var enabled int
		var created string
		if err := rows.Scan(&t.ID, &t.BotID, &t.ChannelID, &t.Kind, &t.SpecJSON, &enabled, &created); err != nil {
			return nil, fmt.Errorf("store: scan trigger: %w", err)
		}
		t.Enabled = enabled != 0
		t.CreatedAt = parseTime(created)
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTrigger removes a trigger by id.
func (s *Store) DeleteTrigger(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM triggers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete trigger: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: trigger %s", ErrNotFound, id)
	}
	return nil
}

// SetTriggerEnabled toggles a trigger.
func (s *Store) SetTriggerEnabled(ctx context.Context, id string, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE triggers SET enabled = ? WHERE id = ?`, v, id)
	if err != nil {
		return fmt.Errorf("store: set trigger enabled: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: trigger %s", ErrNotFound, id)
	}
	return nil
}

// EffectiveTrust applies a channel membership override on top of a bot's mode.
func EffectiveTrust(mode string, override *string) string {
	if override != nil && validTrust(*override) {
		return strings.ToLower(*override)
	}
	if mode == "" {
		return "ask"
	}
	return strings.ToLower(mode)
}
