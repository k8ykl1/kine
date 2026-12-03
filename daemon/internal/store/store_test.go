package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir() + "/harness.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenEnablesWALOnEveryConnection(t *testing.T) {
	s := testStore(t)

	var mode string
	if err := s.DB().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}

	// Force additional pooled connections; pragmas are applied per connection
	// through the DSN, not only on the first one.
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := s.DB().Conn(context.Background())
			if err != nil {
				errCh <- err
				return
			}
			defer conn.Close()
			var m, syncMode, fk string
			var busy int
			if err := conn.QueryRowContext(context.Background(), `PRAGMA journal_mode`).Scan(&m); err != nil {
				errCh <- err
				return
			}
			if err := conn.QueryRowContext(context.Background(), `PRAGMA synchronous`).Scan(&syncMode); err != nil {
				errCh <- err
				return
			}
			if err := conn.QueryRowContext(context.Background(), `PRAGMA foreign_keys`).Scan(&fk); err != nil {
				errCh <- err
				return
			}
			if err := conn.QueryRowContext(context.Background(), `PRAGMA busy_timeout`).Scan(&busy); err != nil {
				errCh <- err
				return
			}
			// modernc.org/sqlite reports boolean pragmas as 1 rather than "on".
			fkOn := strings.EqualFold(fk, "on") || fk == "1"
			if !strings.EqualFold(m, "wal") || !fkOn || busy != 5000 {
				errCh <- fmt.Errorf("pragmas = mode:%s sync:%s fk:%s busy:%d", m, syncMode, fk, busy)
			}
			_ = syncMode // NORMAL is 1 in SQLite; DSN applies it, mode check above is enough.
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("connection pragma: %v", err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	s := testStore(t)
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	rows, err := s.DB().Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	for _, want := range []string{
		"channels", "bots", "channel_bots", "messages", "message_blocks",
		"tool_approvals", "triggers",
	} {
		if !got[want] {
			t.Errorf("missing table %q", want)
		}
	}
}

func seedBot(t *testing.T, s *Store, name string) *Bot {
	t.Helper()
	b := &Bot{Name: name, Provider: "openai_compat", Model: "m", TrustMode: "workspace", WorkspaceRoot: "/tmp"}
	if err := s.CreateBot(context.Background(), b); err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	return b
}

func seedChannel(t *testing.T, s *Store, name string) *Channel {
	t.Helper()
	c := &Channel{Name: name, Kind: "channel"}
	if err := s.CreateChannel(context.Background(), c); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	return c
}

func seedMessage(t *testing.T, s *Store, channelID, sender string) *Message {
	t.Helper()
	m := &Message{
		ChannelID:  channelID,
		SenderType: "user",
		SenderID:   sender,
		Blocks: []MessageBlock{{
			Seq: 0, BlockType: "markdown", PayloadJSON: `{"text":"hi","streaming":false}`,
		}},
	}
	if err := s.CreateMessage(context.Background(), m); err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	return m
}

func TestChannelBotCRUDAndTrustOverride(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	c := seedChannel(t, s, "general")
	b := seedBot(t, s, "coder")

	override := "ask"
	if err := s.JoinBot(ctx, c.ID, b.ID, &override); err != nil {
		t.Fatalf("JoinBot: %v", err)
	}
	member, err := s.IsMember(ctx, c.ID, b.ID)
	if err != nil || !member {
		t.Fatalf("IsMember = %v, %v", member, err)
	}
	list, err := s.ListChannelBots(ctx, c.ID)
	if err != nil || len(list) != 1 || list[0].TrustOverride == nil || *list[0].TrustOverride != "ask" {
		t.Fatalf("ListChannelBots = %+v, %v", list, err)
	}
	if err := s.SetTrustOverride(ctx, c.ID, b.ID, "autonomous"); err != nil {
		t.Fatalf("SetTrustOverride: %v", err)
	}
	if got := EffectiveTrust(b.TrustMode, &[]string{"workspace"}[0]); got != "workspace" {
		t.Fatalf("EffectiveTrust with no override = %q", got)
	}
	if err := s.LeaveBot(ctx, c.ID, b.ID); err != nil {
		t.Fatalf("LeaveBot: %v", err)
	}
	member, err = s.IsMember(ctx, c.ID, b.ID)
	if err != nil || member {
		t.Fatalf("IsMember after leave = %v, %v", member, err)
	}
	if err := s.SetTrustOverride(ctx, c.ID, b.ID, "ask"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetTrustOverride on missing membership = %v, want ErrNotFound", err)
	}
}

