package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"kine/internal/tools"
)

type anthropicProvider struct {
	cfg    Config
	client *http.Client
}

func (p *anthropicProvider) Name() string { return "anthropic" }

type anthropicRequest struct {
	Model       string             `json:"model"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	Temperature float64            `json:"temperature,omitempty"`
	MaxTokens   int                `json:"max_tokens"`
	Stream      bool               `json:"stream"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicBlock struct {
	Type      string `json:"type"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Text      string `json:"text,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
}

type anthropicStreamEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Message struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
	Usage struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (p *anthropicProvider) ChatStream(ctx context.Context, req ChatRequest, onDelta DeltaFunc) (*ChatResponse, error) {
	msgs := make([]anthropicMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			continue
		case "tool":
			msgs = append(msgs, anthropicMessage{
				Role: "user",
				Content: []anthropicBlock{{
					Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content,
				}},
			})
		case "assistant":
			msgs = append(msgs, anthropicMessage{Role: "assistant", Content: m.Content})
		default:
			msgs = append(msgs, anthropicMessage{Role: "user", Content: m.Content})
		}
	}
	body := anthropicRequest{
		Model:       firstNonEmpty(req.Model, p.cfg.Model),
		System:      req.SystemPrompt,
		Messages:    msgs,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
		Stream:      true,
	}
	if body.Temperature == 0 {
		body.Temperature = p.cfg.Temperature
	}
	if body.MaxTokens == 0 {
		body.MaxTokens = p.cfg.MaxTokens
	}
	if body.MaxTokens == 0 {
		body.MaxTokens = 4096
	}
	for _, spec := range req.Tools {
		body.Tools = append(body.Tools, anthropicTool{
			Name: spec.Name, Description: spec.Description, InputSchema: spec.Parameters,
		})
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	base := strings.TrimRight(p.cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	url := base
	if strings.HasSuffix(url, "/v1") {
		url += "/messages"
	} else if !strings.HasSuffix(url, "/messages") {
		url += "/v1/messages"
	}
	httpReq, err := newHTTPRequest(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	if key := p.cfg.apiKey(); key != "" {
		httpReq.Header.Set("x-api-key", key)
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("providers: anthropic request: %w", err)
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return nil, err
	}

	type pendingCall struct {
		id   string
		name string
		args strings.Builder
	}
	pending := make(map[int]*pendingCall)
	result := &ChatResponse{}
	err = scanSSE(resp.Body, func(data []byte) error {
		var ev anthropicStreamEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			return fmt.Errorf("providers: anthropic sse: %w", err)
		}
		switch ev.Type {
		case "message_start":
			result.TokensIn = ev.Message.Usage.InputTokens
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				pending[ev.Index] = &pendingCall{id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				result.Text += ev.Delta.Text
				if onDelta != nil {
					onDelta(ev.Delta.Text)
				}
			case "input_json_delta":
				if pc := pending[ev.Index]; pc != nil {
					pc.args.WriteString(ev.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				result.FinishReason = ev.Delta.StopReason
			}
			if ev.Usage.OutputTokens != 0 {
				result.TokensOut = ev.Usage.OutputTokens
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, pc := range pending {
		args := map[string]any{}
		if s := strings.TrimSpace(pc.args.String()); s != "" {
			if err := json.Unmarshal([]byte(s), &args); err != nil {
				return nil, fmt.Errorf("providers: anthropic tool %q args: %w", pc.name, err)
			}
		}
		id := pc.id
		if id == "" {
			id = newToolCallID("toolu")
		}
		result.ToolCalls = append(result.ToolCalls, tools.ToolCall{ID: id, Name: pc.name, Args: args})
	}
	appendBracketCalls(result)
	if result.TokensIn == 0 {
		result.TokensIn = estimateTokens(req.SystemPrompt) + estimateMessages(req.Messages)
	}
	if result.TokensOut == 0 {
		result.TokensOut = estimateTokens(result.Text)
	}
	return result, nil
}
