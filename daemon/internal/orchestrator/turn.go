package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	contextmw "kine/internal/context"
	"kine/internal/providers"
	"kine/internal/security"
	"kine/internal/store"
	"kine/internal/tools"
)

type markdownPayload struct {
	Text      string `json:"text"`
	Streaming bool   `json:"streaming"`
}

type terminalPayload struct {
	CallID   string `json:"call_id"`
	Tool     string `json:"tool"`
	Command  string `json:"command"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Running  bool   `json:"running"`
}

type diffPayload struct {
	FilePath string           `json:"file_path"`
	Hunks    []tools.DiffHunk `json:"hunks"`
}

type approvalPayload struct {
	ApprovalID string         `json:"approval_id"`
	BotID      string         `json:"bot_id"`
	Tool       string         `json:"tool"`
	Args       map[string]any `json:"args"`
	Reason     string         `json:"reason"`
	Workspace  string         `json:"workspace"`
	Status     string         `json:"status"`
	Note       string         `json:"note"`
}

func (o *Orchestrator) runTurn(ctx context.Context, ch *store.Channel, parent *store.Message, bot *runtimeBot, hop int) (*store.Message, string, error) {
	o.setStatus(ctx, ch.ID, bot, "thinking", "")

	history, err := o.loadHistory(ctx, ch.ID)
	if err != nil {
		o.setStatus(ctx, ch.ID, bot, "error", err.Error())
		return nil, "", err
	}

	payloadJSON, _ := json.Marshal(markdownPayload{Text: "", Streaming: true})
	msg := &store.Message{
		ChannelID:   ch.ID,
		SenderType:  "bot",
		SenderID:    bot.cfg.Name,
		HopCount:    hop,
		ParentMsgID: parent.ID,
		Blocks: []store.MessageBlock{{
			ID: store.NewID(), Seq: 0, BlockType: "markdown", PayloadJSON: string(payloadJSON),
		}},
	}
	if err := o.store.CreateMessage(ctx, msg); err != nil {
		o.setStatus(ctx, ch.ID, bot, "error", err.Error())
		return nil, "", err
	}
	o.emitMessage(msg)

	var textBuf strings.Builder
	lastStream := time.Now()
	onDelta := func(delta string) {
		if delta == "" {
			return
		}
		textBuf.WriteString(delta)
		if time.Since(lastStream) < 40*time.Millisecond {
			return
		}
		lastStream = time.Now()
		o.updateMarkdown(context.Background(), msg, textBuf.String(), true)
	}

	transient := make([]contextmw.StoredMessage, 0)
	const maxToolRounds = 8
	for round := 0; round < maxToolRounds; round++ {
		ctxReq := contextmw.ContextRequest{
			ChannelID:    ch.ID,
			BotID:        bot.row.ID,
			SystemPrompt: bot.cfg.SystemPrompt,
			MaxTokens:    contextBudget(bot),
			History:      append(append([]contextmw.StoredMessage(nil), history...), transient...),
		}
		prepared, err := bot.middleware.PrepareContext(ctx, ctxReq)
		if err != nil {
			o.failTurn(ctx, ch, bot, msg, err)
			return nil, "", err
		}

		chatReq := providers.ChatRequest{
			Model:        bot.cfg.Provider.Model,
			SystemPrompt: prepared.SystemPrompt,
			Messages:     prepared.Messages,
			Temperature:  bot.cfg.Provider.Temperature,
			MaxTokens:    bot.cfg.Provider.MaxTokens,
		}
		if bot.cfg.Provider.NativeTools {
			chatReq.Tools = bot.registry.List()
		}
		resp, err := bot.provider.ChatStream(ctx, chatReq, onDelta)
		if err != nil {
			o.failTurn(ctx, ch, bot, msg, err)
			return nil, "", err
		}
		o.addTokens(ctx, ch.ID, bot, resp.TokensIn, resp.TokensOut)

		if current := resp.Text; current != "" {
			existing := textBuf.String()
			if !strings.HasSuffix(existing, current) {
				textBuf.WriteString(current)
			}
		}
		if len(resp.ToolCalls) == 0 {
			break
		}

		transient = append(transient, contextmw.StoredMessage{
			Role: "assistant", SenderID: bot.cfg.Name, Content: resp.Text,
		})
		for _, call := range resp.ToolCalls {
			if call.ID == "" {
				call.ID = store.NewID()
			}
			result, runErr := o.executeTool(ctx, ch, msg, bot, call)
			content := ""
			if result != nil {
				content = result.Output
				if result.Error != "" {
					if content != "" {
						content += "\n"
					}
					content += result.Error
				}
				if content == "" {
					content = fmt.Sprintf("exit_code=%d", result.ExitCode)
				}
			}
			if runErr != nil {
				if content != "" {
					content += "\n"
				}
				content += runErr.Error()
			}
			transient = append(transient, contextmw.StoredMessage{
				Role: "tool", SenderID: call.Name, Content: content,
			})
		}
	}

	o.updateMarkdown(ctx, msg, textBuf.String(), false)
	o.setStatus(ctx, ch.ID, bot, "idle", "")
	return msg, textBuf.String(), nil
}

func contextBudget(bot *runtimeBot) int {
	if bot.cfg.Provider.MaxTokens >= 2048 {
		return bot.cfg.Provider.MaxTokens
	}
	return 8192
}

func (o *Orchestrator) loadHistory(ctx context.Context, channelID string) ([]contextmw.StoredMessage, error) {
	msgs, err := o.store.ListMessages(ctx, channelID, 200, "")
	if err != nil {
		return nil, err
	}
	out := make([]contextmw.StoredMessage, 0, len(msgs))
	for _, msg := range msgs {
		role := msg.SenderType
		if role == "bot" {
			role = "assistant"
		}
		out = append(out, contextmw.StoredMessage{
			ID: msg.ID, ChannelID: msg.ChannelID, SenderID: msg.SenderID,
			Role: role, Content: messageText(&msg), HopCount: msg.HopCount, CreatedAt: msg.CreatedAt,
		})
	}
	return out, nil
}

func (o *Orchestrator) updateMarkdown(ctx context.Context, msg *store.Message, text string, streaming bool) {
	if len(msg.Blocks) == 0 {
		return
	}
	payload, _ := json.Marshal(markdownPayload{Text: text, Streaming: streaming})
	msg.Blocks[0].PayloadJSON = string(payload)
	_ = o.store.UpdateBlockPayload(ctx, msg.Blocks[0].ID, string(payload))
	o.emitMessage(msg)
}

func (o *Orchestrator) failTurn(ctx context.Context, ch *store.Channel, bot *runtimeBot, msg *store.Message, turnErr error) {
	o.updateMarkdown(ctx, msg, "\n\n[error: "+turnErr.Error()+"]", false)
	o.setStatus(ctx, ch.ID, bot, "error", turnErr.Error())
}

func (o *Orchestrator) executeTool(ctx context.Context, ch *store.Channel, msg *store.Message, bot *runtimeBot, call tools.ToolCall) (*tools.ToolResult, error) {
	if _, ok := bot.registry.Get(call.Name); !ok {
		return nil, fmt.Errorf("unknown tool %q", call.Name)
	}
	command := ""
	switch call.Name {
	case "bash":
		command, _ = call.Args["command"].(string)
	case "python":
		command, _ = call.Args["code"].(string)
	}
	inside := o.insideWorkspace(bot, call)
	mode := o.trustMode(ctx, ch, bot)
	sessionApproved := o.gate.Sessions().IsApproved(ch.ID, bot.row.ID, call.Name)
	allowed, reason := security.EvaluateTrust(
		tools.TrustMode(mode), call.Name, inside, command,
		bot.cfg.Tools.AllowedBashPrefixes, sessionApproved,
	)
	if !allowed {
		decision, note, err := o.requestApproval(ctx, ch, msg, bot, call, reason)
		if err != nil {
			return nil, err
		}
		if decision == tools.DecisionDeny {
			return &tools.ToolResult{
				CallID: call.ID,
				Error:  "denied by user" + noteSuffix(note),
			}, nil
		}
		if decision == tools.DecisionApproveSession {
			o.gate.Sessions().Approve(ch.ID, bot.row.ID, call.Name)
		}
	}

	o.setStatus(ctx, ch.ID, bot, "tool_running", "")
	switch call.Name {
	case "bash", "python":
		return o.executeStreamingTool(ctx, ch, msg, bot, call)
	default:
		res, err := bot.registry.Execute(ctx, call, bot.cfg.WorkspaceRoot, nil)
		if err == nil && len(res.DiffHunks) > 0 {
			for _, hunk := range res.DiffHunks {
				_, _ = o.addBlock(ctx, msg, "diff", diffPayload{FilePath: hunk.FilePath, Hunks: []tools.DiffHunk{hunk}})
			}
		}
		return res, err
	}
}

func noteSuffix(note string) string {
	if strings.TrimSpace(note) == "" {
		return ""
	}
	return ": " + note
}

func (o *Orchestrator) insideWorkspace(bot *runtimeBot, call tools.ToolCall) bool {
	switch call.Name {
	case "read_file", "edit_file", "create_file", "delete_file":
		path, _ := call.Args["path"].(string)
		if path == "" {
			return false
		}
		_, inside, err := security.JailPath(bot.cfg.WorkspaceRoot, path)
		return err == nil && inside
	default:
		return true
	}
}

func (o *Orchestrator) trustMode(ctx context.Context, ch *store.Channel, bot *runtimeBot) string {
	members, err := o.store.ListChannelBots(ctx, ch.ID)
	if err == nil {
		for _, member := range members {
			if member.BotID == bot.row.ID {
				return store.EffectiveTrust(bot.cfg.TrustMode, member.TrustOverride)
			}
		}
	}
	return store.EffectiveTrust(bot.cfg.TrustMode, nil)
}

func (o *Orchestrator) requestApproval(ctx context.Context, ch *store.Channel, msg *store.Message, bot *runtimeBot, call tools.ToolCall, reason string) (tools.ApprovalDecision, string, error) {
	argsJSON, _ := json.Marshal(call.Args)
	approvalID := store.NewID()
	approval := &store.ToolApproval{
		ID: approvalID, ChannelID: ch.ID, MessageID: msg.ID, BotID: bot.row.ID,
		ToolName: call.Name, ArgsJSON: string(argsJSON), Reason: reason,
	}
	if err := o.store.CreateApproval(ctx, approval); err != nil {
		return tools.DecisionDeny, "", err
	}
	waitCh := o.gate.Request(approvalID)
	_, _ = o.addBlockWithID(ctx, msg, "appr_"+approvalID, "approval", approvalPayload{
		ApprovalID: approvalID, BotID: bot.row.Name, Tool: call.Name, Args: call.Args,
		Reason: reason, Workspace: bot.cfg.WorkspaceRoot, Status: "pending",
	})
	o.emit("approval:requested", map[string]any{
		"approval_id": approvalID, "channel_id": ch.ID, "message_id": msg.ID,
		"bot_id": bot.row.Name, "tool": call.Name, "args": call.Args,
		"reason": reason, "workspace": bot.cfg.WorkspaceRoot,
	})
	o.setStatus(ctx, ch.ID, bot, "waiting_approval", "")

	var response tools.ApprovalResponse
	select {
	case response = <-waitCh:
	case <-ctx.Done():
		o.gate.Cancel(approvalID, "turn canceled")
		response = tools.ApprovalResponse{Decision: tools.DecisionDeny, Note: "turn canceled"}
	}
	if response.Decision == "" {
		response.Decision = tools.DecisionDeny
	}
	status := string(response.Decision)
	if current, err := o.store.GetApproval(ctx, approvalID); err == nil && current.Decision == "pending" {
		_ = o.store.ResolveApproval(ctx, approvalID, status, response.Note)
	}
	payload, _ := json.Marshal(approvalPayload{
		ApprovalID: approvalID, BotID: bot.row.Name, Tool: call.Name, Args: call.Args,
		Reason: reason, Workspace: bot.cfg.WorkspaceRoot, Status: status, Note: response.Note,
	})
	blockID := "appr_" + approvalID
	_ = o.store.UpdateBlockPayload(ctx, blockID, string(payload))
	for i := range msg.Blocks {
		if msg.Blocks[i].ID == blockID {
			msg.Blocks[i].PayloadJSON = string(payload)
		}
	}
	o.emitMessage(msg)
	o.setStatus(ctx, ch.ID, bot, "tool_running", "")
	return response.Decision, response.Note, nil
}

func (o *Orchestrator) executeStreamingTool(ctx context.Context, ch *store.Channel, msg *store.Message, bot *runtimeBot, call tools.ToolCall) (*tools.ToolResult, error) {
	command := ""
	if call.Name == "bash" {
		command, _ = call.Args["command"].(string)
	} else {
		command, _ = call.Args["code"].(string)
	}
	payload := &terminalPayload{
		CallID: call.ID, Tool: call.Name, Command: command, Running: true,
	}
	block, err := o.addBlock(ctx, msg, "terminal", payload)
	if err != nil {
		return nil, err
	}

	var mu sync.Mutex
	finished := false
	sink := &toolEventSink{fn: func(_ string, stream, chunk string, seq uint64, done bool, exitCode int) {
		mu.Lock()
		if stream == "stderr" {
			payload.Stderr += chunk
		} else {
			payload.Stdout += chunk
		}
		if done {
			payload.Running = false
			code := exitCode
			payload.ExitCode = &code
			finished = true
		}
		data, _ := json.Marshal(payload)
		block.PayloadJSON = string(data)
		for i := range msg.Blocks {
			if msg.Blocks[i].ID == block.ID {
				msg.Blocks[i].PayloadJSON = string(data)
			}
		}
		mu.Unlock()

		_ = o.store.UpdateBlockPayload(context.Background(), block.ID, string(data))
		params := map[string]any{
			"channel_id": ch.ID, "message_id": msg.ID, "block_id": block.ID,
			"call_id": call.ID, "stream": stream, "chunk": chunk, "seq": seq,
			"done": done, "exit_code": exitCode,
		}
		o.emit("tool:output", params)
		if done {
			o.emitMessage(msg)
		}
	}}

	toolCtx, cancel := context.WithCancel(ctx)
	if o.cancels != nil {
		o.cancels.Register(call.ID, cancel)
	}
	res, runErr := bot.registry.Execute(toolCtx, call, bot.cfg.WorkspaceRoot, sink)
	cancel()
	if o.cancels != nil {
		o.cancels.Unregister(call.ID)
	}
	if !finished {
		mu.Lock()
		payload.Running = false
		code := 1
		if res != nil {
			code = res.ExitCode
		}
		payload.ExitCode = &code
		errText := ""
		if runErr != nil {
			errText = runErr.Error()
		} else if res != nil {
			errText = res.Error
		}
		if errText != "" {
			if payload.Stderr != "" && !strings.HasSuffix(payload.Stderr, "\n") {
				payload.Stderr += "\n"
			}
			payload.Stderr += errText
		}
		data, _ := json.Marshal(payload)
		block.PayloadJSON = string(data)
		for i := range msg.Blocks {
			if msg.Blocks[i].ID == block.ID {
				msg.Blocks[i].PayloadJSON = string(data)
			}
		}
		mu.Unlock()
		_ = o.store.UpdateBlockPayload(context.Background(), block.ID, string(data))
		o.emit("tool:output", map[string]any{
			"channel_id": ch.ID, "message_id": msg.ID, "block_id": block.ID,
			"call_id": call.ID, "stream": "stderr", "chunk": "", "seq": 0,
			"done": true, "exit_code": code,
		})
		o.emitMessage(msg)
	}
	return res, runErr
}

type toolEventSink struct {
	fn func(callID, stream, chunk string, seq uint64, done bool, exitCode int)
}

func (s *toolEventSink) OnToolOutput(callID, stream, chunk string, seq uint64, done bool, exitCode int) {
	if s.fn != nil {
		s.fn(callID, stream, chunk, seq, done, exitCode)
	}
}

func (o *Orchestrator) addBlock(ctx context.Context, msg *store.Message, blockType string, payload any) (*store.MessageBlock, error) {
	return o.addBlockWithID(ctx, msg, store.NewID(), blockType, payload)
}

func (o *Orchestrator) addBlockWithID(ctx context.Context, msg *store.Message, id, blockType string, payload any) (*store.MessageBlock, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	block := &store.MessageBlock{
		ID: id, MessageID: msg.ID, Seq: len(msg.Blocks), BlockType: blockType,
		PayloadJSON: string(data),
	}
	if err := o.store.AddBlock(ctx, block); err != nil {
		return nil, err
	}
	msg.Blocks = append(msg.Blocks, *block)
	o.emitMessage(msg)
	return block, nil
}

func (o *Orchestrator) emitMessage(msg *store.Message) {
	o.emit("channel:message", map[string]any{"channel_id": msg.ChannelID, "message": msg})
}

func (o *Orchestrator) setStatus(ctx context.Context, channelID string, bot *runtimeBot, state, errorText string) {
	row, err := o.store.GetBot(ctx, bot.row.ID)
	if err != nil {
		return
	}
	_ = o.store.SetBotStatus(ctx, bot.row.ID, state, row.TokensIn, row.TokensOut)
	o.emit("bot:status", map[string]any{
		"bot_id": bot.row.ID, "channel_id": channelID, "state": state,
		"tokens_in": row.TokensIn, "tokens_out": row.TokensOut, "error": errorText,
	})
}

func (o *Orchestrator) addTokens(ctx context.Context, channelID string, bot *runtimeBot, in, out int) {
	row, err := o.store.GetBot(ctx, bot.row.ID)
	if err != nil {
		return
	}
	row.TokensIn += in
	row.TokensOut += out
	_ = o.store.SetBotStatus(ctx, row.ID, row.Status, row.TokensIn, row.TokensOut)
	o.emit("bot:status", map[string]any{
		"bot_id": row.ID, "channel_id": channelID, "state": row.Status,
		"tokens_in": row.TokensIn, "tokens_out": row.TokensOut, "error": "",
	})
}
