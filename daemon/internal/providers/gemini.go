package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"kine/internal/tools"
)

type geminiProvider struct {
	cfg    Config
	client *http.Client
}

func (p *geminiProvider) Name() string { return "gemini" }

type geminiRequest struct {
	Contents          []geminiContent `json:"contents"`
	SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
	Tools             []struct {
		FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
	} `json:"tools,omitempty"`
	GenerationConfig struct {
		Temperature     float64 `json:"temperature,omitempty"`
		MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
	} `json:"generationConfig,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text         string `json:"text,omitempty"`
	FunctionCall *struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall,omitempty"`
	FunctionResponse *struct {
		Name     string `json:"name"`
		Response any    `json:"response"`
	} `json:"functionResponse,omitempty"`
}

type geminiFunctionDeclaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type geminiStreamEvent struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}

func (p *geminiProvider) ChatStream(ctx context.Context, req ChatRequest, onDelta DeltaFunc) (*ChatResponse, error) {
	body := geminiRequest{}
	if req.SystemPrompt != "" {
		body.SystemInstruction = &geminiContent{Parts: []geminiPart{{Text: req.SystemPrompt}}}
	}
	for _, m := range req.Messages {
		role := "user"
		switch m.Role {
		case "assistant":
			role = "model"
		case "system":
			continue
		}
		if m.Role == "tool" {
			name := m.Name
			if name == "" {
				name = "tool"
			}
			body.Contents = append(body.Contents, geminiContent{
				Role: "user",
				Parts: []geminiPart{{FunctionResponse: &struct {
					Name     string `json:"name"`
					Response any    `json:"response"`
				}{Name: name, Response: map[string]any{"result": m.Content}}}},
			})
			continue
		}
		body.Contents = append(body.Contents, geminiContent{
			Role: role, Parts: []geminiPart{{Text: m.Content}},
		})
	}
	var decls []geminiFunctionDeclaration
	for _, spec := range req.Tools {
		decls = append(decls, geminiFunctionDeclaration{
			Name: spec.Name, Description: spec.Description, Parameters: spec.Parameters,
		})
	}
	if len(decls) > 0 {
		body.Tools = []struct {
			FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
		}{{FunctionDeclarations: decls}}
	}
	body.GenerationConfig.Temperature = req.Temperature
	if body.GenerationConfig.Temperature == 0 {
		body.GenerationConfig.Temperature = p.cfg.Temperature
	}
	body.GenerationConfig.MaxOutputTokens = req.MaxTokens
	if body.GenerationConfig.MaxOutputTokens == 0 {
		body.GenerationConfig.MaxOutputTokens = p.cfg.MaxTokens
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	base := strings.TrimRight(p.cfg.BaseURL, "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com/v1beta"
	}
	model := firstNonEmpty(req.Model, p.cfg.Model)
	endpoint := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", base, url.PathEscape(model))
	if key := p.cfg.apiKey(); key != "" {
		endpoint += "&key=" + url.QueryEscape(key)
	}
	httpReq, err := newHTTPRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("providers: gemini request: %w", err)
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return nil, err
	}

	result := &ChatResponse{}
	err = scanSSE(resp.Body, func(data []byte) error {
		var ev geminiStreamEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			return fmt.Errorf("providers: gemini sse: %w", err)
		}
		if ev.UsageMetadata.PromptTokenCount != 0 {
			result.TokensIn = ev.UsageMetadata.PromptTokenCount
		}
		if ev.UsageMetadata.CandidatesTokenCount != 0 {
			result.TokensOut = ev.UsageMetadata.CandidatesTokenCount
		}
		for _, cand := range ev.Candidates {
			if cand.FinishReason != "" {
				result.FinishReason = cand.FinishReason
			}
			for _, part := range cand.Content.Parts {
				if part.Text != "" {
					result.Text += part.Text
					if onDelta != nil {
						onDelta(part.Text)
					}
				}
				if part.FunctionCall != nil {
					args := map[string]any{}
					if len(part.FunctionCall.Args) > 0 {
						if err := json.Unmarshal(part.FunctionCall.Args, &args); err != nil {
							return fmt.Errorf("providers: gemini function %q args: %w", part.FunctionCall.Name, err)
						}
					}
					result.ToolCalls = append(result.ToolCalls, tools.ToolCall{
						ID: newToolCallID("call"), Name: part.FunctionCall.Name, Args: args,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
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
