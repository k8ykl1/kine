package ipc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"kine/internal/config"
	"kine/internal/store"
	"kine/internal/tools"
)

func (s *Server) daemonPing(context.Context, json.RawMessage) (any, error) {
	return map[string]any{"pong": true, "version": "1.0.0"}, nil
}

func (s *Server) daemonStatus(ctx context.Context, _ json.RawMessage) (any, error) {
	bots, err := s.store.BotCount(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"uptime_sec": int64(time.Since(s.startedAt).Seconds()),
		"db_path":    s.store.Path(),
		"bots":       bots,
	}, nil
}

func (s *Server) channelList(ctx context.Context, _ json.RawMessage) (any, error) {
	channels, err := s.store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]channelView, 0, len(channels))
	for _, c := range channels {
		view, err := s.channelView(ctx, &c)
		if err != nil {
			return nil, err
		}
		out = append(out, *view)
	}
	return map[string]any{"channels": out}, nil
}

type channelGetParams struct {
	ChannelID string `json:"channel_id"`
}

func (s *Server) channelGet(ctx context.Context, raw json.RawMessage) (any, error) {
	var p channelGetParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ChannelID == "" {
		return nil, fmt.Errorf("channel.get: channel_id is required")
	}
	c, err := s.store.GetChannel(ctx, p.ChannelID)
	if err != nil {
		return nil, err
	}
	view, err := s.channelView(ctx, c)
	if err != nil {
		return nil, err
	}
	return map[string]any{"channel": view}, nil
}

type channelView struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Kind      string      `json:"kind"`
	MaxHops   int         `json:"max_hops"`
	CreatedAt time.Time   `json:"created_at"`
	Bots      []store.Bot `json:"bots"`
}

func (s *Server) channelView(ctx context.Context, c *store.Channel) (*channelView, error) {
	if c == nil {
		return nil, fmt.Errorf("channel is nil")
	}
	members, err := s.store.ListChannelBots(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	bots := make([]store.Bot, 0, len(members))
	for _, member := range members {
		b, err := s.store.GetBot(ctx, member.BotID)
		if err != nil {
			continue
		}
		bots = append(bots, *b)
	}
	return &channelView{
		ID: c.ID, Name: c.Name, Kind: c.Kind, MaxHops: c.MaxHops,
		CreatedAt: c.CreatedAt, Bots: bots,
	}, nil
}

type channelCreateParams struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	BotIDs []string `json:"bot_ids"`
}

func (s *Server) channelCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	var p channelCreateParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Name == "" {
		return nil, fmt.Errorf("channel.create: name is required")
	}
	if p.Kind == "" {
		p.Kind = "channel"
	}
	if p.Kind != "channel" && p.Kind != "dm" {
		return nil, fmt.Errorf("channel.create: invalid kind %q", p.Kind)
	}
	c := &store.Channel{Name: p.Name, Kind: p.Kind}
	if err := s.store.CreateChannel(ctx, c); err != nil {
		return nil, err
	}

	joined := make([]string, 0, len(p.BotIDs))
	for _, ref := range p.BotIDs {
		b, err := s.store.GetBotByName(ctx, ref)
		if err != nil {
			b, err = s.store.GetBot(ctx, ref)
		}
		if err != nil {
			continue // unknown bot references are ignored in V1
		}
		if err := s.store.JoinBot(ctx, c.ID, b.ID, nil); err != nil {
			return nil, err
		}
		joined = append(joined, b.ID)
	}

	encoded, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		return nil, err
	}
	out["bot_ids"] = joined
	view, err := s.channelView(ctx, c)
	if err != nil {
		return nil, err
	}
	out["bots"] = view.Bots
	return map[string]any{"channel": out}, nil
}

type channelHistoryParams struct {
	ChannelID string `json:"channel_id"`
	Limit     int    `json:"limit"`
	BeforeID  string `json:"before_id"`
}

func (s *Server) channelHistory(ctx context.Context, raw json.RawMessage) (any, error) {
	var p channelHistoryParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ChannelID == "" {
		return nil, fmt.Errorf("channel.history: channel_id is required")
	}
	msgs, err := s.store.ListMessages(ctx, p.ChannelID, p.Limit, p.BeforeID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"messages": msgs}, nil
}

