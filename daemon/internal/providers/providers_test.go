package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contextmw "kine/internal/context"
	"kine/internal/tools"
)

func writeSSE(w http.ResponseWriter, events ...any) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range events {
		if s, ok := ev.(string); ok && s == "[DONE]" {
			fmt.Fprint(w, "data: [DONE]\n\n")
			continue
		}
		b, _ := json.Marshal(ev)
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
}

func testRequest(toolSpecs []tools.ToolSpec) ChatRequest {
	return ChatRequest{
		Model:        "test-model",
		SystemPrompt: "system prompt",
		Messages: []contextmw.ChatMessage{
			{Role: "user", Content: "hello"},
		},
		Tools:       toolSpecs,
		Temperature: 0.2,
		MaxTokens:   128,
	}
}

func sampleToolSpecs() []tools.ToolSpec {
	return []tools.ToolSpec{{
		Name: "create_file", Description: "Create a file",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
	}}
}

func TestOpenAICompatStreamsTextAndNativeToolCalls(t *testing.T) {
	t.Setenv("KINE_OPENAI_KEY", "secret")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != true || body["model"] != "test-model" {
			t.Errorf("body = %+v", body)
		}
		msgs, _ := body["messages"].([]any)
		if len(msgs) == 0 {
			t.Error("no messages")
		} else if first, _ := msgs[0].(map[string]any); first["role"] != "system" || first["content"] != "system prompt" {
			t.Errorf("system message = %+v", first)
		}
		toolList, _ := body["tools"].([]any)
		if len(toolList) != 1 {
			t.Errorf("tools = %+v", body["tools"])
		} else if fn, _ := toolList[0].(map[string]any)["function"].(map[string]any); fn["name"] != "create_file" {
			t.Errorf("tool function = %+v", toolList[0])
		}
		writeSSE(w,
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Hel"}}}},
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "lo"}}}},
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "call_1", "type": "function", "function": map[string]any{"name": "create_file", "arguments": `{"path":"a.txt",`}},
			}}}}},
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "function": map[string]any{"arguments": `"content":"hi"}`}},
			}}}}},
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}}},
			map[string]any{"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 5}},
			"[DONE]",
		)
	}))
	defer srv.Close()

	p, err := New(Config{
		Type: "openai_compat", BaseURL: srv.URL + "/v1", APIKeyEnv: "KINE_OPENAI_KEY", Model: "test-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	var deltas strings.Builder
	resp, err := p.ChatStream(context.Background(), testRequest(sampleToolSpecs()), func(s string) { deltas.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if deltas.String() != "Hello" || resp.Text != "Hello" {
		t.Fatalf("deltas=%q text=%q", deltas.String(), resp.Text)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "create_file" {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].Args["path"] != "a.txt" || resp.ToolCalls[0].Args["content"] != "hi" {
		t.Fatalf("args = %+v", resp.ToolCalls[0].Args)
	}
	if resp.TokensIn != 11 || resp.TokensOut != 5 {
		t.Fatalf("tokens = %d/%d", resp.TokensIn, resp.TokensOut)
	}
}

func TestOpenAICompatParsesBracketCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "[read_file path=\"main.go\"]\n"}}}},
			map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}}},
			"[DONE]",
		)
	}))
	defer srv.Close()
	p, _ := New(Config{Type: "openai_compat", BaseURL: srv.URL, Model: "m"})
	resp, err := p.ChatStream(context.Background(), testRequest(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("calls = %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].Args["path"] != "main.go" {
		t.Fatalf("args = %+v", resp.ToolCalls[0].Args)
	}
}

func TestAnthropicStreamsTextAndToolUse(t *testing.T) {
	t.Setenv("KINE_ANTHROPIC_KEY", "anthropic-secret")
	var gotKey, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["system"] != "system prompt" {
			t.Errorf("system = %v", body["system"])
		}
		toolList, _ := body["tools"].([]any)
		if len(toolList) != 1 {
			t.Errorf("tools = %+v", body["tools"])
		} else if tool, _ := toolList[0].(map[string]any); tool["name"] != "create_file" || tool["input_schema"] == nil {
			t.Errorf("tool = %+v", toolList[0])
		}
		writeSSE(w,
			map[string]any{"type": "message_start", "message": map[string]any{"usage": map[string]any{"input_tokens": 9}}},
			map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text"}},
			map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "Hi "}},
			map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "there"}},
			map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "tool_use", "id": "toolu_1", "name": "bash"}},
			map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"command":`}},
			map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `"ls"}`}},
			map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use"}, "usage": map[string]any{"output_tokens": 7}},
			"[DONE]",
		)
	}))
	defer srv.Close()

	p, err := New(Config{
		Type: "anthropic", BaseURL: srv.URL, APIKeyEnv: "KINE_ANTHROPIC_KEY", Model: "claude-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	var deltas strings.Builder
	resp, err := p.ChatStream(context.Background(), testRequest(sampleToolSpecs()), func(s string) { deltas.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if deltas.String() != "Hi there" || resp.Text != "Hi there" {
		t.Fatalf("text = %q deltas = %q", resp.Text, deltas.String())
	}
	if gotKey != "anthropic-secret" || gotVersion != "2023-06-01" {
		t.Fatalf("headers key=%q version=%q", gotKey, gotVersion)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "bash" || resp.ToolCalls[0].Args["command"] != "ls" {
		t.Fatalf("calls = %+v", resp.ToolCalls)
	}
	if resp.TokensIn != 9 || resp.TokensOut != 7 {
		t.Fatalf("tokens = %d/%d", resp.TokensIn, resp.TokensOut)
	}
}

func TestAnthropicParsesBracketCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "[bash]\necho hi\n[/bash]\n"}},
			"[DONE]",
		)
	}))
	defer srv.Close()
	p, _ := New(Config{Type: "anthropic", BaseURL: srv.URL, Model: "m"})
	resp, err := p.ChatStream(context.Background(), testRequest(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Args["command"] != "echo hi" {
		t.Fatalf("calls = %+v", resp.ToolCalls)
	}
}

func TestGeminiStreamsTextAndFunctionCall(t *testing.T) {
	t.Setenv("KINE_GEMINI_KEY", "gemini-secret")
	var gotKey, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.URL.Query().Get("key")
		gotPath = r.URL.Path
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		sys, _ := body["systemInstruction"].(map[string]any)
		parts, _ := sys["parts"].([]any)
		if len(parts) == 0 {
			t.Errorf("systemInstruction = %+v", body["systemInstruction"])
		}
		toolList, _ := body["tools"].([]any)
		decls, _ := toolList[0].(map[string]any)["functionDeclarations"].([]any)
		if len(decls) != 1 || decls[0].(map[string]any)["name"] != "create_file" {
			t.Errorf("tools = %+v", body["tools"])
		}
		writeSSE(w,
			map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": "Hel"}}}}}},
			map[string]any{"candidates": []any{map[string]any{
				"content": map[string]any{"parts": []any{
					map[string]any{"text": "lo"},
					map[string]any{"functionCall": map[string]any{"name": "bash", "args": map[string]any{"command": "pwd"}}},
				}},
				"finishReason": "STOP",
			}}, "usageMetadata": map[string]any{"promptTokenCount": 4, "candidatesTokenCount": 6}},
		)
	}))
	defer srv.Close()

	p, err := New(Config{
		Type: "gemini", BaseURL: srv.URL, APIKeyEnv: "KINE_GEMINI_KEY", Model: "gemini-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	var deltas strings.Builder
	resp, err := p.ChatStream(context.Background(), testRequest(sampleToolSpecs()), func(s string) { deltas.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "Hello" || deltas.String() != "Hello" {
		t.Fatalf("text = %q deltas = %q", resp.Text, deltas.String())
	}
	if gotKey != "gemini-secret" {
		t.Fatalf("key query = %q", gotKey)
	}
	if !strings.Contains(gotPath, "/models/test-model:streamGenerateContent") {
		t.Fatalf("path = %q", gotPath)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "bash" || resp.ToolCalls[0].Args["command"] != "pwd" {
		t.Fatalf("calls = %+v", resp.ToolCalls)
	}
	if resp.TokensIn != 4 || resp.TokensOut != 6 {
		t.Fatalf("tokens = %d/%d", resp.TokensIn, resp.TokensOut)
	}
}

func TestGeminiParsesBracketCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{
				map[string]any{"text": "[python]\nprint(2+2)\n[/python]\n"},
			}}}}},
		)
	}))
	defer srv.Close()
	p, _ := New(Config{Type: "gemini", BaseURL: srv.URL, Model: "m"})
	resp, err := p.ChatStream(context.Background(), testRequest(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "python" || resp.ToolCalls[0].Args["code"] != "print(2+2)" {
		t.Fatalf("calls = %+v", resp.ToolCalls)
	}
}

func TestProviderHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()
	p, _ := New(Config{Type: "openai_compat", BaseURL: srv.URL, Model: "m"})
	_, err := p.ChatStream(context.Background(), testRequest(nil), nil)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnknownProvider(t *testing.T) {
	if _, err := New(Config{Type: "bogus"}); err == nil {
		t.Fatal("unknown provider should fail")
	}
}
