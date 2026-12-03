// Package orchestrator runs multi-bot turns: context construction, streaming
// markdown, tool loop with trust gates, and mention-based handoff.
package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"kine/internal/backend"
	"kine/internal/config"
	contextmw "kine/internal/context"
	"kine/internal/providers"
	"kine/internal/security"
	"kine/internal/store"
	"kine/internal/tools"
)

// BroadcastFunc publishes a daemon notification to every IPC client.
type BroadcastFunc func(method string, params any)

// CancelRegistrar lets tool.cancel stop a running call from another goroutine.
type CancelRegistrar interface {
	Register(callID string, cancel context.CancelFunc)
	Unregister(callID string)
}

// Config wires the orchestrator to its runtime dependencies.
type Config struct {
	Home      string
	Store     *store.Store
	Gate      *security.ApprovalGate
	Backend   backend.ExecutionBackend
	Broadcast BroadcastFunc
	Cancels   CancelRegistrar
}

// Orchestrator owns the loaded bots and dispatches channel messages.
type Orchestrator struct {
	home      string
	store     *store.Store
	gate      *security.ApprovalGate
	backend   backend.ExecutionBackend
	ownsBack  bool
	broadcast BroadcastFunc
	cancels   CancelRegistrar

	mu     sync.RWMutex
	bots   map[string]*runtimeBot // keyed by bot name
	byID   map[string]*runtimeBot
	closed bool
	wg     sync.WaitGroup
}

type runtimeBot struct {
	cfg        *config.BotConfig
	row        store.Bot
	provider   providers.Provider
	registry   *tools.StaticRegistry
	middleware *contextmw.RollingWindowMiddleware
}

// New creates an orchestrator. ReloadBots must be called before dispatching.
func New(cfg Config) *Orchestrator {
	if cfg.Gate == nil {
		cfg.Gate = security.NewApprovalGate()
	}
	owns := false
	if cfg.Backend == nil {
		cfg.Backend = backend.NewHostBackend(cfg.Home)
		owns = true
	}
	return &Orchestrator{
		home:      cfg.Home,
		store:     cfg.Store,
		gate:      cfg.Gate,
		backend:   cfg.Backend,
		ownsBack:  owns,
		broadcast: cfg.Broadcast,
		cancels:   cfg.Cancels,
		bots:      make(map[string]*runtimeBot),
		byID:      make(map[string]*runtimeBot),
	}
}

// Close waits for active turns and releases an owned backend.
func (o *Orchestrator) Close() error {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return nil
	}
	o.closed = true
	o.mu.Unlock()
	o.wg.Wait()
	if o.ownsBack {
		return o.backend.Close()
	}
	return nil
}

// ReloadBots loads ~/.harness/bots/*/bot.toml, upserts bots in the store and
// rebuilds all provider/tool runtimes atomically.
func (o *Orchestrator) ReloadBots(ctx context.Context) error {
	configs, err := config.LoadBots(o.home)
	if err != nil {
		return err
	}
	next := make(map[string]*runtimeBot, len(configs))
	nextByID := make(map[string]*runtimeBot, len(configs))
	for _, cfg := range configs {
		row, err := o.store.GetBotByName(ctx, cfg.Name)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			row = &store.Bot{Name: cfg.Name, Status: "idle"}
		}
		row.Name = cfg.Name
		row.Provider = cfg.Provider.Type
		row.Model = cfg.Provider.Model
		row.TrustMode = cfg.TrustMode
		row.WorkspaceRoot = cfg.WorkspaceRoot
		row.ConfigPath = cfg.ConfigPath
		if row.Status == "" {
			row.Status = "idle"
		}
		if row.ID == "" {
			if err := o.store.CreateBot(ctx, row); err != nil {
				return err
			}
		} else if err := o.store.UpdateBot(ctx, row); err != nil {
			return err
		}

		provider, err := providers.New(providers.Config{
			Type:        cfg.Provider.Type,
			BaseURL:     cfg.Provider.BaseURL,
			APIKeyEnv:   cfg.Provider.APIKeyEnv,
			Model:       cfg.Provider.Model,
			Temperature: cfg.Provider.Temperature,
			MaxTokens:   cfg.Provider.MaxTokens,
		})
		if err != nil {
			return fmt.Errorf("orchestrator: bot %s: %w", cfg.Name, err)
		}
		venv := cfg.Tools.PythonVenv
		if venv == "" {
			venv = filepath.Join(o.home, "bots", cfg.Name, "venv")
		}
		reg := tools.NewStaticRegistryWithOptions(tools.ToolOptions{
			Backend:           o.backend,
			HomeDir:           o.home,
			BotID:             row.ID,
			VenvPath:          venv,
			HardDeleteAllowed: cfg.Tools.HardDeleteAllowed,
			DefaultTimeout:    time.Duration(cfg.Tools.CommandTimeoutSec) * time.Second,
		})
		bot := &runtimeBot{
			cfg:        cfg,
			row:        *row,
			provider:   provider,
			registry:   reg,
			middleware: contextmw.NewRollingWindow(cfg.Provider.NativeTools),
		}
		next[cfg.Name] = bot
		nextByID[row.ID] = bot
	}

	o.mu.Lock()
	old := o.bots
	o.bots = next
	o.byID = nextByID
	o.mu.Unlock()
	for _, bot := range old {
		_ = bot.registry.Close()
	}
	return nil
}