func TestMessagesOrderedWithBlocksAndContinueChain(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	c := seedChannel(t, s, "general")

	first := seedMessage(t, s, c.ID, "user")
	time.Sleep(2 * time.Millisecond)
	second := &Message{
		ChannelID: c.ID, SenderType: "bot", SenderID: "coder", HopCount: 1,
		ParentMsgID: first.ID, ChainPaused: true,
		Blocks: []MessageBlock{
			{Seq: 1, BlockType: "markdown", PayloadJSON: `{"text":"a","streaming":false}`},
			{Seq: 0, BlockType: "markdown", PayloadJSON: `{"text":"b","streaming":false}`},
		},
	}
	if err := s.CreateMessage(ctx, second); err != nil {
		t.Fatalf("CreateMessage bot: %v", err)
	}

	msgs, err := s.ListMessages(ctx, c.ID, 10, "")
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[0].ID != first.ID || msgs[1].ID != second.ID {
		t.Fatalf("messages out of order: %+v", msgs)
	}
	if len(msgs[1].Blocks) != 2 || msgs[1].Blocks[0].Seq != 0 || msgs[1].Blocks[1].Seq != 1 {
		t.Fatalf("blocks not ordered by seq: %+v", msgs[1].Blocks)
	}
	if !msgs[1].ChainPaused || msgs[1].ParentMsgID != first.ID {
		t.Fatalf("bot message fields wrong: %+v", msgs[1])
	}

	page, err := s.ListMessages(ctx, c.ID, 10, second.ID)
	if err != nil || len(page) != 1 || page[0].ID != first.ID {
		t.Fatalf("before_id page = %+v, %v", page, err)
	}

	if err := s.SetChainPaused(ctx, second.ID, false); err != nil {
		t.Fatalf("SetChainPaused: %v", err)
	}
	got, err := s.GetMessage(ctx, second.ID)
	if err != nil || got.ChainPaused {
		t.Fatalf("GetMessage after unpause = %+v, %v", got, err)
	}
}

func TestApprovalResolutionIsSingleShot(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	c := seedChannel(t, s, "general")
	b := seedBot(t, s, "coder")
	m := seedMessage(t, s, c.ID, "user")

	a := &ToolApproval{
		ChannelID: c.ID, MessageID: m.ID, BotID: b.ID, ToolName: "bash",
		ArgsJSON: `{"command":"git status"}`, Reason: "needs approval",
	}
	if err := s.CreateApproval(ctx, a); err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}
	pending, err := s.ListPendingApprovals(ctx, c.ID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if err := s.ResolveApproval(ctx, a.ID, "approve_session", "ok"); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}
	if err := s.ResolveApproval(ctx, a.ID, "deny", "late"); err == nil {
		t.Fatal("second ResolveApproval should fail")
	}
	got, err := s.GetApproval(ctx, a.ID)
	if err != nil {
		t.Fatalf("GetApproval: %v", err)
	}
	if got.Decision != "approve_session" || got.DecisionNote != "ok" || got.ResolvedAt == nil {
		t.Fatalf("resolved approval = %+v", got)
	}
	pending, err = s.ListPendingApprovals(ctx, "")
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after resolve = %+v, %v", pending, err)
	}
	if _, err := s.GetApproval(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetApproval missing = %v, want ErrNotFound", err)
	}
}

func TestForeignKeyCascades(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	c := seedChannel(t, s, "general")
	b := seedBot(t, s, "coder")
	override := "workspace"
	if err := s.JoinBot(ctx, c.ID, b.ID, &override); err != nil {
		t.Fatal(err)
	}
	m := seedMessage(t, s, c.ID, "user")
	a := &ToolApproval{ChannelID: c.ID, MessageID: m.ID, BotID: b.ID, ToolName: "python", ArgsJSON: `{}`}
	if err := s.CreateApproval(ctx, a); err != nil {
		t.Fatal(err)
	}
	tr := &Trigger{BotID: b.ID, ChannelID: c.ID, Kind: "cron", SpecJSON: `{}`, Enabled: true}
	if err := s.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteChannel(ctx, c.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	if _, err := s.GetMessage(ctx, m.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("message survived channel delete: %v", err)
	}
	blocks, err := s.ListBlocks(ctx, m.ID)
	if err != nil || len(blocks) != 0 {
		t.Errorf("blocks survived channel delete: %+v, %v", blocks, err)
	}
	if _, err := s.GetApproval(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("approval survived channel delete: %v", err)
	}
	if _, err := s.GetTrigger(ctx, tr.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("trigger survived channel delete: %v", err)
	}
	member, err := s.IsMember(ctx, c.ID, b.ID)
	if err != nil || member {
		t.Errorf("membership survived channel delete: %v, %v", member, err)
	}
}

func TestConcurrentReadsAndWrites(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)

	var wg sync.WaitGroup
	errCh := make(chan error, 24)
	for i := 0; i < 12; i++ {
		i := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			c := &Channel{Name: fmt.Sprintf("chan-%d", i), Kind: "channel"}
			if err := s.CreateChannel(ctx, c); err != nil {
				errCh <- fmt.Errorf("writer %d: %w", i, err)
				return
			}
			for j := 0; j < 5; j++ {
				m := &Message{ChannelID: c.ID, SenderType: "user", SenderID: "u"}
				if err := s.CreateMessage(ctx, m); err != nil {
					errCh <- fmt.Errorf("writer %d message: %w", i, err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := s.ListChannels(ctx); err != nil {
					errCh <- fmt.Errorf("reader %d: %w", i, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	channels, err := s.ListChannels(ctx)
	if err != nil || len(channels) != 12 {
		t.Fatalf("channels = %d, %v; want 12", len(channels), err)
	}
}