type sendMessageParams struct {
	ChannelID string `json:"channel_id"`
	Text      string `json:"text"`
}

func (s *Server) channelSendMessage(ctx context.Context, raw json.RawMessage) (any, error) {
	var p sendMessageParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ChannelID == "" {
		return nil, fmt.Errorf("channel.send_message: channel_id is required")
	}
	payload, err := json.Marshal(map[string]any{"text": p.Text, "streaming": false})
	if err != nil {
		return nil, err
	}
	m := &store.Message{
		ChannelID:  p.ChannelID,
		SenderType: "user",
		SenderID:   "user",
		HopCount:   0,
		Blocks: []store.MessageBlock{{
			Seq: 0, BlockType: "markdown", PayloadJSON: string(payload),
		}},
	}
	if err := s.store.CreateMessage(ctx, m); err != nil {
		return nil, fmt.Errorf("channel.send_message: %w", err)
	}
	s.Broadcast("channel:message", map[string]any{
		"channel_id": p.ChannelID,
		"message":    m,
	})
	if s.dispatcher != nil {
		msg := *m
		go func() { _ = s.dispatcher.HandleUserMessage(context.Background(), &msg) }()
	}
	return map[string]any{"message": m}, nil
}

type continueChainParams struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
}

func (s *Server) channelContinueChain(ctx context.Context, raw json.RawMessage) (any, error) {
	var p continueChainParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.MessageID == "" {
		return nil, fmt.Errorf("channel.continue_chain: message_id is required")
	}
	if s.dispatcher != nil {
		if _, err := s.store.GetMessage(ctx, p.MessageID); err != nil {
			return nil, err
		}
		// ContinueChain resolves the channel from the stored message; only an
		// explicit channel_id is forwarded (never the message id).
		channelID := p.ChannelID
		go func() { _ = s.dispatcher.ContinueChain(context.Background(), channelID, p.MessageID) }()
		return okResult(), nil
	}
	if err := s.store.SetChainPaused(ctx, p.MessageID, false); err != nil {
		return nil, err
	}
	m, err := s.store.GetMessage(ctx, p.MessageID)
	if err != nil {
		return nil, err
	}
	s.Broadcast("channel:message", map[string]any{"channel_id": p.ChannelID, "message": m})
	return okResult(), nil
}

type trustOverrideParams struct {
	ChannelID string `json:"channel_id"`
	BotID     string `json:"bot_id"`
	TrustMode string `json:"trust_mode"`
}

func (s *Server) channelSetTrustOverride(ctx context.Context, raw json.RawMessage) (any, error) {
	var p trustOverrideParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ChannelID == "" || p.BotID == "" {
		return nil, fmt.Errorf("channel.set_trust_override: channel_id and bot_id are required")
	}
	switch p.TrustMode {
	case "ask", "workspace", "autonomous":
	default:
		return nil, fmt.Errorf("channel.set_trust_override: invalid trust_mode %q", p.TrustMode)
	}
	if err := s.store.SetTrustOverride(ctx, p.ChannelID, p.BotID, p.TrustMode); err != nil {
		return nil, err
	}
	s.Broadcast("channel:trust_override", map[string]any{
		"channel_id": p.ChannelID, "bot_id": p.BotID, "trust_mode": p.TrustMode,
	})
	return okResult(), nil
}

func (s *Server) botList(ctx context.Context, _ json.RawMessage) (any, error) {
	bots, err := s.store.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"bots": bots}, nil
}

func (s *Server) botReload(ctx context.Context, _ json.RawMessage) (any, error) {
	if s.dispatcher != nil {
		if err := s.dispatcher.ReloadBots(ctx); err != nil {
			return nil, err
		}
		return s.botList(ctx, nil)
	}
	configs, err := config.LoadBots(s.home)
	if err != nil {
		return nil, err
	}
	for _, c := range configs {
		b, err := s.store.GetBotByName(ctx, c.Name)
		if err != nil {
			b = &store.Bot{Name: c.Name}
		}
		b.Provider = c.Provider.Type
		b.Model = c.Provider.Model
		b.TrustMode = c.TrustMode
		b.WorkspaceRoot = c.WorkspaceRoot
		b.ConfigPath = c.ConfigPath
		if b.Status == "" {
			b.Status = "idle"
		}
		if b.ID == "" {
			if err := s.store.CreateBot(ctx, b); err != nil {
				return nil, err
			}
		} else if err := s.store.UpdateBot(ctx, b); err != nil {
			return nil, err
		}
	}
	return s.botList(ctx, nil)
}