func (o *Orchestrator) botByName(name string) (*runtimeBot, bool) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	bot, ok := o.bots[name]
	return bot, ok
}

func (o *Orchestrator) botByID(id string) (*runtimeBot, bool) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	bot, ok := o.byID[id]
	return bot, ok
}

func (o *Orchestrator) emit(method string, params any) {
	if o.broadcast != nil {
		o.broadcast(method, params)
	}
}

// HandleUserMessage dispatches a persisted user message to the bots it
// mentions (or the DM bot for kind == "dm").
func (o *Orchestrator) HandleUserMessage(ctx context.Context, msg *store.Message) error {
	if msg == nil {
		return errors.New("orchestrator: nil message")
	}
	ch, err := o.store.GetChannel(ctx, msg.ChannelID)
	if err != nil {
		return err
	}
	targets, err := o.targetsFor(ctx, ch, msg)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	o.wg.Add(1)
	defer o.wg.Done()
	var firstErr error
	for _, bot := range targets {
		if err := o.dispatchChain(ctx, ch, msg, bot); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ContinueChain resumes a paused message and dispatches its mentioned bots.
func (o *Orchestrator) ContinueChain(ctx context.Context, channelID, messageID string) error {
	msg, err := o.store.GetMessage(ctx, messageID)
	if err != nil {
		return err
	}
	ch, err := o.store.GetChannel(ctx, msg.ChannelID)
	if err != nil {
		return err
	}
	if cs, err := o.store.ListBlocks(ctx, msg.ID); err == nil {
		msg.Blocks = cs
	}
	if err := o.store.SetChainPaused(ctx, msg.ID, false); err != nil {
		return err
	}
	msg.ChainPaused = false
	o.emit("channel:message", map[string]any{"channel_id": msg.ChannelID, "message": msg})

	targets, err := o.targetsFor(ctx, ch, msg)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	o.wg.Add(1)
	defer o.wg.Done()
	var firstErr error
	for _, bot := range targets {
		nextHop, _ := security.NextHop(msg.HopCount, ch.MaxHops)
		if err := o.runAndHandoff(ctx, ch, msg, bot, nextHop); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// FireTrigger creates a system message and dispatches the trigger's target bot.
func (o *Orchestrator) FireTrigger(ctx context.Context, tr store.Trigger, prompt string) error {
	ch, err := o.store.GetChannel(ctx, tr.ChannelID)
	if err != nil {
		return err
	}
	text := prompt
	if strings.TrimSpace(text) == "" {
		text = "Trigger fired."
	}
	payload := fmt.Sprintf(`{"text":%q,"streaming":false}`, text)
	msg := &store.Message{
		ChannelID:  tr.ChannelID,
		SenderType: "system",
		SenderID:   "trigger:" + tr.ID,
		Blocks: []store.MessageBlock{{
			Seq: 0, BlockType: "markdown", PayloadJSON: payload,
		}},
	}
	if err := o.store.CreateMessage(ctx, msg); err != nil {
		return err
	}
	o.emit("channel:message", map[string]any{"channel_id": ch.ID, "message": msg})

	bot, ok := o.botByID(tr.BotID)
	if !ok {
		return fmt.Errorf("orchestrator: trigger bot %s not loaded", tr.BotID)
	}
	o.wg.Add(1)
	defer o.wg.Done()
	return o.dispatchChain(ctx, ch, msg, bot)
}

func (o *Orchestrator) targetsFor(ctx context.Context, ch *store.Channel, msg *store.Message) ([]*runtimeBot, error) {
	from := ""
	if msg != nil && msg.SenderType == "bot" {
		from = msg.SenderID
	}
	return o.resolveTargets(ctx, ch, extractMentions(messageText(msg)), from)
}

func (o *Orchestrator) resolveTargets(ctx context.Context, ch *store.Channel, mentions []string, fromName string) ([]*runtimeBot, error) {
	members, err := o.store.ListChannelBots(ctx, ch.ID)
	if err != nil {
		return nil, err
	}
	out := make([]*runtimeBot, 0, len(members))
	seen := make(map[string]bool)
	for _, member := range members {
		bot, ok := o.botByID(member.BotID)
		if !ok {
			continue
		}
		if fromName != "" && fromName == bot.cfg.Name {
			continue
		}
		selected := false
		if len(mentions) > 0 {
			for _, name := range mentions {
				if name == bot.cfg.Name {
					selected = true
					break
				}
			}
		} else if ch.Kind == "dm" {
			selected = true
		}
		if selected && !seen[bot.row.ID] {
			seen[bot.row.ID] = true
			out = append(out, bot)
		}
		if ch.Kind == "dm" && len(mentions) == 0 {
			// A DM has exactly one target; do not fan out to every member.
			break
		}
	}
	return out, nil
}

func (o *Orchestrator) dispatchChain(ctx context.Context, ch *store.Channel, parent *store.Message, bot *runtimeBot) error {
	nextHop, pause := security.NextHop(parent.HopCount, ch.MaxHops)
	if pause {
		return o.pauseChain(ctx, parent)
	}
	return o.runAndHandoff(ctx, ch, parent, bot, nextHop)
}

func (o *Orchestrator) pauseChain(ctx context.Context, parent *store.Message) error {
	if parent.ID == "" {
		return nil
	}
	if err := o.store.SetChainPaused(ctx, parent.ID, true); err != nil {
		return err
	}
	parent.ChainPaused = true
	o.emit("channel:message", map[string]any{"channel_id": parent.ChannelID, "message": parent})
	return nil
}

func (o *Orchestrator) runAndHandoff(ctx context.Context, ch *store.Channel, parent *store.Message, bot *runtimeBot, hop int) error {
	botMsg, text, err := o.runTurn(ctx, ch, parent, bot, hop)
	if err != nil {
		return err
	}
	mentions := extractMentions(text)
	nextTargets, err := o.resolveTargets(ctx, ch, mentions, bot.cfg.Name)
	if err != nil {
		return err
	}
	if len(nextTargets) == 0 {
		return nil
	}
	nextHop, pause := security.NextHop(botMsg.HopCount, ch.MaxHops)
	if pause {
		return o.pauseChain(ctx, botMsg)
	}
	var firstErr error
	for _, nb := range nextTargets {
		if err := o.runAndHandoff(ctx, ch, botMsg, nb, nextHop); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func extractMentions(text string) []string {
	out := make([]string, 0)
	seen := make(map[string]bool)
	for i := 0; i < len(text); i++ {
		if text[i] != '@' {
			continue
		}
		j := i + 1
		for j < len(text) {
			c := text[j]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
				j++
				continue
			}
			break
		}
		if j == i+1 {
			continue
		}
		name := text[i+1 : j]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
		i = j - 1
	}
	return out
}

func messageText(msg *store.Message) string {
	if msg == nil {
		return ""
	}
	var b strings.Builder
	for _, block := range msg.Blocks {
		if block.BlockType != "markdown" {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(block.PayloadJSON), &payload); err == nil {
			b.WriteString(payload.Text)
		}
	}
	return b.String()
}
