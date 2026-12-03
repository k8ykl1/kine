package contextmw

import (
	"context"
	"time"
)

// StoredMessage represents a persisted channel message passed into context middleware.
type StoredMessage struct {
	ID        string
	ChannelID string
	SenderID  string
	Role      string // "user", "assistant", "system", "tool"
	Content   string
	HopCount  int
	CreatedAt time.Time
}

// ChatMessage is the normalized provider-ready message emitted by ContextMiddleware.
type ChatMessage struct {
	Role       string `json:"role"`
	Name       string `json:"name,omitempty"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// ContextRequest supplies raw channel history and bot constraints.
type ContextRequest struct {
	ChannelID    string
	BotID        string
	SystemPrompt string
	MaxTokens    int
	History      []StoredMessage
}

// ContextPayload is the final prompt context ready for an LLM provider.
type ContextPayload struct {
	SystemPrompt    string
	Messages        []ChatMessage
	EstimatedTokens int
}

// ContextMiddleware defines the V2 seam for prompt construction and memory.
// V1 implements a rolling history window; V2 will plug in graph-vector memory,
// curator, inbound compression, and outbound verbosity middleware.
type ContextMiddleware interface {
	Name() string
	PrepareContext(ctx context.Context, req ContextRequest) (*ContextPayload, error)
	OnMessageStored(ctx context.Context, msg StoredMessage) error
}