type approveParams struct {
	ApprovalID string `json:"approval_id"`
	Decision   string `json:"decision"`
	Note       string `json:"note"`
}

func (s *Server) toolApprove(ctx context.Context, raw json.RawMessage) (any, error) {
	var p approveParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ApprovalID == "" {
		return nil, fmt.Errorf("tool.approve: approval_id is required")
	}
	switch tools.ApprovalDecision(p.Decision) {
	case tools.DecisionApproveOnce, tools.DecisionApproveSession, tools.DecisionDeny:
	default:
		return nil, fmt.Errorf("tool.approve: invalid decision %q", p.Decision)
	}
	approval, err := s.store.GetApproval(ctx, p.ApprovalID)
	if err != nil {
		return nil, err
	}
	if err := s.store.ResolveApproval(ctx, p.ApprovalID, p.Decision, p.Note); err != nil {
		return nil, err
	}
	s.gate.Resolve(p.ApprovalID, tools.ApprovalResponse{
		Decision: tools.ApprovalDecision(p.Decision), Note: p.Note,
	})
	if p.Decision == string(tools.DecisionApproveSession) {
		s.gate.Sessions().Approve(approval.ChannelID, approval.BotID, approval.ToolName)
	}
	return okResult(), nil
}

type cancelParams struct {
	CallID string `json:"call_id"`
}

func (s *Server) toolCancel(_ context.Context, raw json.RawMessage) (any, error) {
	var p cancelParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.CallID == "" {
		return nil, fmt.Errorf("tool.cancel: call_id is required")
	}
	s.cancels.Cancel(p.CallID)
	return okResult(), nil
}

type triggerListParams struct {
	ChannelID string `json:"channel_id"`
}

func (s *Server) triggerList(ctx context.Context, raw json.RawMessage) (any, error) {
	var p triggerListParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	triggers, err := s.store.ListTriggers(ctx, p.ChannelID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"triggers": triggers}, nil
}

type triggerCreateParams struct {
	BotID     string          `json:"bot_id"`
	ChannelID string          `json:"channel_id"`
	Kind      string          `json:"kind"`
	Spec      json.RawMessage `json:"spec"`
}

func (s *Server) triggerCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	var p triggerCreateParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	switch p.Kind {
	case "cron", "fsnotify", "webhook":
	default:
		return nil, fmt.Errorf("trigger.create: invalid kind %q", p.Kind)
	}
	if p.BotID == "" || p.ChannelID == "" {
		return nil, fmt.Errorf("trigger.create: bot_id and channel_id are required")
	}
	if _, err := s.store.GetBot(ctx, p.BotID); err != nil {
		return nil, fmt.Errorf("trigger.create: %w", err)
	}
	if _, err := s.store.GetChannel(ctx, p.ChannelID); err != nil {
		return nil, fmt.Errorf("trigger.create: %w", err)
	}
	spec := string(p.Spec)
	if spec == "" {
		spec = "{}"
	}
	t := &store.Trigger{
		BotID: p.BotID, ChannelID: p.ChannelID, Kind: p.Kind,
		SpecJSON: spec, Enabled: true,
	}
	if err := s.store.CreateTrigger(ctx, t); err != nil {
		return nil, err
	}
	if s.triggers != nil {
		if err := s.triggers.Reload(ctx); err != nil {
			return nil, err
		}
	}
	return map[string]any{"trigger": t}, nil
}

type triggerDeleteParams struct {
	TriggerID string `json:"trigger_id"`
}

func (s *Server) triggerDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	var p triggerDeleteParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.TriggerID == "" {
		return nil, fmt.Errorf("trigger.delete: trigger_id is required")
	}
	if err := s.store.DeleteTrigger(ctx, p.TriggerID); err != nil {
		return nil, err
	}
	if s.triggers != nil {
		if err := s.triggers.Reload(ctx); err != nil {
			return nil, err
		}
	}
	return okResult(), nil
}
