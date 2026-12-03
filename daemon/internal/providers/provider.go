// Package providers implements the three V1 LLM adapters using net/http and
// hand-written SSE parsing (no vendor SDKs).
package providers

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	contextmw "kine/internal/context"
	"kine/internal/tools"
)

// ChatRequest is the normalized request sent to any provider adapter.
type ChatRequest struct {
	Model        string
	SystemPrompt string
	Messages     []contextmw.ChatMessage
	Tools        []tools.ToolSpec
	Temperature  float64
	MaxTokens    int
}

// ChatResponse is the normalized final response.
type ChatResponse struct {
	Text         string
	ToolCalls    []tools.ToolCall
	TokensIn     int
	TokensOut    int
	FinishReason string
}

// DeltaFunc receives streamed assistant text deltas.
type DeltaFunc func(text string)

// Provider is the V1 LLM seam. V2 can add routing/compression providers.
type Provider interface {
	Name() string
	ChatStream(ctx context.Context, req ChatRequest, onDelta DeltaFunc) (*ChatResponse, error)
}

// New constructs a provider adapter from bot config.
func New(cfg Config) (Provider, error) {
	client := &http.Client{Timeout: 0}
	switch cfg.Type {
	case "openai_compat":
		return &openAIProvider{cfg: cfg, client: client}, nil
	case "anthropic":
		return &anthropicProvider{cfg: cfg, client: client}, nil
	case "gemini":
		return &geminiProvider{cfg: cfg, client: client}, nil
	default:
		return nil, fmt.Errorf("providers: unsupported type %q", cfg.Type)
	}
}

// Config is the provider subset needed by the adapters.
type Config struct {
	Type        string
	BaseURL     string
	APIKeyEnv   string
	Model       string
	Temperature float64
	MaxTokens   int
}

func (c Config) apiKey() string {
	if c.APIKeyEnv == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(c.APIKeyEnv))
}

func isLocalURL(base string) bool {
	return strings.Contains(base, "127.0.0.1") || strings.Contains(base, "localhost") ||
		strings.Contains(base, "[::1]")
}

func newHTTPRequest(ctx context.Context, method, url string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	return req, nil
}

func checkStatus(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	msg := strings.TrimSpace(string(data))
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("providers: http %d: %s", resp.StatusCode, msg)
}

// scanSSE invokes fn for every non-empty `data:` payload. The [DONE] sentinel
// ends the stream.
func scanSSE(r io.Reader, fn func([]byte) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				return nil
			}
			continue
		}
		if err := fn([]byte(data)); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func newToolCallID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func bracketCalls(text string) []tools.ToolCall {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	calls, err := tools.ParseBracket(text)
	if err != nil {
		return nil
	}
	return calls
}

// estimateTokens is used when a provider omits usage metadata.
func estimateTokens(s string) int {
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

func appendBracketCalls(resp *ChatResponse) {
	resp.ToolCalls = append(resp.ToolCalls, bracketCalls(resp.Text)...)
}
